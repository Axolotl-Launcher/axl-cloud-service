// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v5"
)

func b64url(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func rsaJWK(kid string, pub *rsa.PublicKey, alg string) map[string]any {
	jwk := map[string]any{
		"kty": "RSA",
		"kid": kid,
		"use": "sig",
		"n":   b64url(pub.N.Bytes()),
		"e":   b64url(big.NewInt(int64(pub.E)).Bytes()),
	}
	if alg != "" {
		jwk["alg"] = alg
	}
	return jwk
}

func ecJWK(kid, crv string, pub *ecdsa.PublicKey) map[string]any {
	var size int
	switch crv {
	case "P-256":
		size = 32
	case "P-384":
		size = 48
	}
	x := make([]byte, size)
	y := make([]byte, size)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	return map[string]any{
		"kty": "EC",
		"kid": kid,
		"use": "sig",
		"crv": crv,
		"x":   b64url(x),
		"y":   b64url(y),
	}
}

func edJWK(kid string, pub ed25519.PublicKey) map[string]any {
	return map[string]any{
		"kty": "OKP",
		"kid": kid,
		"use": "sig",
		"crv": "Ed25519",
		"x":   b64url(pub),
	}
}

func writeJWKS(w http.ResponseWriter, keys []map[string]any, cacheControl string) {
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
}

type oidcTestKeys struct {
	rsaKey *rsa.PrivateKey
	ecKey  *ecdsa.PrivateKey
	edPub  ed25519.PublicKey
	edKey  ed25519.PrivateKey
}

func newOIDCTestKeys(t *testing.T) oidcTestKeys {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ec key: %v", err)
	}
	edPub, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519 key: %v", err)
	}
	return oidcTestKeys{rsaKey: rsaKey, ecKey: ecKey, edPub: edPub, edKey: edKey}
}

func signOIDCToken(t *testing.T, method jwt.SigningMethod, key any, kid string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(method, claims)
	if kid != "" {
		token.Header["kid"] = kid
	}
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func defaultOIDCClaims(issuer, audience string, now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss":   issuer,
		"aud":   audience,
		"sub":   "user-123",
		"email": "alice@example.com",
		"exp":   now.Add(time.Hour).Unix(),
		"iat":   now.Add(-time.Minute).Unix(),
	}
}

func newOIDCServer(t *testing.T, issuerURL string, mutate func(*Config)) *Server {
	t.Helper()
	cfg := testConfig()
	cfg.AdminToken = ""
	cfg.OIDCIssuer = issuerURL
	cfg.OIDCAudience = "axl-test"
	cfg.OIDCRoleMap = map[string][]string{
		"Axolotl-Release": {"release"},
		"Platform Admins": {"admin"},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func echoOperatorHandler(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{
		"operator": Operator(c),
		"roles":    Roles(c),
	})
}

func TestRequireRolesStaticAdminFallback(t *testing.T) {
	cfg := testConfig()
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/release", echoOperatorHandler, s.RequireRoles("release"))

	rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
		t.Fatalf("missing token status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("401 missing WWW-Authenticate")
	}
	rec = doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d", rec.Code)
	}
	rec = doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + cfg.AdminToken})
	if rec.Code != http.StatusOK {
		t.Fatalf("static admin token status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["operator"] != "" || body["roles"] != nil {
		t.Fatalf("static token must not set OIDC context: %v", body)
	}
}

func TestRequireRolesUnconfigured(t *testing.T) {
	cfg := testConfig()
	cfg.AdminToken = ""
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/release", echoOperatorHandler, s.RequireRoles("release"))
	rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "admin_auth_unconfigured") {
		t.Fatalf("unconfigured status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireRolesOIDCVerification(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	keys := newOIDCTestKeys(t)
	var mu sync.Mutex
	var jwksHits int
	var mux *http.ServeMux
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":   "http://" + r.Host,
				"jwks_uri": "http://" + r.Host + "/jwks",
			})
		case "/jwks":
			mu.Lock()
			jwksHits++
			mu.Unlock()
			writeJWKS(w, []map[string]any{
				rsaJWK("rsa-1", &keys.rsaKey.PublicKey, "RS256"),
				ecJWK("ec-1", "P-256", &keys.ecKey.PublicKey),
				edJWK("ed-1", keys.edPub),
			}, "public, max-age=60")
		default:
			http.NotFound(w, r)
		}
	}))
	defer jwksServer.Close()
	mux = http.NewServeMux()
	_ = mux

	issuer := jwksServer.URL
	s := newOIDCServer(t, issuer, nil)
	s.now = func() time.Time { return now }
	// Rebuild the verifier so it uses the fixed test clock.
	s.oidc = newOIDCVerifier(s.cfg, s.now, s.logger)
	s.Echo.GET("/release", echoOperatorHandler, s.RequireRoles("release"))
	s.Echo.GET("/raw", echoOperatorHandler, s.RequireRoles("analytics.raw"))
	s.Echo.GET("/any", echoOperatorHandler, s.RequireRoles())

	tokenFor := func(method jwt.SigningMethod, key any, kid string, mutate func(jwt.MapClaims)) string {
		claims := defaultOIDCClaims(issuer, "axl-test", now)
		if mutate != nil {
			mutate(claims)
		}
		return signOIDCToken(t, method, key, kid, claims)
	}

	t.Run("valid token mapped role and operator", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["roles"] = []string{"Axolotl-Release"}
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["operator"] != "alice@example.com" {
			t.Fatalf("operator=%v", body["operator"])
		}
		roles, _ := body["roles"].([]any)
		if len(roles) != 1 || roles[0] != "release" {
			t.Fatalf("roles=%v", body["roles"])
		}
	})

	t.Run("ecdsa and ed25519 algorithms", func(t *testing.T) {
		for name, tc := range map[string]struct {
			method jwt.SigningMethod
			key    any
			kid    string
		}{
			"ES256": {jwt.SigningMethodES256, keys.ecKey, "ec-1"},
			"EdDSA": {jwt.SigningMethodEdDSA, keys.edKey, "ed-1"},
		} {
			t.Run(name, func(t *testing.T) {
				token := tokenFor(tc.method, tc.key, tc.kid, func(c jwt.MapClaims) {
					c["roles"] = "release"
				})
				rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + token})
				if rec.Code != http.StatusOK {
					t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("missing role forbidden", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["roles"] = []string{"something-else"}
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"forbidden"`) {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("admin role implies all", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["roles"] = []string{"Platform Admins"}
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/raw", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("unmapped role passes through and comma string splits", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["roles"] = "other, release"
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("empty required accepts any valid token", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", nil)
		rec := doRequest(t, s.Echo, http.MethodGet, "/any", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("operator falls back to sub", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			delete(c, "email")
			c["sub"] = "sub-operator"
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/any", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"operator":"sub-operator"`) {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	unauthorizedCases := []struct {
		name  string
		token string
	}{
		{"missing sub and email", tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			delete(c, "email")
			delete(c, "sub")
		})},
		{"expired", tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["exp"] = now.Add(-2 * time.Minute).Unix()
		})},
		{"nbf in future", tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["nbf"] = now.Add(2 * time.Minute).Unix()
		})},
		{"wrong audience", tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["aud"] = "other-audience"
		})},
		{"wrong issuer", tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["iss"] = "https://wrong.example"
		})},
		{"unknown kid", tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "missing-kid", nil)},
		{"bad signature", tokenFor(jwt.SigningMethodRS256, mustRSAKey(t), "rsa-1", nil)},
		{"malformed", "not-a-jwt"},
		{"alg none", func() string {
			tok := jwt.NewWithClaims(jwt.SigningMethodNone, defaultOIDCClaims(issuer, "axl-test", now))
			s, err := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
			if err != nil {
				t.Fatalf("none token: %v", err)
			}
			return s
		}()},
		{"hmac alg", tokenFor(jwt.SigningMethodHS256, []byte("secret"), "rsa-1", nil)},
	}
	for _, tc := range unauthorizedCases {
		t.Run("unauthorized/"+tc.name, func(t *testing.T) {
			rec := doRequest(t, s.Echo, http.MethodGet, "/any", nil, map[string]string{"Authorization": "Bearer " + tc.token})
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"unauthorized"`) {
				t.Fatalf("body=%s", rec.Body.String())
			}
		})
	}

	t.Run("audience array accepted", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["aud"] = []string{"another", "axl-test"}
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/any", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("clock leeway", func(t *testing.T) {
		token := tokenFor(jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func(c jwt.MapClaims) {
			c["exp"] = now.Add(-20 * time.Second).Unix()
		})
		rec := doRequest(t, s.Echo, http.MethodGet, "/any", nil, map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusOK {
			t.Fatalf("within leeway status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	mu.Lock()
	if jwksHits < 1 {
		t.Errorf("jwks hits = %d", jwksHits)
	}
	mu.Unlock()
}

func mustRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	return key
}

func TestRequireRolesDefaultRoles(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	keys := newOIDCTestKeys(t)
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"jwks_uri": "http://" + r.Host + "/jwks"})
		case "/jwks":
			writeJWKS(w, []map[string]any{rsaJWK("rsa-1", &keys.rsaKey.PublicKey, "RS256")}, "max-age=60")
		default:
			http.NotFound(w, r)
		}
	}))
	defer jwksServer.Close()

	s := newOIDCServer(t, jwksServer.URL, func(cfg *Config) {
		cfg.OIDCDefaultRoles = []string{"release"}
		cfg.OIDCRoleClaim = "groups"
	})
	s.now = func() time.Time { return now }
	s.oidc = newOIDCVerifier(s.cfg, s.now, s.logger)
	s.Echo.GET("/release", echoOperatorHandler, s.RequireRoles("release"))

	claims := defaultOIDCClaims(jwksServer.URL, "axl-test", now)
	delete(claims, "roles")
	token := signOIDCToken(t, jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", claims)
	rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequireRolesStaticTokenStillAllowedWithOIDC(t *testing.T) {
	keys := newOIDCTestKeys(t)
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jwks" {
			writeJWKS(w, []map[string]any{rsaJWK("rsa-1", &keys.rsaKey.PublicKey, "RS256")}, "max-age=60")
			return
		}
		http.NotFound(w, r)
	}))
	defer jwksServer.Close()

	s := newOIDCServer(t, jwksServer.URL, func(cfg *Config) {
		cfg.AdminToken = "static-admin"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
	})
	s.Echo.GET("/release", echoOperatorHandler, s.RequireRoles("release"))
	staticAuth := map[string]string{"Authorization": "Bearer " + s.cfg.AdminToken}
	rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, staticAuth)
	if rec.Code != http.StatusOK {
		t.Fatalf("static token status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A token that is neither the static admin token nor a valid JWT is 401.
	rec = doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer other"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token status=%d", rec.Code)
	}
}

func TestOIDCJWKSCacheAndKidRefresh(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	keyA := mustRSAKey(t)
	keyB := mustRSAKey(t)
	keyC := mustRSAKey(t)
	keyD := mustRSAKey(t)
	var mu sync.Mutex
	active := map[string]map[string]any{"kid-a": rsaJWK("kid-a", &keyA.PublicKey, "RS256")}
	hits := 0
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jwks" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		hits++
		keys := make([]map[string]any, 0, len(active))
		for _, key := range active {
			keys = append(keys, key)
		}
		mu.Unlock()
		writeJWKS(w, keys, "max-age=1")
	}))
	defer jwksServer.Close()

	s := newOIDCServer(t, jwksServer.URL, func(cfg *Config) {
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
		cfg.OIDCRoleMap = nil
		cfg.OIDCDefaultRoles = []string{"release"}
	})
	clock := now
	s.now = func() time.Time { return clock }
	s.oidc = newOIDCVerifier(s.cfg, s.now, s.logger)
	s.Echo.GET("/release", echoOperatorHandler, s.RequireRoles("release"))

	token := func(key *rsa.PrivateKey, kid string) string {
		return signOIDCToken(t, jwt.SigningMethodRS256, key, kid, defaultOIDCClaims(jwksServer.URL, "axl-test", now))
	}
	do := func(tok string) int {
		rec := doRequest(t, s.Echo, http.MethodGet, "/release", nil, map[string]string{"Authorization": "Bearer " + tok})
		return rec.Code
	}
	getHits := func() int {
		mu.Lock()
		defer mu.Unlock()
		return hits
	}

	if code := do(token(keyA, "kid-a")); code != http.StatusOK {
		t.Fatalf("key A status=%d", code)
	}
	if got := getHits(); got != 1 {
		t.Fatalf("hits after first fetch = %d, want 1", got)
	}
	if code := do(token(keyA, "kid-a")); code != http.StatusOK {
		t.Fatalf("cached key A status=%d", code)
	}
	if got := getHits(); got != 1 {
		t.Fatalf("hits after cached request = %d, want 1", got)
	}

	// Rotate JWKS to key B: unknown kid triggers a refresh.
	mu.Lock()
	active = map[string]map[string]any{"kid-b": rsaJWK("kid-b", &keyB.PublicKey, "RS256")}
	mu.Unlock()
	if code := do(token(keyB, "kid-b")); code != http.StatusOK {
		t.Fatalf("key B after refresh status=%d", code)
	}
	if got := getHits(); got != 2 {
		t.Fatalf("hits after kid refresh = %d, want 2", got)
	}

	// A second unknown kid immediately is rate limited.
	if code := do(token(keyC, "kid-c")); code != http.StatusUnauthorized {
		t.Fatalf("rate-limited unknown kid status=%d", code)
	}
	if got := getHits(); got != 2 {
		t.Fatalf("hits after rate-limited refresh = %d, want 2", got)
	}

	// After the unknown-kid rate limit elapses a new kid can refresh again.
	mu.Lock()
	active = map[string]map[string]any{"kid-d": rsaJWK("kid-d", &keyD.PublicKey, "RS256")}
	mu.Unlock()
	clock = clock.Add(31 * time.Second)
	if code := do(token(keyD, "kid-d")); code != http.StatusOK {
		t.Fatalf("key D after rate limit status=%d", code)
	}
	if got := getHits(); got != 3 {
		t.Fatalf("hits after rate limit refresh = %d, want 3", got)
	}

	// Cache-Control max-age=1 expires the JWKS cache.
	clock = clock.Add(2 * time.Second)
	if code := do(token(keyD, "kid-d")); code != http.StatusOK {
		t.Fatalf("key D after cache expiry status=%d", code)
	}
	if got := getHits(); got != 4 {
		t.Fatalf("hits after cache expiry = %d, want 4", got)
	}
}

func TestAuthorizeOIDCRejectsStaticToken(t *testing.T) {
	keys := newOIDCTestKeys(t)
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jwks" {
			writeJWKS(w, []map[string]any{rsaJWK("rsa-1", &keys.rsaKey.PublicKey, "RS256")}, "max-age=60")
			return
		}
		http.NotFound(w, r)
	}))
	defer jwksServer.Close()

	s := newOIDCServer(t, jwksServer.URL, func(cfg *Config) {
		cfg.AdminToken = "static-admin"
		cfg.OIDCJWKSURL = jwksServer.URL + "/jwks"
	})
	s.Echo.GET("/raw", func(c *echo.Context) error {
		if apiErr := s.AuthorizeOIDC(c, "analytics.raw"); apiErr != nil {
			return apiErr
		}
		return echoOperatorHandler(c)
	})

	staticAuth := map[string]string{"Authorization": "Bearer " + s.cfg.AdminToken}
	rec := doRequest(t, s.Echo, http.MethodGet, "/raw", nil, staticAuth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("static token via AuthorizeOIDC status=%d", rec.Code)
	}
	token := signOIDCToken(t, jwt.SigningMethodRS256, keys.rsaKey, "rsa-1", func() jwt.MapClaims {
		claims := defaultOIDCClaims(jwksServer.URL, "axl-test", time.Now())
		claims["roles"] = []string{"analytics.raw"}
		return claims
	}())
	rec = doRequest(t, s.Echo, http.MethodGet, "/raw", nil, map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != http.StatusOK {
		t.Fatalf("OIDC raw role status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestConfigOIDCFromLookup(t *testing.T) {
	cfg, err := ConfigFromLookup(mapLookup(map[string]string{
		EnvServiceName:      "svc",
		EnvOIDCIssuer:       "https://issuer.example",
		EnvOIDCAudience:     "axl-aud",
		EnvOIDCJWKSURL:      "https://issuer.example/certs",
		EnvOIDCRoleClaim:    "groups",
		EnvOIDCRoleMap:      `{"Axolotl-Release":"release","Platform Admins":["admin","ops"]}`,
		EnvOIDCDefaultRoles: "release, viewer, release",
	}))
	if err != nil {
		t.Fatalf("ConfigFromLookup: %v", err)
	}
	if !cfg.OIDCEnabled() {
		t.Fatalf("OIDCEnabled = false")
	}
	if cfg.OIDCIssuer != "https://issuer.example" || cfg.OIDCAudience != "axl-aud" ||
		cfg.OIDCJWKSURL != "https://issuer.example/certs" || cfg.OIDCRoleClaim != "groups" {
		t.Fatalf("oidc config = %+v", cfg)
	}
	if got := cfg.OIDCRoleMap["Axolotl-Release"]; len(got) != 1 || got[0] != "release" {
		t.Fatalf("role map release = %v", got)
	}
	if got := cfg.OIDCRoleMap["Platform Admins"]; len(got) != 2 || got[0] != "admin" || got[1] != "ops" {
		t.Fatalf("role map admin = %v", got)
	}
	if len(cfg.OIDCDefaultRoles) != 2 || cfg.OIDCDefaultRoles[0] != "release" || cfg.OIDCDefaultRoles[1] != "viewer" {
		t.Fatalf("default roles = %v", cfg.OIDCDefaultRoles)
	}
}

func TestConfigOIDCDefaultsAndValidation(t *testing.T) {
	cfg, err := ConfigFromLookup(mapLookup(map[string]string{EnvServiceName: "svc"}))
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	if cfg.OIDCEnabled() {
		t.Fatalf("OIDC should default disabled")
	}
	if cfg.OIDCRoleClaim != DefaultOIDCRoleClaim {
		t.Fatalf("default role claim = %q", cfg.OIDCRoleClaim)
	}

	invalid := []struct {
		name string
		env  map[string]string
	}{
		{"issuer only", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example"}},
		{"audience only", map[string]string{EnvServiceName: "svc", EnvOIDCAudience: "aud"}},
		{"role map only", map[string]string{EnvServiceName: "svc", EnvOIDCRoleMap: `{"a":"b"}`}},
		{"default roles only", map[string]string{EnvServiceName: "svc", EnvOIDCDefaultRoles: "release"}},
		{"role claim only", map[string]string{EnvServiceName: "svc", EnvOIDCRoleClaim: "roles"}},
		{"relative issuer", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "/issuer", EnvOIDCAudience: "aud"}},
		{"ftp issuer", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "ftp://issuer.example", EnvOIDCAudience: "aud"}},
		{"bad jwks url", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example", EnvOIDCAudience: "aud", EnvOIDCJWKSURL: "not-a-url"}},
		{"role map invalid json", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example", EnvOIDCAudience: "aud", EnvOIDCRoleMap: "{"}},
		{"role map array root", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example", EnvOIDCAudience: "aud", EnvOIDCRoleMap: `["release"]`}},
		{"role map number", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example", EnvOIDCAudience: "aud", EnvOIDCRoleMap: `{"a": 1}`}},
		{"role map null value", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example", EnvOIDCAudience: "aud", EnvOIDCRoleMap: `{"a": null}`}},
		{"role map empty role", map[string]string{EnvServiceName: "svc", EnvOIDCIssuer: "https://issuer.example", EnvOIDCAudience: "aud", EnvOIDCRoleMap: `{"a": ["release", ""]}`}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ConfigFromLookup(mapLookup(tc.env)); err == nil {
				t.Fatalf("expected error for %v", tc.env)
			}
		})
	}

	base := testConfig()
	base.OIDCIssuer = "https://issuer.example"
	if err := base.Validate(); err == nil {
		t.Fatalf("programmatic partial OIDC config should fail validation")
	}
	base.OIDCAudience = "aud"
	base.OIDCJWKSURL = "https://issuer.example/certs"
	if err := base.Validate(); err != nil {
		t.Fatalf("valid OIDC config rejected: %v", err)
	}
	base.OIDCRoleMap = map[string][]string{"": {"release"}}
	if err := base.Validate(); err == nil {
		t.Fatalf("empty role map key should fail validation")
	}
}
