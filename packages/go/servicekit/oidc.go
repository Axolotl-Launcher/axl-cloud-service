// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v5"
)

const (
	// OIDC clock skew allowed when validating exp and nbf claims.
	oidcClockLeeway = 30 * time.Second
	// Default cache lifetime for JWKS and discovery documents when the server
	// does not send a Cache-Control max-age directive.
	defaultOIDCCacheTTL = 5 * time.Minute
	// Minimum interval between JWKS refreshes triggered by an unknown key ID.
	oidcUnknownKidRefreshInterval = 30 * time.Second
	oidcHTTPTimeout               = 5 * time.Second
	oidcMaxDocumentBytes          = 1 << 20
)

var supportedOIDCAlgs = []string{
	"RS256", "RS384", "RS512",
	"ES256", "ES384",
	"EdDSA",
}

type oidcKey struct {
	kid string
	kty string
	alg string
	crv string
	pub crypto.PublicKey
}

func (k oidcKey) supportsAlg(alg string) bool {
	if k.alg != "" && k.alg != alg {
		return false
	}
	switch alg {
	case "RS256", "RS384", "RS512":
		return k.kty == "RSA"
	case "ES256":
		return k.kty == "EC" && k.crv == "P-256"
	case "ES384":
		return k.kty == "EC" && k.crv == "P-384"
	case "EdDSA":
		return k.kty == "OKP" && k.crv == "Ed25519"
	default:
		return false
	}
}

type oidcIdentity struct {
	Operator string
	Roles    []string
}

type oidcVerifier struct {
	issuer       string
	audience     string
	jwksURL      string
	roleClaim    string
	roleMap      map[string][]string
	defaultRoles []string

	client *http.Client
	now    func() time.Time
	logger *slog.Logger

	mu               sync.Mutex
	keys             []oidcKey
	jwksFetched      bool
	jwksExpiry       time.Time
	discoveryURI     string
	discoveryFetched bool
	discoveryExpiry  time.Time
	lastRefresh      time.Time

	refreshMu sync.Mutex
}

func newOIDCVerifier(cfg Config, now func() time.Time, logger *slog.Logger) *oidcVerifier {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	roleMap := make(map[string][]string, len(cfg.OIDCRoleMap))
	for k, v := range cfg.OIDCRoleMap {
		roles := make([]string, len(v))
		copy(roles, v)
		roleMap[k] = roles
	}
	defaultRoles := make([]string, len(cfg.OIDCDefaultRoles))
	copy(defaultRoles, cfg.OIDCDefaultRoles)
	return &oidcVerifier{
		issuer:       cfg.OIDCIssuer,
		audience:     cfg.OIDCAudience,
		jwksURL:      cfg.OIDCJWKSURL,
		roleClaim:    cfg.effectiveOIDCRoleClaim(),
		roleMap:      roleMap,
		defaultRoles: defaultRoles,
		client:       &http.Client{Timeout: oidcHTTPTimeout},
		now:          now,
		logger:       logger,
	}
}

// OIDCEnabled reports whether OIDC bearer-token authentication is configured
// on the server.
func (s *Server) OIDCEnabled() bool {
	return s != nil && s.oidc != nil
}

// RequireRoles returns middleware that requires either the static admin token
// (full admin fallback) or a valid OIDC bearer token carrying at least one of
// the required roles. The role "admin" implies every required role. Passing no
// required roles accepts any authenticated OIDC token.
//
// When neither a static admin token nor OIDC is configured the middleware
// behaves like AdminAuth and responds with 503 admin_auth_unconfigured.
// Missing or invalid credentials respond with 401 unauthorized. Valid tokens
// without a required role respond with 403 forbidden.
func (s *Server) RequireRoles(required ...string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if apiErr := s.AuthorizeRoles(c, required...); apiErr != nil {
				return apiErr
			}
			return next(c)
		}
	}
}

// AuthorizeRoles performs the admin authentication and role check used by
// RequireRoles. It returns nil when the request is authorized. On success with
// OIDC the resolved operator identity and roles are stored in the request
// context.
func (s *Server) AuthorizeRoles(c *echo.Context, required ...string) *APIError {
	if s == nil || c == nil {
		return ServiceUnavailable("admin_auth_unconfigured", "admin authentication is not configured")
	}
	staticToken := s.cfg.AdminToken
	oidcEnabled := s.oidc != nil
	if staticToken == "" && !oidcEnabled {
		return ServiceUnavailable("admin_auth_unconfigured", "admin authentication is not configured")
	}
	presented, ok := bearerToken(c.Request().Header.Get(HeaderAuthorization))
	if !ok {
		return unauthorizedAdmin(c)
	}
	if staticToken != "" && ConstantTimeEqual(presented, staticToken) {
		return nil
	}
	if !oidcEnabled {
		return unauthorizedAdmin(c)
	}
	identity, err := s.oidc.verify(c.Request().Context(), presented)
	if err != nil {
		s.logger.Debug("oidc token rejected", "error", err)
		return unauthorizedAdmin(c)
	}
	c.Set(ctxKeyOperator, identity.Operator)
	c.Set(ctxKeyRoles, identity.Roles)
	if !rolesAllowed(identity.Roles, required) {
		return Forbidden("forbidden", "insufficient role")
	}
	return nil
}

// AuthorizeOIDC verifies the request's OIDC bearer token and enforces the
// required roles without accepting the static admin token as a fallback. On
// success the operator identity and roles are stored in the request context.
// It is intended for endpoints with their own static fallback credentials.
func (s *Server) AuthorizeOIDC(c *echo.Context, required ...string) *APIError {
	if s == nil || c == nil || s.oidc == nil {
		return ServiceUnavailable("admin_auth_unconfigured", "admin authentication is not configured")
	}
	presented, ok := bearerToken(c.Request().Header.Get(HeaderAuthorization))
	if !ok {
		return unauthorizedOIDC(c)
	}
	identity, err := s.oidc.verify(c.Request().Context(), presented)
	if err != nil {
		s.logger.Debug("oidc token rejected", "error", err)
		return unauthorizedOIDC(c)
	}
	c.Set(ctxKeyOperator, identity.Operator)
	c.Set(ctxKeyRoles, identity.Roles)
	if !rolesAllowed(identity.Roles, required) {
		return Forbidden("forbidden", "insufficient role")
	}
	return nil
}

func unauthorizedAdmin(c *echo.Context) *APIError {
	c.Response().Header().Set("WWW-Authenticate", `Bearer realm="admin"`)
	return Unauthorized("unauthorized", "missing or invalid admin token")
}

func unauthorizedOIDC(c *echo.Context) *APIError {
	c.Response().Header().Set("WWW-Authenticate", `Bearer realm="admin"`)
	return Unauthorized("unauthorized", "missing or invalid bearer token")
}

func rolesAllowed(roles, required []string) bool {
	if len(required) == 0 {
		return true
	}
	has := make(map[string]bool, len(roles))
	for _, role := range roles {
		if role == "admin" {
			return true
		}
		has[role] = true
	}
	for _, role := range required {
		if has[role] {
			return true
		}
	}
	return false
}

func (v *oidcVerifier) verify(ctx context.Context, raw string) (*oidcIdentity, error) {
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		alg, _ := t.Header["alg"].(string)
		if !isSupportedOIDCAlg(alg) {
			return nil, fmt.Errorf("unsupported signing algorithm")
		}
		kid, _ := t.Header["kid"].(string)
		return v.keyFor(ctx, kid, alg)
	},
		jwt.WithValidMethods(supportedOIDCAlgs),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithLeeway(oidcClockLeeway),
		jwt.WithTimeFunc(v.now),
	)
	if err != nil {
		return nil, err
	}
	if token == nil || !token.Valid {
		return nil, errors.New("invalid token")
	}

	email := claimString(claims, "email")
	sub := claimString(claims, "sub")
	name := claimString(claims, "name")
	if email == "" && sub == "" {
		return nil, errors.New("token missing sub and email")
	}
	operator := email
	if operator == "" {
		operator = sub
	}
	if operator == "" {
		operator = name
	}
	if operator == "" {
		return nil, errors.New("token missing operator identity")
	}
	return &oidcIdentity{
		Operator: operator,
		Roles:    v.resolveRoles(claims),
	}, nil
}

func isSupportedOIDCAlg(alg string) bool {
	for _, supported := range supportedOIDCAlgs {
		if alg == supported {
			return true
		}
	}
	return false
}

func claimString(claims jwt.MapClaims, key string) string {
	if v, ok := claims[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func (v *oidcVerifier) resolveRoles(claims jwt.MapClaims) []string {
	var rawValues []string
	switch value := claims[v.roleClaim].(type) {
	case string:
		rawValues = splitRoleValues(value)
	case []string:
		for _, item := range value {
			if item = strings.TrimSpace(item); item != "" {
				rawValues = append(rawValues, item)
			}
		}
	case []any:
		for _, item := range value {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					rawValues = append(rawValues, s)
				}
			}
		}
	}

	var roles []string
	seen := make(map[string]bool)
	add := func(role string) {
		role = strings.TrimSpace(role)
		if role == "" || seen[role] {
			return
		}
		seen[role] = true
		roles = append(roles, role)
	}
	for _, value := range rawValues {
		if mapped, ok := v.roleMap[value]; ok {
			for _, role := range mapped {
				add(role)
			}
			continue
		}
		add(value)
	}
	for _, role := range v.defaultRoles {
		add(role)
	}
	return roles
}

func splitRoleValues(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
}

func (v *oidcVerifier) keyFor(ctx context.Context, kid, alg string) (crypto.PublicKey, error) {
	v.mu.Lock()
	now := v.now()
	fetched := v.jwksFetched && now.Before(v.jwksExpiry)
	keys := append([]oidcKey(nil), v.keys...)
	v.mu.Unlock()

	if fetched {
		if key, found, kidKnown := selectOIDCKey(keys, kid, alg); found {
			return key.pub, nil
		} else if kidKnown {
			return nil, errors.New("signing key is not compatible with token algorithm")
		}
		if kid == "" {
			return nil, errors.New("token missing kid with multiple signing keys")
		}
	} else {
		// Cache is empty or expired: refresh unconditionally below.
	}

	if err := v.refreshKeys(ctx, kid, fetched); err != nil {
		return nil, err
	}

	v.mu.Lock()
	keys = append([]oidcKey(nil), v.keys...)
	v.mu.Unlock()
	if key, found, _ := selectOIDCKey(keys, kid, alg); found {
		return key.pub, nil
	}
	return nil, errors.New("signing key not found")
}

// selectOIDCKey returns a key matching kid and alg. The second result reports
// whether a usable key was found; the third reports whether any key with the
// requested kid exists at all.
func selectOIDCKey(keys []oidcKey, kid, alg string) (oidcKey, bool, bool) {
	if kid == "" {
		if len(keys) == 1 && keys[0].supportsAlg(alg) {
			return keys[0], true, true
		}
		return oidcKey{}, false, len(keys) == 1
	}
	kidKnown := false
	for _, key := range keys {
		if key.kid != kid {
			continue
		}
		kidKnown = true
		if key.supportsAlg(alg) {
			return key, true, true
		}
	}
	return oidcKey{}, false, kidKnown
}

func (v *oidcVerifier) refreshKeys(ctx context.Context, unknownKid string, hadFreshCache bool) error {
	v.refreshMu.Lock()
	defer v.refreshMu.Unlock()

	now := v.now()
	v.mu.Lock()
	if v.jwksFetched && now.Before(v.jwksExpiry) {
		// Another request refreshed the cache while we waited.
		if unknownKid == "" {
			v.mu.Unlock()
			return nil
		}
		for _, key := range v.keys {
			if key.kid == unknownKid {
				v.mu.Unlock()
				return nil
			}
		}
	}
	if hadFreshCache && unknownKid != "" && !v.lastRefresh.IsZero() && now.Sub(v.lastRefresh) < oidcUnknownKidRefreshInterval {
		v.mu.Unlock()
		return errors.New("signing key refresh rate limited")
	}
	if hadFreshCache && unknownKid != "" {
		v.lastRefresh = now
	}
	v.mu.Unlock()

	jwksURL, err := v.resolveJWKSURL(ctx)
	if err != nil {
		return err
	}
	keys, ttl, err := v.fetchJWKS(ctx, jwksURL)
	if err != nil {
		return err
	}

	v.mu.Lock()
	v.keys = keys
	v.jwksFetched = true
	v.jwksExpiry = v.now().Add(ttl)
	v.mu.Unlock()
	return nil
}

func (v *oidcVerifier) resolveJWKSURL(ctx context.Context) (string, error) {
	if v.jwksURL != "" {
		return v.jwksURL, nil
	}
	now := v.now()
	v.mu.Lock()
	if v.discoveryFetched && now.Before(v.discoveryExpiry) && v.discoveryURI != "" {
		uri := v.discoveryURI
		v.mu.Unlock()
		return uri, nil
	}
	v.mu.Unlock()

	discoveryURL := strings.TrimRight(v.issuer, "/") + "/.well-known/openid-configuration"
	doc, header, err := v.getJSON(ctx, discoveryURL)
	if err != nil {
		v.logger.Warn("oidc discovery fetch failed", "url", discoveryURL, "error", err)
		return "", fmt.Errorf("oidc discovery failed")
	}
	var parsed struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.Unmarshal(doc, &parsed); err != nil || strings.TrimSpace(parsed.JWKSURI) == "" {
		return "", errors.New("oidc discovery document missing jwks_uri")
	}
	jwksURI := strings.TrimSpace(parsed.JWKSURI)
	if err := validateAbsoluteHTTPURL("jwks_uri", jwksURI); err != nil {
		return "", errors.New("oidc discovery document has invalid jwks_uri")
	}
	ttl := cacheTTLFromHeader(header, defaultOIDCCacheTTL)
	v.mu.Lock()
	v.discoveryURI = jwksURI
	v.discoveryFetched = true
	v.discoveryExpiry = v.now().Add(ttl)
	v.mu.Unlock()
	return jwksURI, nil
}

func (v *oidcVerifier) fetchJWKS(ctx context.Context, jwksURL string) ([]oidcKey, time.Duration, error) {
	body, header, err := v.getJSON(ctx, jwksURL)
	if err != nil {
		v.logger.Warn("oidc jwks fetch failed", "url", jwksURL, "error", err)
		return nil, 0, fmt.Errorf("oidc jwks fetch failed")
	}
	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, 0, errors.New("oidc jwks document is malformed")
	}
	keys := make([]oidcKey, 0, len(doc.Keys))
	for _, raw := range doc.Keys {
		key, err := parseJWK(raw)
		if err != nil {
			v.logger.Warn("oidc jwks skipping invalid key", "error", err)
			continue
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, 0, errors.New("oidc jwks document has no usable keys")
	}
	return keys, cacheTTLFromHeader(header, defaultOIDCCacheTTL), nil
}

func (v *oidcVerifier) getJSON(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, oidcMaxDocumentBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > oidcMaxDocumentBytes {
		return nil, nil, errors.New("document too large")
	}
	return body, resp.Header, nil
}

func cacheTTLFromHeader(header http.Header, defaultTTL time.Duration) time.Duration {
	if header == nil {
		return defaultTTL
	}
	ttl := defaultTTL
	found := false
	for _, value := range header.Values("Cache-Control") {
		for _, part := range strings.Split(value, ",") {
			directive := strings.ToLower(strings.TrimSpace(part))
			switch {
			case directive == "no-store" || directive == "no-cache":
				if !found {
					ttl = 0
				}
			case strings.HasPrefix(directive, "max-age="):
				raw := strings.Trim(strings.TrimSpace(strings.TrimPrefix(directive, "max-age=")), `"`)
				if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
					ttl = time.Duration(secs) * time.Second
					found = true
				}
			}
		}
	}
	return ttl
}

func parseJWK(raw json.RawMessage) (oidcKey, error) {
	var doc struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		Crv string `json:"crv"`
		N   string `json:"n"`
		E   string `json:"e"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return oidcKey{}, err
	}
	if doc.Use != "" && doc.Use != "sig" {
		return oidcKey{}, errors.New("key is not a signing key")
	}
	key := oidcKey{
		kid: doc.Kid,
		kty: doc.Kty,
		alg: doc.Alg,
		crv: doc.Crv,
	}
	switch doc.Kty {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(doc.N)
		if err != nil || len(nBytes) == 0 {
			return oidcKey{}, errors.New("invalid RSA modulus")
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(doc.E)
		if err != nil || len(eBytes) == 0 {
			return oidcKey{}, errors.New("invalid RSA exponent")
		}
		eBig := new(big.Int).SetBytes(eBytes)
		if !eBig.IsInt64() {
			return oidcKey{}, errors.New("RSA exponent out of range")
		}
		exp := int(eBig.Int64())
		if exp < 3 {
			return oidcKey{}, errors.New("invalid RSA exponent")
		}
		key.pub = &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: exp}
	case "EC":
		var curve elliptic.Curve
		switch doc.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		default:
			return oidcKey{}, errors.New("unsupported EC curve")
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(doc.X)
		if err != nil || len(xBytes) == 0 {
			return oidcKey{}, errors.New("invalid EC x coordinate")
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(doc.Y)
		if err != nil || len(yBytes) == 0 {
			return oidcKey{}, errors.New("invalid EC y coordinate")
		}
		x := new(big.Int).SetBytes(xBytes)
		y := new(big.Int).SetBytes(yBytes)
		if !curve.IsOnCurve(x, y) {
			return oidcKey{}, errors.New("EC point is not on curve")
		}
		key.pub = &ecdsa.PublicKey{Curve: curve, X: x, Y: y}
	case "OKP":
		if doc.Crv != "Ed25519" {
			return oidcKey{}, errors.New("unsupported OKP curve")
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(doc.X)
		if err != nil || len(xBytes) != ed25519.PublicKeySize {
			return oidcKey{}, errors.New("invalid Ed25519 public key")
		}
		key.pub = ed25519.PublicKey(xBytes)
	default:
		return oidcKey{}, errors.New("unsupported key type")
	}
	return key, nil
}
