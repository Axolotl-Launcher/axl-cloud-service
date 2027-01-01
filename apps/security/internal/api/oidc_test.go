// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func securityOIDCB64(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func signSecurityOIDCToken(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	signingInput := securityOIDCB64(headerJSON) + "." + securityOIDCB64(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signingInput + "." + securityOIDCB64(sig)
}

func newSecurityOIDCTestServer(t *testing.T) (*httptest.Server, *rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	const kid = "security-test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jwks" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=60")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"kid": kid,
				"use": "sig",
				"alg": "RS256",
				"n":   securityOIDCB64(key.PublicKey.N.Bytes()),
				"e":   securityOIDCB64(big.NewInt(int64(key.PublicKey.E)).Bytes()),
			}},
		})
	}))
	t.Cleanup(server.Close)
	return server, key, kid
}

func securityOIDCClaims(issuer string, roles any, email string) map[string]any {
	return map[string]any{
		"iss":   issuer,
		"aud":   "axl-security-test",
		"sub":   "security-user",
		"email": email,
		"roles": roles,
		"exp":   time.Now().Add(time.Hour).Unix(),
		"iat":   time.Now().Add(-time.Minute).Unix(),
	}
}

func TestSecurityOIDCRolesAndAuditOperator(t *testing.T) {
	jwksServer, key, kid := newSecurityOIDCTestServer(t)
	env := newTestEnvWithConfig(t, testAdminToken, nil, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-security-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCRoleMap = map[string][]string{
			"Security Team": {"security"},
		}
	})
	token := func(roles any, email string) string {
		return signSecurityOIDCToken(t, key, kid, securityOIDCClaims(jwksServer.URL, roles, email))
	}

	t.Run("security role allowed and OIDC operator audited", func(t *testing.T) {
		headers := map[string]string{
			"Authorization": "Bearer " + token([]string{"Security Team"}, "sec@example.com"),
			HeaderOperator:  "header-actor",
			"X-Request-ID":  "oidc-create-advisory",
		}
		rec := env.do(http.MethodPost, "/v1/admin/security/advisories", headers, validAdvisoryBody())
		if rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		advID, _ := decodeJSON(t, rec)["id"].(string)
		audits, err := env.store.ListAuditLogs(context.Background(), store.EntityTypeAdvisory, advID)
		if err != nil {
			t.Fatalf("list audit logs: %v", err)
		}
		if len(audits) != 1 || audits[0].Actor != "sec@example.com" {
			t.Fatalf("audits = %+v", audits)
		}
	})

	t.Run("missing role forbidden", func(t *testing.T) {
		rec := env.do(http.MethodGet, "/v1/admin/security/advisories", map[string]string{
			"Authorization": "Bearer " + token([]string{"release"}, "release@example.com"),
		}, nil)
		expectError(t, rec, http.StatusForbidden, "forbidden")
	})

	t.Run("admin role implies security", func(t *testing.T) {
		rec := env.do(http.MethodGet, "/v1/admin/security/advisories", map[string]string{
			"Authorization": "Bearer " + token([]string{"admin"}, "root@example.com"),
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid token unauthorized", func(t *testing.T) {
		rec := env.do(http.MethodGet, "/v1/admin/security/advisories", map[string]string{
			"Authorization": "Bearer invalid",
		}, nil)
		expectError(t, rec, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("static admin token still allowed", func(t *testing.T) {
		rec := env.do(http.MethodGet, "/v1/admin/security/advisories", env.adminHeaders(nil), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestSecurityOIDCWorksWithoutStaticAdminToken(t *testing.T) {
	jwksServer, key, kid := newSecurityOIDCTestServer(t)
	env := newTestEnvWithConfig(t, "", nil, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-security-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCDefaultRoles = []string{"security"}
	})
	rec := env.do(http.MethodGet, "/v1/admin/security/advisories", nil, nil)
	expectError(t, rec, http.StatusUnauthorized, "unauthorized")

	token := signSecurityOIDCToken(t, key, kid, securityOIDCClaims(jwksServer.URL, nil, "sec@example.com"))
	rec = env.do(http.MethodGet, "/v1/admin/security/advisories", map[string]string{
		"Authorization": "Bearer " + token,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
