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

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func mirrorsOIDCB64(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func signMirrorsOIDCToken(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	signingInput := mirrorsOIDCB64(headerJSON) + "." + mirrorsOIDCB64(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signingInput + "." + mirrorsOIDCB64(sig)
}

func newMirrorsOIDCTestServer(t *testing.T) (*httptest.Server, *rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	const kid = "mirrors-test-key"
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
				"n":   mirrorsOIDCB64(key.PublicKey.N.Bytes()),
				"e":   mirrorsOIDCB64(big.NewInt(int64(key.PublicKey.E)).Bytes()),
			}},
		})
	}))
	t.Cleanup(server.Close)
	return server, key, kid
}

func mirrorsOIDCClaims(issuer string, roles any, email string) map[string]any {
	return map[string]any{
		"iss":   issuer,
		"aud":   "axl-mirrors-test",
		"sub":   "mirrors-user",
		"email": email,
		"roles": roles,
		"exp":   time.Now().Add(time.Hour).Unix(),
		"iat":   time.Now().Add(-time.Minute).Unix(),
	}
}

func TestMirrorsOIDCRolesAndAuditOperator(t *testing.T) {
	jwksServer, key, kid := newMirrorsOIDCTestServer(t)
	ts := newTestServerWithConfig(t, nil, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-mirrors-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCRoleMap = map[string][]string{
			"Mirror Ops": {"mirrors"},
		}
	})
	token := func(roles any, email string) string {
		return signMirrorsOIDCToken(t, key, kid, mirrorsOIDCClaims(jwksServer.URL, roles, email))
	}

	t.Run("mirrors role allowed and OIDC operator audited", func(t *testing.T) {
		headers := map[string]string{
			"Authorization": "Bearer " + token([]string{"Mirror Ops"}, "mirror-ops@example.com"),
			HeaderOperator:  "header-actor",
		}
		rec := ts.do(http.MethodPost, "/v1/admin/mirrors", headers, map[string]any{
			"name":            "OIDC Mirror",
			"public_base_url": "https://oidc.example/mirror",
		}, "")
		if rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		created := decodeJSONMap(t, rec)["mirror"].(map[string]any)
		id := created["id"].(string)
		entries, err := ts.store.ListAudit(context.Background(), id, 10)
		if err != nil {
			t.Fatalf("ListAudit: %v", err)
		}
		if len(entries) != 1 || entries[0].Actor != "mirror-ops@example.com" {
			t.Fatalf("audit entries = %+v", entries)
		}
	})

	t.Run("missing role forbidden", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/mirrors", map[string]string{
			"Authorization": "Bearer " + token([]string{"release"}, "release@example.com"),
		}, nil, "")
		requireError(t, rec, http.StatusForbidden, "forbidden")
	})

	t.Run("admin role implies mirrors", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/audit", map[string]string{
			"Authorization": "Bearer " + token([]string{"admin"}, "root@example.com"),
		}, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid token unauthorized", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/mirrors", map[string]string{
			"Authorization": "Bearer invalid",
		}, nil, "")
		requireError(t, rec, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("static admin token still allowed", func(t *testing.T) {
		rec := ts.doAdmin(http.MethodGet, "/v1/admin/mirrors", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestMirrorsOIDCWorksWithoutStaticAdminToken(t *testing.T) {
	jwksServer, key, kid := newMirrorsOIDCTestServer(t)
	ts := newTestServerWithConfig(t, func(o *Options, _ *fakeCatalog) {
		o.AdminToken = ""
	}, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-mirrors-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCDefaultRoles = []string{"mirrors"}
	})
	requireError(t, ts.do(http.MethodGet, "/v1/admin/mirrors", nil, nil, ""), http.StatusUnauthorized, "unauthorized")
	token := signMirrorsOIDCToken(t, key, kid, mirrorsOIDCClaims(jwksServer.URL, nil, "mirror-ops@example.com"))
	rec := ts.do(http.MethodGet, "/v1/admin/mirrors", map[string]string{
		"Authorization": "Bearer " + token,
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
