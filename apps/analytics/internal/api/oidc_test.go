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
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func oidcTestB64(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func signAnalyticsOIDCToken(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	header := map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	signingInput := oidcTestB64(headerJSON) + "." + oidcTestB64(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signingInput + "." + oidcTestB64(sig)
}

func newAnalyticsOIDCTestServer(t *testing.T) (*httptest.Server, *rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	const kid = "analytics-test-key"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				"n":   oidcTestB64(key.PublicKey.N.Bytes()),
				"e":   oidcTestB64(big.NewInt(int64(key.PublicKey.E)).Bytes()),
			}},
		})
	}))
	t.Cleanup(server.Close)
	return server, key, kid
}

func analyticsOIDCClaims(issuer string, roles any, email string) map[string]any {
	claims := map[string]any{
		"iss": issuer,
		"aud": "axl-analytics-test",
		"sub": "analytics-user",
		"exp": time.Now().Add(time.Hour).Unix(),
		"iat": time.Now().Add(-time.Minute).Unix(),
	}
	if roles != nil {
		claims["roles"] = roles
	}
	if email != "" {
		claims["email"] = email
	}
	return claims
}

func TestAnalyticsOIDCRolesAndRawAccess(t *testing.T) {
	jwksServer, key, kid := newAnalyticsOIDCTestServer(t)
	env := newTestEnvWithConfig(t, nil, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-analytics-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCRoleMap = map[string][]string{
			"Analytics Team": {"analytics"},
			"Analytics Raw":  {"analytics.raw"},
		}
	})
	env.ingest(t, reportEvents())

	token := func(roles any, email string) string {
		return signAnalyticsOIDCToken(t, key, kid, analyticsOIDCClaims(jwksServer.URL, roles, email))
	}

	overview := "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02"

	t.Run("analytics role allowed", func(t *testing.T) {
		rec := env.request(http.MethodGet, overview, "", map[string]string{
			"Authorization": "Bearer " + token([]string{"Analytics Team"}, "analyst@example.com"),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing role forbidden", func(t *testing.T) {
		rec := env.request(http.MethodGet, overview, "", map[string]string{
			"Authorization": "Bearer " + token([]string{"release"}, "release@example.com"),
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if e := errorEnvelope(t, rec); e.Error.Code != "forbidden" {
			t.Fatalf("error code=%q", e.Error.Code)
		}
	})

	t.Run("admin role implies analytics", func(t *testing.T) {
		rec := env.request(http.MethodGet, overview, "", map[string]string{
			"Authorization": "Bearer " + token([]string{"admin"}, "root@example.com"),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("static admin token still works for reports", func(t *testing.T) {
		rec := env.request(http.MethodGet, overview, "", adminHeaders())
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("static admin token denied for raw", func(t *testing.T) {
		rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", adminHeaders())
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if e := errorEnvelope(t, rec); e.Error.Code != "raw_access_denied" {
			t.Fatalf("error code=%q", e.Error.Code)
		}
	})

	t.Run("analytics role denied for raw", func(t *testing.T) {
		rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", map[string]string{
			"Authorization": "Bearer " + token([]string{"analytics"}, "analyst@example.com"),
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if e := errorEnvelope(t, rec); e.Error.Code != "forbidden" {
			t.Fatalf("error code=%q", e.Error.Code)
		}
	})

	t.Run("analytics.raw role allowed and OIDC operator audited", func(t *testing.T) {
		headers := map[string]string{
			"Authorization":  "Bearer " + token([]string{"Analytics Raw"}, "raw@example.com"),
			"X-Axl-Operator": "header-operator",
		}
		rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		logs := env.store.AccessLogEntries()
		if len(logs) == 0 || logs[len(logs)-1].Actor != "raw@example.com" {
			t.Fatalf("audit entries = %+v", logs)
		}
	})

	t.Run("admin role implies raw", func(t *testing.T) {
		rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", map[string]string{
			"Authorization": "Bearer " + token([]string{"admin"}, "root@example.com"),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestAnalyticsRawOIDCWorksWithoutRawToken(t *testing.T) {
	jwksServer, key, kid := newAnalyticsOIDCTestServer(t)
	env := newTestEnvWithConfig(t, func(o *Options) { o.RawToken = "" }, func(cfg *servicekit.Config) {
		cfg.OIDCIssuer = jwksServer.URL
		cfg.OIDCAudience = "axl-analytics-test"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCDefaultRoles = []string{"analytics.raw"}
	})
	env.ingest(t, reportEvents())
	token := signAnalyticsOIDCToken(t, key, kid, analyticsOIDCClaims(jwksServer.URL, nil, "raw@example.com"))

	rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", map[string]string{
		"Authorization": "Bearer " + token,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("oidc raw status=%d body=%s", rec.Code, rec.Body.String())
	}
}
