// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func updatesOIDCB64(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func signUpdatesOIDCToken(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	signingInput := updatesOIDCB64(headerJSON) + "." + updatesOIDCB64(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signingInput + "." + updatesOIDCB64(sig)
}

func newUpdatesOIDCTestServer(t *testing.T) (*httptest.Server, *rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	const kid = "updates-test-key"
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
				"n":   updatesOIDCB64(key.PublicKey.N.Bytes()),
				"e":   updatesOIDCB64(big.NewInt(int64(key.PublicKey.E)).Bytes()),
			}},
		})
	}))
	t.Cleanup(server.Close)
	return server, key, kid
}

func updatesOIDCClaims(issuer string, roles any, email string) map[string]any {
	return map[string]any{
		"iss":   issuer,
		"aud":   "axl-updates-test",
		"sub":   "updates-user",
		"email": email,
		"roles": roles,
		"exp":   time.Now().Add(time.Hour).Unix(),
		"iat":   time.Now().Add(-time.Minute).Unix(),
	}
}

func updatesOIDCCreateBody() map[string]any {
	shaA := strings.Repeat("a", 64)
	shaB := strings.Repeat("b", 64)
	return map[string]any{
		"version":  "1.2.3",
		"title":    "Release notes title",
		"notes":    "Notes",
		"channels": []string{"release"},
		"artifacts": []map[string]any{
			{
				"kind": "installer", "platform": "windows", "arch": "x86_64",
				"filename": "installer.exe", "size_bytes": 123, "sha256": shaA,
			},
			{
				"kind": "updater", "platform": "windows", "arch": "x86_64",
				"filename": "updater.exe", "size_bytes": 45, "sha256": shaB, "signature": "sig-1",
			},
		},
	}
}

func TestUpdatesOIDCRolesAndAuditOperator(t *testing.T) {
	jwksServer, key, kid := newUpdatesOIDCTestServer(t)
	ts := newTestServerWithConfig(t, Options{AdminToken: testAdminToken}, testAdminToken, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-updates-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCRoleMap = map[string][]string{
			"Release Team": {"release"},
		}
	})
	token := func(roles any, email string) string {
		return signUpdatesOIDCToken(t, key, kid, updatesOIDCClaims(jwksServer.URL, roles, email))
	}

	t.Run("release role allowed and OIDC operator audited", func(t *testing.T) {
		headers := map[string]string{
			"Authorization":  "Bearer " + token([]string{"Release Team"}, "release@example.com"),
			"X-Axl-Operator": "header-actor",
		}
		rec := ts.do(http.MethodPost, "/v1/admin/versions", headers, updatesOIDCCreateBody())
		if rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		logs, err := ts.store.ListAuditLogs(t.Context(), 10)
		if err != nil {
			t.Fatalf("ListAuditLogs: %v", err)
		}
		if len(logs) != 1 || logs[0].Action != "create_version" || logs[0].Operator != "release@example.com" {
			t.Fatalf("audit logs = %+v", logs)
		}
	})

	t.Run("missing role forbidden", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/versions", map[string]string{
			"Authorization": "Bearer " + token([]string{"security"}, "sec@example.com"),
		}, nil)
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("admin role implies release", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/versions", map[string]string{
			"Authorization": "Bearer " + token([]string{"admin"}, "root@example.com"),
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid token unauthorized", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/versions", map[string]string{
			"Authorization": "Bearer invalid",
		}, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("static admin token still allowed", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/versions", authHeaders(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("legacy admin route uses release role and OIDC operator", func(t *testing.T) {
		headers := map[string]string{
			"Authorization": "Bearer " + token([]string{"Release Team"}, "legacy@example.com"),
		}
		rec := ts.do(http.MethodPost, "/api/admin/versions/1.2.3/revoke", headers, map[string]any{
			"operator": "body-actor",
			"reason":   "revoked for testing",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		logs, err := ts.store.ListAuditLogs(t.Context(), 10)
		if err != nil {
			t.Fatalf("ListAuditLogs: %v", err)
		}
		var revoke *struct {
			Operator string
		}
		for _, log := range logs {
			if log.Action == "revoke" {
				revoke = &struct{ Operator string }{Operator: log.Operator}
			}
		}
		if revoke == nil || revoke.Operator != "legacy@example.com" {
			t.Fatalf("revoke audit missing OIDC operator: %+v", logs)
		}
		rec = ts.do(http.MethodPost, "/api/admin/versions/1.2.3/restore", map[string]string{
			"Authorization": "Bearer " + token([]string{"security"}, "sec@example.com"),
		}, map[string]any{})
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
			t.Fatalf("legacy forbidden status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestUpdatesOIDCWorksWithoutStaticAdminToken(t *testing.T) {
	jwksServer, key, kid := newUpdatesOIDCTestServer(t)
	ts := newTestServerWithConfig(t, Options{}, "", func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-updates-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCDefaultRoles = []string{"release"}
	})
	rec := ts.do(http.MethodGet, "/v1/admin/versions", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ts.do(http.MethodGet, "/v1/admin/versions", map[string]string{
		"Authorization": "Bearer " + testAdminToken,
	}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("static token without configured ADMIN_TOKEN status=%d body=%s", rec.Code, rec.Body.String())
	}
	token := signUpdatesOIDCToken(t, key, kid, updatesOIDCClaims(jwksServer.URL, nil, "release@example.com"))
	rec = ts.do(http.MethodGet, "/v1/admin/versions", map[string]string{
		"Authorization": "Bearer " + token,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("oidc status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ts.do(http.MethodGet, "/api/admin/audit-logs", map[string]string{
		"Authorization": "Bearer " + token,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy oidc status=%d body=%s", rec.Code, rec.Body.String())
	}
}
