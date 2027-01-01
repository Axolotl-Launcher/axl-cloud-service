// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Default configuration values used by DefaultConfig and the environment
// loader.
const (
	DefaultHTTPAddr          = ":8080"
	DefaultInternalAddr      = ":9090"
	DefaultLogLevel          = "info"
	DefaultTrustedProxyCIDRs = "127.0.0.0/8,::1/128"
	DefaultRequestTimeout    = 15 * time.Second
	DefaultMaxBodyBytes      = int64(1 << 20) // 1 MiB
	DefaultOIDCRoleClaim     = "roles"
)

// Environment variables read by LoadConfigFromEnv. Secret values are never
// logged.
const (
	EnvServiceName       = "SERVICE_NAME"
	EnvServiceVersion    = "SERVICE_VERSION"
	EnvHTTPAddr          = "HTTP_ADDR"
	EnvInternalAddr      = "INTERNAL_ADDR"
	EnvLogLevel          = "LOG_LEVEL"
	EnvTrustedProxyCIDRs = "TRUSTED_PROXY_CIDRS"
	EnvAdminToken        = "ADMIN_TOKEN"
	EnvServiceToken      = "INTERNAL_SERVICE_TOKEN"
	EnvWebhookSecret     = "GITHUB_WEBHOOK_SECRET"
	EnvRequestTimeout    = "REQUEST_TIMEOUT"
	EnvMaxBodyBytes      = "MAX_BODY_BYTES"
	EnvOIDCIssuer        = "OIDC_ISSUER"
	EnvOIDCAudience      = "OIDC_AUDIENCE"
	EnvOIDCJWKSURL       = "OIDC_JWKS_URL"
	EnvOIDCRoleClaim     = "OIDC_ROLE_CLAIM"
	EnvOIDCRoleMap       = "OIDC_ROLE_MAP"
	EnvOIDCDefaultRoles  = "OIDC_DEFAULT_ROLES"
)

// Config is the shared runtime configuration of a Go service.
//
// Secrets (AdminToken, ServiceToken, WebhookSecret) are intentionally never
// included in log output; Config implements slog.LogValuer and fmt.Stringer
// with redacted representations.
type Config struct {
	// ServiceName identifies the service in logs, health responses and
	// metric labels. It is required and limited to [A-Za-z0-9._-].
	ServiceName string
	// Version is the deployed build version. It is optional but should be set
	// by release builds.
	Version string
	// HTTPAddr is the public listener address (host:port). Use a leading colon
	// to listen on all interfaces, e.g. ":8080".
	HTTPAddr string
	// InternalAddr is the internal listener address that only serves /metrics.
	// An empty value disables the internal listener.
	InternalAddr string
	// LogLevel is one of "debug", "info", "warn" or "error".
	LogLevel string
	// TrustedProxyCIDRs is a comma-separated list of proxy CIDR ranges whose
	// forwarding headers (X-Forwarded-For, X-Real-IP) are trusted. An empty
	// value trusts no proxy.
	TrustedProxyCIDRs string
	// AdminToken protects administrative routes. When empty, admin-protected
	// routes respond with 503 admin_auth_unconfigured.
	AdminToken string
	// ServiceToken protects service-to-service routes. When empty, protected
	// routes respond with 503 service_auth_unconfigured.
	ServiceToken string
	// WebhookSecret verifies GitHub webhook payloads (HMAC-SHA256). When empty,
	// webhook routes respond with 503 webhook_secret_unconfigured.
	WebhookSecret string
	// RequestTimeout bounds request handling. It must be positive.
	RequestTimeout time.Duration
	// MaxBodyBytes limits request bodies. It must be positive.
	MaxBodyBytes int64

	// OIDCIssuer is the expected exact "iss" claim of OIDC access tokens and
	// the base URL for OIDC discovery when OIDCJWKSURL is empty. OIDC is
	// disabled when all OIDC settings are empty.
	OIDCIssuer string
	// OIDCAudience is the expected audience ("aud" claim) of OIDC access
	// tokens. It is required when OIDC is enabled.
	OIDCAudience string
	// OIDCJWKSURL optionally overrides the JWKS endpoint discovered from
	// OIDCIssuer/.well-known/openid-configuration.
	OIDCJWKSURL string
	// OIDCRoleClaim is the token claim holding role values. It defaults to
	// "roles" when empty.
	OIDCRoleClaim string
	// OIDCRoleMap maps raw role claim values to one or more role names.
	// Unmapped values pass through as role names.
	OIDCRoleMap map[string][]string
	// OIDCDefaultRoles are granted to every valid OIDC token.
	OIDCDefaultRoles []string
}

// OIDCEnabled reports whether OIDC bearer-token authentication is configured.
func (c Config) OIDCEnabled() bool {
	return c.OIDCIssuer != "" ||
		c.OIDCAudience != "" ||
		c.OIDCJWKSURL != "" ||
		len(c.OIDCRoleMap) > 0 ||
		len(c.OIDCDefaultRoles) > 0 ||
		(c.OIDCRoleClaim != "" && c.OIDCRoleClaim != DefaultOIDCRoleClaim)
}

// effectiveOIDCRoleClaim returns the configured role claim or the default.
func (c Config) effectiveOIDCRoleClaim() string {
	if strings.TrimSpace(c.OIDCRoleClaim) == "" {
		return DefaultOIDCRoleClaim
	}
	return strings.TrimSpace(c.OIDCRoleClaim)
}

// DefaultConfig returns a Config populated with defaults for every field
// except the service name. Pass the service name, then adjust fields as
// needed.
func DefaultConfig(serviceName string) Config {
	return Config{
		ServiceName:       serviceName,
		HTTPAddr:          DefaultHTTPAddr,
		InternalAddr:      DefaultInternalAddr,
		LogLevel:          DefaultLogLevel,
		TrustedProxyCIDRs: DefaultTrustedProxyCIDRs,
		RequestTimeout:    DefaultRequestTimeout,
		MaxBodyBytes:      DefaultMaxBodyBytes,
		OIDCRoleClaim:     DefaultOIDCRoleClaim,
	}
}

// Validate reports whether the configuration is usable. Error messages are
// safe to log: they never contain secret values.
func (c Config) Validate() error {
	if c.ServiceName == "" {
		return fmt.Errorf("%s is required", EnvServiceName)
	}
	if !validServiceName(c.ServiceName) {
		return fmt.Errorf("ServiceName %q may only contain ASCII letters, digits, '.', '_' and '-'", c.ServiceName)
	}
	if err := validateListenAddr("HTTPAddr", c.HTTPAddr); err != nil {
		return err
	}
	if c.InternalAddr != "" {
		if err := validateListenAddr("InternalAddr", c.InternalAddr); err != nil {
			return err
		}
		if c.InternalAddr == c.HTTPAddr {
			// Two ephemeral (:0) listeners never collide, so only reject
			// identical fixed addresses.
			if _, port, _ := net.SplitHostPort(c.HTTPAddr); port != "0" {
				return fmt.Errorf("InternalAddr %q must differ from HTTPAddr", c.InternalAddr)
			}
		}
	}
	switch strings.ToLower(c.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("LogLevel %q is invalid: must be one of debug, info, warn, error", c.LogLevel)
	}
	if _, err := ParseCIDRs(c.TrustedProxyCIDRs); err != nil {
		return fmt.Errorf("TrustedProxyCIDRs: %w", err)
	}
	if c.RequestTimeout <= 0 {
		return fmt.Errorf("RequestTimeout must be positive, got %s", c.RequestTimeout)
	}
	if c.MaxBodyBytes <= 0 {
		return fmt.Errorf("MaxBodyBytes must be positive, got %d", c.MaxBodyBytes)
	}
	if err := c.validateOIDC(); err != nil {
		return err
	}
	return nil
}

func (c Config) validateOIDC() error {
	if !c.OIDCEnabled() {
		return nil
	}
	if strings.TrimSpace(c.OIDCIssuer) == "" {
		return fmt.Errorf("%s is required when OIDC is enabled", EnvOIDCIssuer)
	}
	if strings.TrimSpace(c.OIDCAudience) == "" {
		return fmt.Errorf("%s is required when OIDC is enabled", EnvOIDCAudience)
	}
	if err := validateAbsoluteHTTPURL(EnvOIDCIssuer, c.OIDCIssuer); err != nil {
		return err
	}
	if c.OIDCJWKSURL != "" {
		if err := validateAbsoluteHTTPURL(EnvOIDCJWKSURL, c.OIDCJWKSURL); err != nil {
			return err
		}
	}
	if claim := c.OIDCRoleClaim; claim != "" && strings.TrimSpace(claim) == "" {
		return fmt.Errorf("%s must not be blank", EnvOIDCRoleClaim)
	}
	for key, roles := range c.OIDCRoleMap {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("%s contains an empty claim value", EnvOIDCRoleMap)
		}
		for _, role := range roles {
			if strings.TrimSpace(role) == "" {
				return fmt.Errorf("%s maps %q to an empty role name", EnvOIDCRoleMap, key)
			}
		}
	}
	for _, role := range c.OIDCDefaultRoles {
		if strings.TrimSpace(role) == "" {
			return fmt.Errorf("%s contains an empty role name", EnvOIDCDefaultRoles)
		}
	}
	return nil
}

func validateAbsoluteHTTPURL(field, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an absolute http(s) URL", field)
	}
	return nil
}

func parseOIDCRoleMap(raw string) (map[string][]string, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, fmt.Errorf("must be a JSON object mapping claim values to role names")
	}
	if obj == nil {
		return nil, fmt.Errorf("must be a JSON object mapping claim values to role names")
	}
	result := make(map[string][]string, len(obj))
	for key, value := range obj {
		claimValue := strings.TrimSpace(key)
		if claimValue == "" {
			return nil, fmt.Errorf("contains an empty claim value")
		}
		var single string
		if err := json.Unmarshal(value, &single); err == nil {
			single = strings.TrimSpace(single)
			if single == "" {
				return nil, fmt.Errorf("claim value %q must map to a non-empty string or array of strings", key)
			}
			result[claimValue] = []string{single}
			continue
		}
		var many []string
		if err := json.Unmarshal(value, &many); err != nil {
			return nil, fmt.Errorf("claim value %q must map to a string or array of strings", key)
		}
		roles := make([]string, 0, len(many))
		for _, role := range many {
			role = strings.TrimSpace(role)
			if role == "" {
				return nil, fmt.Errorf("claim value %q maps to an empty role name", key)
			}
			roles = append(roles, role)
		}
		result[claimValue] = roles
	}
	return result, nil
}

func parseCommaSeparatedRoles(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var roles []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		role := strings.TrimSpace(part)
		if role == "" || seen[role] {
			continue
		}
		seen[role] = true
		roles = append(roles, role)
	}
	return roles
}

// String returns a redacted summary of the configuration. It is safe to log.
func (c Config) String() string {
	return fmt.Sprintf(
		"service=%s version=%s http=%s internal=%s log_level=%s trusted_proxies=%q request_timeout=%s max_body_bytes=%d admin_token_set=%t service_token_set=%t webhook_secret_set=%t oidc_enabled=%t oidc_issuer=%q oidc_audience=%q oidc_jwks_url_set=%t oidc_role_claim=%q",
		c.ServiceName, c.Version, c.HTTPAddr, c.InternalAddr, c.LogLevel, c.TrustedProxyCIDRs,
		c.RequestTimeout, c.MaxBodyBytes,
		c.AdminToken != "", c.ServiceToken != "", c.WebhookSecret != "",
		c.OIDCEnabled(), c.OIDCIssuer, c.OIDCAudience, c.OIDCJWKSURL != "", c.effectiveOIDCRoleClaim(),
	)
}

// LogValue implements slog.LogValuer and never includes secret values.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("service_name", c.ServiceName),
		slog.String("version", c.Version),
		slog.String("http_addr", c.HTTPAddr),
		slog.String("internal_addr", c.InternalAddr),
		slog.String("log_level", c.LogLevel),
		slog.String("trusted_proxy_cidrs", c.TrustedProxyCIDRs),
		slog.Duration("request_timeout", c.RequestTimeout),
		slog.Int64("max_body_bytes", c.MaxBodyBytes),
		slog.Bool("admin_token_set", c.AdminToken != ""),
		slog.Bool("service_token_set", c.ServiceToken != ""),
		slog.Bool("webhook_secret_set", c.WebhookSecret != ""),
		slog.Bool("oidc_enabled", c.OIDCEnabled()),
		slog.String("oidc_issuer", c.OIDCIssuer),
		slog.String("oidc_audience", c.OIDCAudience),
		slog.Bool("oidc_jwks_url_set", c.OIDCJWKSURL != ""),
		slog.String("oidc_role_claim", c.effectiveOIDCRoleClaim()),
	)
}

func validServiceName(name string) bool {
	for i := 0; i < len(name); i++ {
		b := name[i]
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', b == '.', b == '_', b == '-':
		default:
			return false
		}
	}
	return true
}

func validateListenAddr(field, addr string) error {
	if strings.TrimSpace(addr) == "" {
		return fmt.Errorf("%s is required", field)
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%s %q must be a host:port address: %w", field, addr, err)
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 0 || p > 65535 {
		return fmt.Errorf("%s %q has an invalid port", field, addr)
	}
	return nil
}

// LoadConfigFromEnv loads and validates configuration from the process
// environment. It returns an error for missing required values or malformed
// numbers/durations/CIDRs. Explicitly setting INTERNAL_ADDR or
// TRUSTED_PROXY_CIDRS to an empty value disables the internal listener or
// proxy trust, respectively.
func LoadConfigFromEnv() (Config, error) {
	return ConfigFromLookupEnv(os.LookupEnv)
}

// ConfigFromLookup builds and validates a Config from a simple key lookup
// function such as os.Getenv. Empty values are treated as unset, so defaults
// apply. Use ConfigFromLookupEnv when an explicit empty value must be
// distinguishable from an unset variable.
func ConfigFromLookup(lookup func(string) string) (Config, error) {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	return ConfigFromLookupEnv(func(key string) (string, bool) {
		v := lookup(key)
		return v, v != ""
	})
}

// ConfigFromLookupEnv builds and validates a Config from a key lookup function
// that reports presence, such as os.LookupEnv. Unset variables take their
// defaults; present-but-empty values override the default (which is how
// INTERNAL_ADDR= disables the internal listener and TRUSTED_PROXY_CIDRS=
// disables proxy trust).
func ConfigFromLookupEnv(lookup func(string) (string, bool)) (Config, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	cfg := DefaultConfig("")

	// Non-secret values are trimmed; secrets are kept verbatim.
	get := func(key string) (string, bool) {
		v, ok := lookup(key)
		if !ok {
			return "", false
		}
		return strings.TrimSpace(v), true
	}
	getRaw := func(key string) (string, bool) {
		v, ok := lookup(key)
		if !ok {
			return "", false
		}
		return v, true
	}

	if v, ok := get(EnvServiceName); ok {
		cfg.ServiceName = v
	}
	if v, ok := get(EnvServiceVersion); ok {
		cfg.Version = v
	}
	if v, ok := get(EnvHTTPAddr); ok {
		cfg.HTTPAddr = v
	}
	if v, ok := get(EnvInternalAddr); ok {
		cfg.InternalAddr = v
	}
	if v, ok := get(EnvLogLevel); ok {
		cfg.LogLevel = strings.ToLower(v)
	}
	if v, ok := get(EnvTrustedProxyCIDRs); ok {
		cfg.TrustedProxyCIDRs = v
	}
	if v, ok := getRaw(EnvAdminToken); ok {
		cfg.AdminToken = v
	}
	if v, ok := getRaw(EnvServiceToken); ok {
		cfg.ServiceToken = v
	}
	if v, ok := getRaw(EnvWebhookSecret); ok {
		cfg.WebhookSecret = v
	}
	if v, ok := get(EnvRequestTimeout); ok && v != "" {
		d, err := parseDurationValue(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvRequestTimeout, err)
		}
		cfg.RequestTimeout = d
	}
	if v, ok := get(EnvMaxBodyBytes); ok && v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvMaxBodyBytes, err)
		}
		cfg.MaxBodyBytes = n
	}

	oidcSet := false
	if v, ok := get(EnvOIDCIssuer); ok && v != "" {
		cfg.OIDCIssuer = v
		oidcSet = true
	}
	if v, ok := get(EnvOIDCAudience); ok && v != "" {
		cfg.OIDCAudience = v
		oidcSet = true
	}
	if v, ok := get(EnvOIDCJWKSURL); ok && v != "" {
		cfg.OIDCJWKSURL = v
		oidcSet = true
	}
	if v, ok := get(EnvOIDCRoleClaim); ok && v != "" {
		cfg.OIDCRoleClaim = v
		oidcSet = true
	}
	if v, ok := get(EnvOIDCRoleMap); ok && v != "" {
		roleMap, err := parseOIDCRoleMap(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvOIDCRoleMap, err)
		}
		cfg.OIDCRoleMap = roleMap
		oidcSet = true
	}
	if v, ok := get(EnvOIDCDefaultRoles); ok && v != "" {
		cfg.OIDCDefaultRoles = parseCommaSeparatedRoles(v)
		oidcSet = true
	}
	if oidcSet {
		if cfg.OIDCIssuer == "" {
			return Config{}, fmt.Errorf("invalid configuration: %s is required when OIDC is enabled", EnvOIDCIssuer)
		}
		if cfg.OIDCAudience == "" {
			return Config{}, fmt.Errorf("invalid configuration: %s is required when OIDC is enabled", EnvOIDCAudience)
		}
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// parseDurationValue accepts Go duration strings ("15s", "2m") as well as
// plain integer seconds ("15").
func parseDurationValue(s string) (time.Duration, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	secs, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("must be a duration (for example 15s) or integer seconds, got %q", s)
	}
	const maxSeconds = int64(^uint64(0)>>1) / int64(time.Second)
	if secs > maxSeconds || secs < -maxSeconds {
		return 0, fmt.Errorf("duration %q is out of range", s)
	}
	return time.Duration(secs) * time.Second, nil
}
