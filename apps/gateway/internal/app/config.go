// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/gateway/internal/routes"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const (
	envHTTPAddr          = "GATEWAY_HTTP_ADDR"
	envRequestTimeout    = "GATEWAY_REQUEST_TIMEOUT"
	envCloudflareOnly    = "GATEWAY_CLOUDFLARE_ONLY"
	envRateLimitDisabled = "GATEWAY_RATE_LIMIT_DISABLED"
	envMaxBodyBytes      = "GATEWAY_MAX_BODY_BYTES"

	envUpstreamAnnouncements = "GATEWAY_UPSTREAM_ANNOUNCEMENTS"
	envUpstreamUpdates       = "GATEWAY_UPSTREAM_UPDATES"
	envUpstreamAssets        = "GATEWAY_UPSTREAM_ASSETS"
	envUpstreamMirrors       = "GATEWAY_UPSTREAM_MIRRORS"
	envUpstreamSecurity      = "GATEWAY_UPSTREAM_SECURITY"
	envUpstreamNews          = "GATEWAY_UPSTREAM_NEWS"
	envUpstreamAnalytics     = "GATEWAY_UPSTREAM_ANALYTICS"
	envUpstreamAxoadmin      = "GATEWAY_UPSTREAM_AXOADMIN"

	envAdminHosts          = "GATEWAY_ADMIN_HOSTS"
	envRoutingFile         = "GATEWAY_ROUTING_FILE"
	envRoutingPollInterval = "GATEWAY_ROUTING_POLL_INTERVAL"

	envAnalyticsInternalURL   = "ANALYTICS_INTERNAL_URL"
	envAnalyticsQueueSize     = "GATEWAY_ANALYTICS_QUEUE_SIZE"
	envAnalyticsBatchSize     = "GATEWAY_ANALYTICS_BATCH_SIZE"
	envAnalyticsFlushInterval = "GATEWAY_ANALYTICS_FLUSH_INTERVAL"
	envAnalyticsTimeout       = "GATEWAY_ANALYTICS_TIMEOUT"
)

// Default service configuration values.
const (
	DefaultServiceName = "axl-gateway"
	// DefaultRequestTimeout is the general per-class request-context timeout
	// for non-streaming route classes.
	DefaultRequestTimeout = servicekit.DefaultRequestTimeout

	defaultAnnouncementsUpstream = "http://127.0.0.1:8081"
	defaultUpdatesUpstream       = "http://127.0.0.1:8082"
	defaultAssetsUpstream        = "http://127.0.0.1:8083"
	defaultMirrorsUpstream       = "http://127.0.0.1:8084"
	defaultSecurityUpstream      = "http://127.0.0.1:8085"
	defaultNewsUpstream          = "http://127.0.0.1:8086"
	defaultAnalyticsUpstream     = "http://127.0.0.1:8087"
	defaultAxoadminUpstream      = "http://127.0.0.1:3000"

	// DefaultRoutingPollInterval is how often the gateway checks the routing
	// file for changes when GATEWAY_ROUTING_FILE is set.
	DefaultRoutingPollInterval = time.Second

	// Defaults for gateway analytics event emission.
	DefaultAnalyticsQueueSize     = 1024
	DefaultAnalyticsBatchSize     = 100
	DefaultAnalyticsFlushInterval = time.Second
	DefaultAnalyticsTimeout       = 3 * time.Second
	MaxAnalyticsBatchSize         = 500
)

// AnalyticsConfig configures non-blocking event emission to the analytics
// service. An empty InternalURL, or an empty ServiceToken while InternalURL is
// set, disables the emitter.
type AnalyticsConfig struct {
	InternalURL   string
	ServiceToken  string
	QueueSize     int
	BatchSize     int
	FlushInterval time.Duration
	Timeout       time.Duration
}

// DefaultAnalyticsConfig returns the built-in analytics emitter defaults.
func DefaultAnalyticsConfig() AnalyticsConfig {
	return AnalyticsConfig{
		QueueSize:     DefaultAnalyticsQueueSize,
		BatchSize:     DefaultAnalyticsBatchSize,
		FlushInterval: DefaultAnalyticsFlushInterval,
		Timeout:       DefaultAnalyticsTimeout,
	}
}

// Validate checks the analytics emitter configuration.
func (c AnalyticsConfig) Validate() error {
	if strings.TrimSpace(c.InternalURL) != "" {
		if _, err := parseAnalyticsBaseURL(c.InternalURL); err != nil {
			return err
		}
	}
	if c.QueueSize < 1 {
		return fmt.Errorf("analytics queue size must be at least 1")
	}
	if c.BatchSize < 1 || c.BatchSize > MaxAnalyticsBatchSize {
		return fmt.Errorf("analytics batch size must be between 1 and %d", MaxAnalyticsBatchSize)
	}
	if c.FlushInterval <= 0 {
		return fmt.Errorf("analytics flush interval must be positive")
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("analytics timeout must be positive")
	}
	return nil
}

func parseAnalyticsBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("analytics internal URL is invalid")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("analytics internal URL must use http or https")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("analytics internal URL must include a host")
	}
	if u.User != nil {
		return nil, fmt.Errorf("analytics internal URL must not include credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("analytics internal URL must not include a query or fragment")
	}
	return u, nil
}

// Config is the gateway configuration. ServiceKit holds the shared runtime
// settings (listener addresses, log level, trusted proxies, request limits).
type Config struct {
	ServiceKit servicekit.Config
	Upstreams  Upstreams
	// RequestTimeout bounds the request context for non-streaming route
	// classes. Streaming classes (assets.download and downloads.public) do
	// not receive a request-context deadline. Overridden by
	// GATEWAY_REQUEST_TIMEOUT.
	RequestTimeout    time.Duration
	CloudflareOnly    bool
	RateLimitDisabled bool
	RateLimits        RateLimits
	Proxy             ProxyConfig
	Analytics         AnalyticsConfig
	// AdminHosts are the request hosts routed to the admin.ui class
	// (axoadmin upstream). Empty means routes.DefaultAdminHosts.
	AdminHosts []string
	// RoutingFile enables the hot-reloaded blue-green routing snapshot when
	// non-empty. Empty uses the environment GATEWAY_UPSTREAM_* upstreams.
	RoutingFile string
	// ReadSlot optionally resolves canonical read routes to this deployment slot.
	ReadSlot string
	// RoutingPollInterval is the routing file poll period.
	RoutingPollInterval time.Duration
}

// Upstreams holds the base URL of each owning service. An empty value
// disables that upstream; route classes targeting it then fail with the
// upstream_unconfigured error envelope instead of dialing an empty URL.
type Upstreams struct {
	Announcements string
	Updates       string
	Assets        string
	Mirrors       string
	Security      string
	News          string
	Analytics     string
	Axoadmin      string
}

type upstreamEntry struct {
	name routes.Upstream
	url  string
}

// DefaultUpstreams returns the local development upstream defaults.
func DefaultUpstreams() Upstreams {
	return Upstreams{
		Announcements: defaultAnnouncementsUpstream,
		Updates:       defaultUpdatesUpstream,
		Assets:        defaultAssetsUpstream,
		Mirrors:       defaultMirrorsUpstream,
		Security:      defaultSecurityUpstream,
		News:          defaultNewsUpstream,
		Analytics:     defaultAnalyticsUpstream,
		Axoadmin:      defaultAxoadminUpstream,
	}
}

func (u Upstreams) entries() []upstreamEntry {
	return []upstreamEntry{
		{name: routes.UpstreamAnnouncements, url: u.Announcements},
		{name: routes.UpstreamUpdates, url: u.Updates},
		{name: routes.UpstreamAssets, url: u.Assets},
		{name: routes.UpstreamMirrors, url: u.Mirrors},
		{name: routes.UpstreamSecurity, url: u.Security},
		{name: routes.UpstreamNews, url: u.News},
		{name: routes.UpstreamAnalytics, url: u.Analytics},
		{name: routes.UpstreamAxoadmin, url: u.Axoadmin},
	}
}

// URL returns the configured base URL for an upstream, or "" when the
// upstream is unknown or disabled.
func (u Upstreams) URL(upstream routes.Upstream) string {
	for _, entry := range u.entries() {
		if entry.name == upstream {
			return strings.TrimSpace(entry.url)
		}
	}
	return ""
}

// RateLimit is a token-bucket limit: a sustained rate in requests per second
// and a maximum burst.
type RateLimit struct {
	RPS   float64
	Burst int
}

// RateLimits holds one independent limiter configuration per route class plus
// the dedicated update-check quota.
type RateLimits struct {
	AnnouncementsPublic RateLimit
	AnnouncementsAdmin  RateLimit
	UpdatesPublic       RateLimit
	UpdatesCheck        RateLimit
	UpdatesAdmin        RateLimit
	UpdatesWebhook      RateLimit
	AssetsDownload      RateLimit
	DownloadsPublic     RateLimit
	MirrorsAgent        RateLimit
	MirrorsAdmin        RateLimit
	SecurityPublic      RateLimit
	SecurityAdmin       RateLimit
	NewsPublic          RateLimit
	AnalyticsAdmin      RateLimit
	AdminUI             RateLimit
}

type rateLimitEntry struct {
	prefix string
	get    func(*RateLimits) *RateLimit
}

func rateLimitEntries() []rateLimitEntry {
	return []rateLimitEntry{
		{prefix: "GATEWAY_RATE_ANNOUNCEMENTS_PUBLIC", get: func(r *RateLimits) *RateLimit { return &r.AnnouncementsPublic }},
		{prefix: "GATEWAY_RATE_ANNOUNCEMENTS_ADMIN", get: func(r *RateLimits) *RateLimit { return &r.AnnouncementsAdmin }},
		{prefix: "GATEWAY_RATE_UPDATES_PUBLIC", get: func(r *RateLimits) *RateLimit { return &r.UpdatesPublic }},
		{prefix: "GATEWAY_RATE_CHECK", get: func(r *RateLimits) *RateLimit { return &r.UpdatesCheck }},
		{prefix: "GATEWAY_RATE_UPDATES_ADMIN", get: func(r *RateLimits) *RateLimit { return &r.UpdatesAdmin }},
		{prefix: "GATEWAY_RATE_UPDATES_WEBHOOK", get: func(r *RateLimits) *RateLimit { return &r.UpdatesWebhook }},
		{prefix: "GATEWAY_RATE_ASSETS_DOWNLOAD", get: func(r *RateLimits) *RateLimit { return &r.AssetsDownload }},
		{prefix: "GATEWAY_RATE_DOWNLOADS_PUBLIC", get: func(r *RateLimits) *RateLimit { return &r.DownloadsPublic }},
		{prefix: "GATEWAY_RATE_MIRRORS_AGENT", get: func(r *RateLimits) *RateLimit { return &r.MirrorsAgent }},
		{prefix: "GATEWAY_RATE_MIRRORS_ADMIN", get: func(r *RateLimits) *RateLimit { return &r.MirrorsAdmin }},
		{prefix: "GATEWAY_RATE_SECURITY_PUBLIC", get: func(r *RateLimits) *RateLimit { return &r.SecurityPublic }},
		{prefix: "GATEWAY_RATE_SECURITY_ADMIN", get: func(r *RateLimits) *RateLimit { return &r.SecurityAdmin }},
		{prefix: "GATEWAY_RATE_NEWS_PUBLIC", get: func(r *RateLimits) *RateLimit { return &r.NewsPublic }},
		{prefix: "GATEWAY_RATE_ANALYTICS_ADMIN", get: func(r *RateLimits) *RateLimit { return &r.AnalyticsAdmin }},
		{prefix: "GATEWAY_RATE_ADMIN_UI", get: func(r *RateLimits) *RateLimit { return &r.AdminUI }},
	}
}

// DefaultRateLimits returns the built-in per-class rate limits.
func DefaultRateLimits() RateLimits {
	return RateLimits{
		AnnouncementsPublic: RateLimit{RPS: 20, Burst: 60},
		AnnouncementsAdmin:  RateLimit{RPS: 2, Burst: 20},
		UpdatesPublic:       RateLimit{RPS: 10, Burst: 60},
		UpdatesCheck:        RateLimit{RPS: 2, Burst: 20},
		UpdatesAdmin:        RateLimit{RPS: 2, Burst: 20},
		UpdatesWebhook:      RateLimit{RPS: 1, Burst: 10},
		AssetsDownload:      RateLimit{RPS: 20, Burst: 80},
		DownloadsPublic:     RateLimit{RPS: 10, Burst: 60},
		MirrorsAgent:        RateLimit{RPS: 10, Burst: 40},
		MirrorsAdmin:        RateLimit{RPS: 2, Burst: 20},
		SecurityPublic:      RateLimit{RPS: 10, Burst: 60},
		SecurityAdmin:       RateLimit{RPS: 2, Burst: 20},
		NewsPublic:          RateLimit{RPS: 10, Burst: 60},
		AnalyticsAdmin:      RateLimit{RPS: 2, Burst: 20},
		AdminUI:             RateLimit{RPS: 20, Burst: 200},
	}
}

// ForQuota returns the configured rate limit for a quota name.
func (r RateLimits) ForQuota(quota string) (RateLimit, bool) {
	switch quota {
	case string(routes.ClassAnnouncementsPublic):
		return r.AnnouncementsPublic, true
	case string(routes.ClassAnnouncementsAdmin):
		return r.AnnouncementsAdmin, true
	case string(routes.ClassUpdatesPublic):
		return r.UpdatesPublic, true
	case routes.QuotaUpdatesCheck:
		return r.UpdatesCheck, true
	case string(routes.ClassUpdatesAdmin):
		return r.UpdatesAdmin, true
	case string(routes.ClassUpdatesWebhook):
		return r.UpdatesWebhook, true
	case string(routes.ClassAssetsDownload):
		return r.AssetsDownload, true
	case string(routes.ClassDownloadsPublic):
		return r.DownloadsPublic, true
	case string(routes.ClassMirrorsAgent):
		return r.MirrorsAgent, true
	case string(routes.ClassMirrorsAdmin):
		return r.MirrorsAdmin, true
	case string(routes.ClassSecurityPublic):
		return r.SecurityPublic, true
	case string(routes.ClassSecurityAdmin):
		return r.SecurityAdmin, true
	case string(routes.ClassNewsPublic):
		return r.NewsPublic, true
	case string(routes.ClassAnalyticsAdmin):
		return r.AnalyticsAdmin, true
	case string(routes.ClassAdminUI):
		return r.AdminUI, true
	default:
		return RateLimit{}, false
	}
}

func rateLimitQuotas() []string {
	return []string{
		string(routes.ClassAnnouncementsPublic),
		string(routes.ClassAnnouncementsAdmin),
		string(routes.ClassUpdatesPublic),
		routes.QuotaUpdatesCheck,
		string(routes.ClassUpdatesAdmin),
		string(routes.ClassUpdatesWebhook),
		string(routes.ClassAssetsDownload),
		string(routes.ClassDownloadsPublic),
		string(routes.ClassMirrorsAgent),
		string(routes.ClassMirrorsAdmin),
		string(routes.ClassSecurityPublic),
		string(routes.ClassSecurityAdmin),
		string(routes.ClassNewsPublic),
		string(routes.ClassAnalyticsAdmin),
		string(routes.ClassAdminUI),
	}
}

// Validate checks every rate limit.
func (r RateLimits) Validate() error {
	for _, quota := range rateLimitQuotas() {
		limit, ok := r.ForQuota(quota)
		if !ok {
			return fmt.Errorf("rate limit for quota %s is missing", quota)
		}
		if math.IsNaN(limit.RPS) || math.IsInf(limit.RPS, 0) || limit.RPS <= 0 {
			return fmt.Errorf("rate limit %s: RPS must be positive and finite", quota)
		}
		if limit.Burst < 1 {
			return fmt.Errorf("rate limit %s: burst must be at least 1", quota)
		}
	}
	return nil
}

// ProxyConfig configures the upstream reverse-proxy transports.
type ProxyConfig struct {
	DialTimeout                 time.Duration
	TLSHandshakeTimeout         time.Duration
	ResponseHeaderTimeout       time.Duration
	AssetsResponseHeaderTimeout time.Duration
	IdleConnTimeout             time.Duration
	MaxIdleConns                int
	MaxIdleConnsPerHost         int
}

// DefaultProxyConfig returns the built-in upstream transport timeouts.
func DefaultProxyConfig() ProxyConfig {
	return ProxyConfig{
		DialTimeout:                 5 * time.Second,
		TLSHandshakeTimeout:         10 * time.Second,
		ResponseHeaderTimeout:       10 * time.Second,
		AssetsResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:             90 * time.Second,
		MaxIdleConns:                100,
		MaxIdleConnsPerHost:         32,
	}
}

// Validate checks the proxy transport configuration.
func (c ProxyConfig) Validate() error {
	if c.DialTimeout <= 0 {
		return fmt.Errorf("proxy dial timeout must be positive")
	}
	if c.TLSHandshakeTimeout <= 0 {
		return fmt.Errorf("proxy TLS handshake timeout must be positive")
	}
	if c.ResponseHeaderTimeout <= 0 {
		return fmt.Errorf("proxy response header timeout must be positive")
	}
	if c.AssetsResponseHeaderTimeout <= 0 {
		return fmt.Errorf("proxy assets response header timeout must be positive")
	}
	if c.IdleConnTimeout <= 0 {
		return fmt.Errorf("proxy idle connection timeout must be positive")
	}
	if c.MaxIdleConns < 1 {
		return fmt.Errorf("proxy max idle connections must be at least 1")
	}
	if c.MaxIdleConnsPerHost < 1 {
		return fmt.Errorf("proxy max idle connections per host must be at least 1")
	}
	return nil
}

// DefaultConfig returns a fully populated gateway configuration using the
// built-in defaults for every field.
func DefaultConfig() Config {
	return Config{
		ServiceKit:          servicekit.DefaultConfig(DefaultServiceName),
		Upstreams:           DefaultUpstreams(),
		RequestTimeout:      DefaultRequestTimeout,
		CloudflareOnly:      true,
		RateLimits:          DefaultRateLimits(),
		Proxy:               DefaultProxyConfig(),
		Analytics:           DefaultAnalyticsConfig(),
		AdminHosts:          append([]string(nil), routes.DefaultAdminHosts...),
		RoutingPollInterval: DefaultRoutingPollInterval,
	}
}

// Validate reports whether the configuration is usable. Error messages never
// include secret values or raw upstream URLs.
func (c Config) Validate() error {
	if err := c.ServiceKit.Validate(); err != nil {
		return fmt.Errorf("servicekit: %w", err)
	}
	if c.RequestTimeout <= 0 {
		return fmt.Errorf("request timeout must be positive, got %s", c.RequestTimeout)
	}
	for _, entry := range c.Upstreams.entries() {
		if _, err := parseUpstreamURL(entry.name, entry.url); err != nil {
			return err
		}
	}
	if err := c.RateLimits.Validate(); err != nil {
		return err
	}
	if err := c.Proxy.Validate(); err != nil {
		return err
	}
	if err := c.Analytics.Validate(); err != nil {
		return err
	}
	if c.ReadSlot != "" && (c.RoutingFile == "" || (c.ReadSlot != "blue" && c.ReadSlot != "green")) {
		return fmt.Errorf("gateway read slot requires a routing file and must be blue or green")
	}
	if c.RoutingPollInterval <= 0 {
		return fmt.Errorf("routing poll interval must be positive, got %s", c.RoutingPollInterval)
	}
	for _, host := range c.AdminHosts {
		if err := validateAdminHost(host); err != nil {
			return err
		}
	}
	return nil
}

func validateAdminHost(raw string) error {
	if err := routes.ValidateHost(raw); err != nil {
		return fmt.Errorf("admin %s", err.Error())
	}
	return nil
}

func parseAdminHosts(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	hosts := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			return nil, fmt.Errorf("invalid admin hosts list: empty entry")
		}
		if err := validateAdminHost(trimmed); err != nil {
			return nil, err
		}
		host := routes.NormalizeHost(trimmed)
		if _, dup := seen[host]; dup {
			continue
		}
		seen[host] = struct{}{}
		hosts = append(hosts, host)
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("invalid admin hosts list: no hosts")
	}
	return hosts, nil
}

func parseUpstreamURL(name routes.Upstream, raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("upstream %s has an invalid URL", name)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("upstream %s URL must use http or https", name)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("upstream %s URL must include a host", name)
	}
	if u.User != nil {
		return nil, fmt.Errorf("upstream %s URL must not include credentials", name)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("upstream %s URL must not include a query or fragment", name)
	}
	return u, nil
}

// LoadConfigFromEnv loads and validates the gateway configuration from the
// process environment.
func LoadConfigFromEnv() (Config, error) {
	return ConfigFromLookupEnv(os.LookupEnv)
}

// ConfigFromLookup builds a Config from a simple lookup function where empty
// values are treated as unset, matching servicekit.ConfigFromLookup. Use
// ConfigFromLookupEnv when an explicit empty value must disable an upstream.
func ConfigFromLookup(lookup func(string) string) (Config, error) {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	return ConfigFromLookupEnv(func(key string) (string, bool) {
		v := lookup(key)
		return v, v != ""
	})
}

// ConfigFromLookupEnv builds and validates a Config from a presence-aware
// lookup function such as os.LookupEnv. Unset variables take their defaults;
// an explicitly empty GATEWAY_UPSTREAM_* disables that upstream.
func ConfigFromLookupEnv(lookup func(string) (string, bool)) (Config, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	get := func(key string) (string, bool) {
		v, ok := lookup(key)
		if !ok {
			return "", false
		}
		return strings.TrimSpace(v), true
	}

	gatewayHTTPAddr, hasGatewayHTTPAddr := get(envHTTPAddr)
	skCfg, err := servicekit.ConfigFromLookupEnv(func(key string) (string, bool) {
		switch key {
		case servicekit.EnvServiceName:
			if v, ok := get(key); ok && v != "" {
				return v, true
			}
			return DefaultServiceName, true
		case servicekit.EnvHTTPAddr:
			if hasGatewayHTTPAddr && gatewayHTTPAddr != "" {
				return gatewayHTTPAddr, true
			}
		}
		return lookup(key)
	})
	if err != nil {
		return Config{}, fmt.Errorf("gateway config: %w", err)
	}

	cfg := DefaultConfig()
	cfg.ServiceKit = skCfg
	// INTERNAL_SERVICE_TOKEN is loaded by servicekit into ServiceToken; mirror
	// it into the analytics config so the emitter can use it as a bearer token.
	cfg.Analytics.ServiceToken = skCfg.ServiceToken
	// The servicekit REQUEST_TIMEOUT value remains the fallback general
	// per-class timeout; GATEWAY_REQUEST_TIMEOUT overrides it.
	cfg.RequestTimeout = skCfg.RequestTimeout
	if v, ok := get(envRequestTimeout); ok && v != "" {
		d, parseErr := parseTimeoutValue(v)
		if parseErr != nil || d <= 0 {
			return Config{}, fmt.Errorf("gateway config: %s must be a positive duration", envRequestTimeout)
		}
		cfg.RequestTimeout = d
		cfg.ServiceKit.RequestTimeout = d
	}

	if v, ok := get(envMaxBodyBytes); ok && v != "" {
		n, parseErr := strconv.ParseInt(v, 10, 64)
		if parseErr != nil || n <= 0 {
			return Config{}, fmt.Errorf("gateway config: %s must be a positive integer", envMaxBodyBytes)
		}
		cfg.ServiceKit.MaxBodyBytes = n
	}

	if v, ok := get(envAnalyticsInternalURL); ok {
		cfg.Analytics.InternalURL = v
	}
	if v, ok := get(envAnalyticsQueueSize); ok && v != "" {
		n, parseErr := strconv.Atoi(v)
		if parseErr != nil || n < 1 {
			return Config{}, fmt.Errorf("gateway config: %s must be an integer >= 1", envAnalyticsQueueSize)
		}
		cfg.Analytics.QueueSize = n
	}
	if v, ok := get(envAnalyticsBatchSize); ok && v != "" {
		n, parseErr := strconv.Atoi(v)
		if parseErr != nil || n < 1 || n > MaxAnalyticsBatchSize {
			return Config{}, fmt.Errorf("gateway config: %s must be an integer between 1 and %d", envAnalyticsBatchSize, MaxAnalyticsBatchSize)
		}
		cfg.Analytics.BatchSize = n
	}
	if v, ok := get(envAnalyticsFlushInterval); ok && v != "" {
		d, parseErr := parseTimeoutValue(v)
		if parseErr != nil || d <= 0 {
			return Config{}, fmt.Errorf("gateway config: %s must be a positive duration", envAnalyticsFlushInterval)
		}
		cfg.Analytics.FlushInterval = d
	}
	if v, ok := get(envAnalyticsTimeout); ok && v != "" {
		d, parseErr := parseTimeoutValue(v)
		if parseErr != nil || d <= 0 {
			return Config{}, fmt.Errorf("gateway config: %s must be a positive duration", envAnalyticsTimeout)
		}
		cfg.Analytics.Timeout = d
	}

	upstreams := []struct {
		key     string
		setting *string
	}{
		{envUpstreamAnnouncements, &cfg.Upstreams.Announcements},
		{envUpstreamUpdates, &cfg.Upstreams.Updates},
		{envUpstreamAssets, &cfg.Upstreams.Assets},
		{envUpstreamMirrors, &cfg.Upstreams.Mirrors},
		{envUpstreamSecurity, &cfg.Upstreams.Security},
		{envUpstreamNews, &cfg.Upstreams.News},
		{envUpstreamAnalytics, &cfg.Upstreams.Analytics},
		{envUpstreamAxoadmin, &cfg.Upstreams.Axoadmin},
	}
	for _, upstream := range upstreams {
		if v, ok := get(upstream.key); ok {
			// An explicitly empty value disables the upstream.
			*upstream.setting = v
		}
	}

	if v, ok := get(envAdminHosts); ok && v != "" {
		hosts, hostsErr := parseAdminHosts(v)
		if hostsErr != nil {
			return Config{}, fmt.Errorf("gateway config: %s: %w", envAdminHosts, hostsErr)
		}
		cfg.AdminHosts = hosts
	}
	if v, ok := get(envRoutingFile); ok {
		// An explicitly empty value disables the routing file.
		cfg.RoutingFile = v
	}
	if v, ok := get("GATEWAY_READ_SLOT"); ok {
		cfg.ReadSlot = v
	}
	if v, ok := get(envRoutingPollInterval); ok && v != "" {
		d, parseErr := parseTimeoutValue(v)
		if parseErr != nil || d <= 0 {
			return Config{}, fmt.Errorf("gateway config: %s must be a positive duration", envRoutingPollInterval)
		}
		cfg.RoutingPollInterval = d
	}

	if v, ok := get(envCloudflareOnly); ok && v != "" {
		b, parseErr := parseBoolValue(v)
		if parseErr != nil {
			return Config{}, fmt.Errorf("gateway config: %s must be a boolean", envCloudflareOnly)
		}
		cfg.CloudflareOnly = b
	}
	if v, ok := get(envRateLimitDisabled); ok && v != "" {
		b, parseErr := parseBoolValue(v)
		if parseErr != nil {
			return Config{}, fmt.Errorf("gateway config: %s must be a boolean", envRateLimitDisabled)
		}
		cfg.RateLimitDisabled = b
	}

	for _, entry := range rateLimitEntries() {
		limit := entry.get(&cfg.RateLimits)
		if v, ok := get(entry.prefix + "_RPS"); ok && v != "" {
			rps, parseErr := strconv.ParseFloat(v, 64)
			if parseErr != nil || math.IsNaN(rps) || math.IsInf(rps, 0) || rps <= 0 {
				return Config{}, fmt.Errorf("gateway config: %s_RPS must be a positive finite number", entry.prefix)
			}
			limit.RPS = rps
		}
		if v, ok := get(entry.prefix + "_BURST"); ok && v != "" {
			burst, parseErr := strconv.Atoi(v)
			if parseErr != nil || burst < 1 {
				return Config{}, fmt.Errorf("gateway config: %s_BURST must be an integer >= 1", entry.prefix)
			}
			limit.Burst = burst
		}
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("gateway config: %w", err)
	}
	return cfg, nil
}

func parseTimeoutValue(s string) (time.Duration, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	seconds, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	return time.Duration(seconds) * time.Second, nil
}

func parseBoolValue(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", s)
	}
}
