// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"math"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func mapLookup(m map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := m[key]
		return v, ok
	}
}

func TestDefaultConfig(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() = %v", err)
	}
	if cfg.ServiceKit.ServiceName != "axl-gateway" {
		t.Errorf("ServiceName = %q, want axl-gateway", cfg.ServiceKit.ServiceName)
	}
	if cfg.ServiceKit.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.ServiceKit.HTTPAddr)
	}
	if cfg.ServiceKit.InternalAddr != ":9090" {
		t.Errorf("InternalAddr = %q, want :9090", cfg.ServiceKit.InternalAddr)
	}
	if cfg.ServiceKit.TrustedProxyCIDRs != servicekit.DefaultTrustedProxyCIDRs {
		t.Errorf("TrustedProxyCIDRs = %q", cfg.ServiceKit.TrustedProxyCIDRs)
	}
	if cfg.RequestTimeout != 15*time.Second {
		t.Errorf("RequestTimeout = %s, want 15s", cfg.RequestTimeout)
	}
	wantUpstreams := map[string]string{
		"announcements": cfg.Upstreams.Announcements,
		"updates":       cfg.Upstreams.Updates,
		"assets":        cfg.Upstreams.Assets,
		"mirrors":       cfg.Upstreams.Mirrors,
		"security":      cfg.Upstreams.Security,
		"news":          cfg.Upstreams.News,
		"analytics":     cfg.Upstreams.Analytics,
	}
	wantValues := map[string]string{
		"announcements": "http://127.0.0.1:8081",
		"updates":       "http://127.0.0.1:8082",
		"assets":        "http://127.0.0.1:8083",
		"mirrors":       "http://127.0.0.1:8084",
		"security":      "http://127.0.0.1:8085",
		"news":          "http://127.0.0.1:8086",
		"analytics":     "http://127.0.0.1:8087",
	}
	for name, got := range wantUpstreams {
		if got != wantValues[name] {
			t.Errorf("upstream %s = %q, want %q", name, got, wantValues[name])
		}
	}
	if !cfg.CloudflareOnly {
		t.Error("CloudflareOnly = false, want true default")
	}
	if cfg.RateLimitDisabled {
		t.Error("RateLimitDisabled = true, want false default")
	}
	if cfg.RateLimits.UpdatesCheck.Burst != 20 {
		t.Errorf("UpdatesCheck default = %+v", cfg.RateLimits.UpdatesCheck)
	}
	if cfg.RateLimits.SecurityAdmin != (RateLimit{RPS: 2, Burst: 20}) {
		t.Errorf("SecurityAdmin default = %+v", cfg.RateLimits.SecurityAdmin)
	}
	if cfg.Analytics.InternalURL != "" {
		t.Errorf("Analytics.InternalURL = %q, want empty default", cfg.Analytics.InternalURL)
	}
	if cfg.Analytics.ServiceToken != "" {
		t.Errorf("Analytics.ServiceToken = %q, want empty default", cfg.Analytics.ServiceToken)
	}
	if cfg.Analytics.QueueSize != 1024 {
		t.Errorf("Analytics.QueueSize = %d, want 1024", cfg.Analytics.QueueSize)
	}
	if cfg.Analytics.BatchSize != 100 {
		t.Errorf("Analytics.BatchSize = %d, want 100", cfg.Analytics.BatchSize)
	}
	if cfg.Analytics.FlushInterval != time.Second {
		t.Errorf("Analytics.FlushInterval = %s, want 1s", cfg.Analytics.FlushInterval)
	}
	if cfg.Analytics.Timeout != 3*time.Second {
		t.Errorf("Analytics.Timeout = %s, want 3s", cfg.Analytics.Timeout)
	}
	if cfg.Proxy.ResponseHeaderTimeout != 10*time.Second {
		t.Errorf("ResponseHeaderTimeout = %s", cfg.Proxy.ResponseHeaderTimeout)
	}
	if cfg.Proxy.AssetsResponseHeaderTimeout != 30*time.Second {
		t.Errorf("AssetsResponseHeaderTimeout = %s", cfg.Proxy.AssetsResponseHeaderTimeout)
	}
}

func TestConfigFromLookupEnvDefaultsAndOverrides(t *testing.T) {
	t.Parallel()

	t.Run("defaults", func(t *testing.T) {
		t.Parallel()
		cfg, err := ConfigFromLookupEnv(mapLookup(map[string]string{}))
		if err != nil {
			t.Fatalf("ConfigFromLookupEnv: %v", err)
		}
		cfg.ServiceKit.HTTPAddr = ":8080"
		if cfg.ServiceKit.ServiceName != DefaultServiceName {
			t.Errorf("ServiceName = %q", cfg.ServiceKit.ServiceName)
		}
		if cfg.Upstreams.Updates != defaultUpdatesUpstream {
			t.Errorf("Updates upstream = %q", cfg.Upstreams.Updates)
		}
		if !cfg.CloudflareOnly || cfg.RateLimitDisabled {
			t.Errorf("bools = cloudflare:%v rateDisabled:%v", cfg.CloudflareOnly, cfg.RateLimitDisabled)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		t.Parallel()
		env := map[string]string{
			"SERVICE_NAME":                         "custom-gateway",
			"SERVICE_VERSION":                      "1.2.3",
			"HTTP_ADDR":                            ":18080",
			"GATEWAY_HTTP_ADDR":                    ":18081",
			"INTERNAL_ADDR":                        ":19090",
			"LOG_LEVEL":                            "debug",
			"TRUSTED_PROXY_CIDRS":                  "10.0.0.0/8",
			"MAX_BODY_BYTES":                       "2048",
			"GATEWAY_MAX_BODY_BYTES":               "4096",
			"GATEWAY_UPSTREAM_UPDATES":             "http://updates.internal:9000/base",
			"GATEWAY_UPSTREAM_ANALYTICS":           "",
			"GATEWAY_CLOUDFLARE_ONLY":              "false",
			"GATEWAY_RATE_LIMIT_DISABLED":          "yes",
			"GATEWAY_RATE_CHECK_RPS":               "0.5",
			"GATEWAY_RATE_CHECK_BURST":             "7",
			"GATEWAY_RATE_SECURITY_PUBLIC_RPS":     "3.5",
			"GATEWAY_RATE_SECURITY_PUBLIC_BURST":   "42",
			"GATEWAY_RATE_SECURITY_ADMIN_RPS":      "0.75",
			"GATEWAY_RATE_ANNOUNCEMENTS_ADMIN_RPS": "0.25",
			"GATEWAY_REQUEST_TIMEOUT":              "750ms",
			"ANALYTICS_INTERNAL_URL":               "http://127.0.0.1:8099/",
			"INTERNAL_SERVICE_TOKEN":               "analytics-internal-token",
			"GATEWAY_ANALYTICS_QUEUE_SIZE":         "64",
			"GATEWAY_ANALYTICS_BATCH_SIZE":         "20",
			"GATEWAY_ANALYTICS_FLUSH_INTERVAL":     "250ms",
			"GATEWAY_ANALYTICS_TIMEOUT":            "2s",
		}
		cfg, err := ConfigFromLookupEnv(mapLookup(env))
		if err != nil {
			t.Fatalf("ConfigFromLookupEnv: %v", err)
		}
		if cfg.ServiceKit.ServiceName != "custom-gateway" {
			t.Errorf("ServiceName = %q", cfg.ServiceKit.ServiceName)
		}
		if cfg.ServiceKit.Version != "1.2.3" {
			t.Errorf("Version = %q", cfg.ServiceKit.Version)
		}
		if cfg.ServiceKit.HTTPAddr != ":18081" {
			t.Errorf("HTTPAddr = %q, want GATEWAY_HTTP_ADDR override", cfg.ServiceKit.HTTPAddr)
		}
		if cfg.ServiceKit.InternalAddr != ":19090" {
			t.Errorf("InternalAddr = %q", cfg.ServiceKit.InternalAddr)
		}
		if cfg.ServiceKit.LogLevel != "debug" {
			t.Errorf("LogLevel = %q", cfg.ServiceKit.LogLevel)
		}
		if cfg.ServiceKit.TrustedProxyCIDRs != "10.0.0.0/8" {
			t.Errorf("TrustedProxyCIDRs = %q", cfg.ServiceKit.TrustedProxyCIDRs)
		}
		if cfg.ServiceKit.MaxBodyBytes != 4096 {
			t.Errorf("MaxBodyBytes = %d, want GATEWAY_MAX_BODY_BYTES override", cfg.ServiceKit.MaxBodyBytes)
		}
		if cfg.Upstreams.Updates != "http://updates.internal:9000/base" {
			t.Errorf("Updates upstream = %q", cfg.Upstreams.Updates)
		}
		if cfg.Upstreams.Analytics != "" {
			t.Errorf("Analytics upstream = %q, want disabled", cfg.Upstreams.Analytics)
		}
		if cfg.Upstreams.Announcements != defaultAnnouncementsUpstream {
			t.Errorf("Announcements upstream = %q, want default", cfg.Upstreams.Announcements)
		}
		if cfg.CloudflareOnly {
			t.Error("CloudflareOnly = true, want false")
		}
		if !cfg.RateLimitDisabled {
			t.Error("RateLimitDisabled = false, want true")
		}
		if cfg.RateLimits.UpdatesCheck != (RateLimit{RPS: 0.5, Burst: 7}) {
			t.Errorf("UpdatesCheck = %+v", cfg.RateLimits.UpdatesCheck)
		}
		if cfg.RateLimits.SecurityPublic != (RateLimit{RPS: 3.5, Burst: 42}) {
			t.Errorf("SecurityPublic = %+v", cfg.RateLimits.SecurityPublic)
		}
		if cfg.RateLimits.SecurityAdmin.RPS != 0.75 {
			t.Errorf("SecurityAdmin RPS = %v", cfg.RateLimits.SecurityAdmin.RPS)
		}
		if cfg.RateLimits.SecurityAdmin.Burst != DefaultRateLimits().SecurityAdmin.Burst {
			t.Errorf("SecurityAdmin burst = %d, want default", cfg.RateLimits.SecurityAdmin.Burst)
		}
		if cfg.RequestTimeout != 750*time.Millisecond {
			t.Errorf("RequestTimeout = %s, want 750ms", cfg.RequestTimeout)
		}
		if cfg.ServiceKit.RequestTimeout != 750*time.Millisecond {
			t.Errorf("ServiceKit.RequestTimeout = %s, want 750ms", cfg.ServiceKit.RequestTimeout)
		}
		if cfg.RateLimits.AnnouncementsAdmin.RPS != 0.25 {
			t.Errorf("AnnouncementsAdmin RPS = %v", cfg.RateLimits.AnnouncementsAdmin.RPS)
		}
		if cfg.RateLimits.AnnouncementsAdmin.Burst != DefaultRateLimits().AnnouncementsAdmin.Burst {
			t.Errorf("AnnouncementsAdmin burst = %d, want default", cfg.RateLimits.AnnouncementsAdmin.Burst)
		}
		if cfg.Analytics.InternalURL != "http://127.0.0.1:8099/" {
			t.Errorf("Analytics.InternalURL = %q", cfg.Analytics.InternalURL)
		}
		if cfg.Analytics.ServiceToken != "analytics-internal-token" {
			t.Errorf("Analytics.ServiceToken = %q", cfg.Analytics.ServiceToken)
		}
		if cfg.ServiceKit.ServiceToken != "analytics-internal-token" {
			t.Errorf("ServiceKit.ServiceToken = %q", cfg.ServiceKit.ServiceToken)
		}
		if cfg.Analytics.QueueSize != 64 {
			t.Errorf("Analytics.QueueSize = %d", cfg.Analytics.QueueSize)
		}
		if cfg.Analytics.BatchSize != 20 {
			t.Errorf("Analytics.BatchSize = %d", cfg.Analytics.BatchSize)
		}
		if cfg.Analytics.FlushInterval != 250*time.Millisecond {
			t.Errorf("Analytics.FlushInterval = %s", cfg.Analytics.FlushInterval)
		}
		if cfg.Analytics.Timeout != 2*time.Second {
			t.Errorf("Analytics.Timeout = %s", cfg.Analytics.Timeout)
		}
	})

	t.Run("servicekit service name override kept", func(t *testing.T) {
		t.Parallel()
		cfg, err := ConfigFromLookupEnv(mapLookup(map[string]string{
			"SERVICE_NAME": "axl-edge",
		}))
		if err != nil {
			t.Fatalf("ConfigFromLookupEnv: %v", err)
		}
		if cfg.ServiceKit.ServiceName != "axl-edge" {
			t.Errorf("ServiceName = %q", cfg.ServiceKit.ServiceName)
		}
	})

	t.Run("request timeout duration env parsing", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			env  map[string]string
			want time.Duration
		}{
			{env: map[string]string{}, want: 15 * time.Second},
			{env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": "250ms"}, want: 250 * time.Millisecond},
			{env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": "2s"}, want: 2 * time.Second},
			{env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": "30"}, want: 30 * time.Second},
			{env: map[string]string{"REQUEST_TIMEOUT": "3s"}, want: 3 * time.Second},
			{env: map[string]string{"REQUEST_TIMEOUT": "4s", "GATEWAY_REQUEST_TIMEOUT": "100ms"}, want: 100 * time.Millisecond},
			{env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": ""}, want: 15 * time.Second},
		}
		for _, tc := range cases {
			cfg, err := ConfigFromLookupEnv(mapLookup(tc.env))
			if err != nil {
				t.Fatalf("ConfigFromLookupEnv(%v): %v", tc.env, err)
			}
			if cfg.RequestTimeout != tc.want {
				t.Errorf("ConfigFromLookupEnv(%v).RequestTimeout = %s, want %s", tc.env, cfg.RequestTimeout, tc.want)
			}
		}
	})

	t.Run("explicit empty service name defaults", func(t *testing.T) {
		t.Parallel()
		cfg, err := ConfigFromLookupEnv(mapLookup(map[string]string{
			"SERVICE_NAME": "",
		}))
		if err != nil {
			t.Fatalf("ConfigFromLookupEnv: %v", err)
		}
		if cfg.ServiceKit.ServiceName != DefaultServiceName {
			t.Errorf("ServiceName = %q", cfg.ServiceKit.ServiceName)
		}
	})
}

func TestConfigFromLookupTreatsEmptyAsUnset(t *testing.T) {
	t.Parallel()
	cfg, err := ConfigFromLookup(func(key string) string {
		if key == "GATEWAY_UPSTREAM_UPDATES" {
			return ""
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ConfigFromLookup: %v", err)
	}
	if cfg.Upstreams.Updates != defaultUpdatesUpstream {
		t.Errorf("Updates upstream = %q, want default", cfg.Upstreams.Updates)
	}
}

func TestConfigFromLookupEnvErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		env  map[string]string
	}{
		{name: "analytics url without scheme", env: map[string]string{"ANALYTICS_INTERNAL_URL": "127.0.0.1:8087"}},
		{name: "analytics url with ftp scheme", env: map[string]string{"ANALYTICS_INTERNAL_URL": "ftp://127.0.0.1:8087"}},
		{name: "analytics url with credentials", env: map[string]string{"ANALYTICS_INTERNAL_URL": "http://user:{{PASSWORD_yl2y87ty}}@127.0.0.1:8087"}},
		{name: "analytics url with query", env: map[string]string{"ANALYTICS_INTERNAL_URL": "http://127.0.0.1:8087/?x=1"}},
		{name: "analytics queue zero", env: map[string]string{"GATEWAY_ANALYTICS_QUEUE_SIZE": "0"}},
		{name: "analytics queue not int", env: map[string]string{"GATEWAY_ANALYTICS_QUEUE_SIZE": "big"}},
		{name: "analytics batch zero", env: map[string]string{"GATEWAY_ANALYTICS_BATCH_SIZE": "0"}},
		{name: "analytics batch too large", env: map[string]string{"GATEWAY_ANALYTICS_BATCH_SIZE": "501"}},
		{name: "analytics batch not int", env: map[string]string{"GATEWAY_ANALYTICS_BATCH_SIZE": "1.5"}},
		{name: "analytics flush zero", env: map[string]string{"GATEWAY_ANALYTICS_FLUSH_INTERVAL": "0s"}},
		{name: "analytics flush negative", env: map[string]string{"GATEWAY_ANALYTICS_FLUSH_INTERVAL": "-1s"}},
		{name: "analytics flush invalid", env: map[string]string{"GATEWAY_ANALYTICS_FLUSH_INTERVAL": "often"}},
		{name: "analytics timeout zero", env: map[string]string{"GATEWAY_ANALYTICS_TIMEOUT": "0s"}},
		{name: "analytics timeout invalid", env: map[string]string{"GATEWAY_ANALYTICS_TIMEOUT": "never"}},
		{name: "invalid request timeout unit", env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": "soon"}},
		{name: "zero request timeout", env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": "0s"}},
		{name: "negative request timeout", env: map[string]string{"GATEWAY_REQUEST_TIMEOUT": "-1s"}},
		{name: "invalid bool cloudflare", env: map[string]string{"GATEWAY_CLOUDFLARE_ONLY": "maybe"}},
		{name: "invalid bool rate disabled", env: map[string]string{"GATEWAY_RATE_LIMIT_DISABLED": "nope"}},
		{name: "invalid max body", env: map[string]string{"GATEWAY_MAX_BODY_BYTES": "0"}},
		{name: "non numeric max body", env: map[string]string{"GATEWAY_MAX_BODY_BYTES": "big"}},
		{name: "invalid gateway http addr", env: map[string]string{"GATEWAY_HTTP_ADDR": "not-an-addr"}},
		{name: "invalid servicekit http addr", env: map[string]string{"HTTP_ADDR": "not-an-addr"}},
		{name: "upstream without scheme", env: map[string]string{"GATEWAY_UPSTREAM_UPDATES": "127.0.0.1:8082"}},
		{name: "upstream with ftp scheme", env: map[string]string{"GATEWAY_UPSTREAM_UPDATES": "ftp://127.0.0.1:8082"}},
		{name: "upstream with credentials", env: map[string]string{"GATEWAY_UPSTREAM_UPDATES": "http://user:secret@127.0.0.1:8082"}},
		{name: "upstream with query", env: map[string]string{"GATEWAY_UPSTREAM_UPDATES": "http://127.0.0.1:8082/?x=1"}},
		{name: "upstream with fragment", env: map[string]string{"GATEWAY_UPSTREAM_UPDATES": "http://127.0.0.1:8082/#frag"}},
		{name: "invalid trusted proxies", env: map[string]string{"TRUSTED_PROXY_CIDRS": "bad-cidr"}},
		{name: "rate rps zero", env: map[string]string{"GATEWAY_RATE_CHECK_RPS": "0"}},
		{name: "rate rps negative", env: map[string]string{"GATEWAY_RATE_CHECK_RPS": "-1"}},
		{name: "rate rps not a number", env: map[string]string{"GATEWAY_RATE_CHECK_RPS": "abc"}},
		{name: "rate rps nan", env: map[string]string{"GATEWAY_RATE_CHECK_RPS": "NaN"}},
		{name: "rate rps inf", env: map[string]string{"GATEWAY_RATE_CHECK_RPS": "Inf"}},
		{name: "rate burst zero", env: map[string]string{"GATEWAY_RATE_CHECK_BURST": "0"}},
		{name: "rate burst not int", env: map[string]string{"GATEWAY_RATE_CHECK_BURST": "1.5"}},
		{name: "invalid internal same as http", env: map[string]string{"HTTP_ADDR": ":8080", "INTERNAL_ADDR": ":8080"}},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ConfigFromLookupEnv(mapLookup(tc.env)); err == nil {
				t.Fatalf("ConfigFromLookupEnv(%v) succeeded, want error", tc.env)
			}
		})
	}
}

func TestConfigValidateRejectsBadProxyAndLimits(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "zero dial timeout", mutate: func(c *Config) { c.Proxy.DialTimeout = 0 }},
		{name: "zero response timeout", mutate: func(c *Config) { c.Proxy.ResponseHeaderTimeout = 0 }},
		{name: "zero assets timeout", mutate: func(c *Config) { c.Proxy.AssetsResponseHeaderTimeout = 0 }},
		{name: "zero idle conns", mutate: func(c *Config) { c.Proxy.MaxIdleConns = 0 }},
		{name: "zero request timeout", mutate: func(c *Config) { c.RequestTimeout = 0 }},
		{name: "negative request timeout", mutate: func(c *Config) { c.RequestTimeout = -time.Second }},
		{name: "invalid analytics url", mutate: func(c *Config) { c.Analytics.InternalURL = "not-a-url" }},
		{name: "analytics queue zero", mutate: func(c *Config) { c.Analytics.QueueSize = 0 }},
		{name: "analytics batch zero", mutate: func(c *Config) { c.Analytics.BatchSize = 0 }},
		{name: "analytics batch too large", mutate: func(c *Config) { c.Analytics.BatchSize = 501 }},
		{name: "analytics flush zero", mutate: func(c *Config) { c.Analytics.FlushInterval = 0 }},
		{name: "analytics timeout negative", mutate: func(c *Config) { c.Analytics.Timeout = -time.Second }},
		{name: "zero burst", mutate: func(c *Config) { c.RateLimits.NewsPublic.Burst = 0 }},
		{name: "nan rps", mutate: func(c *Config) { c.RateLimits.NewsPublic.RPS = math.NaN() }},
		{name: "negative rps", mutate: func(c *Config) { c.RateLimits.NewsPublic.RPS = -1 }},
		{name: "empty service name", mutate: func(c *Config) { c.ServiceKit.ServiceName = "" }},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := DefaultConfig()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate() succeeded, want error")
			}
		})
	}
}

func TestNewRejectsInvalidConfigAndOptions(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	cfg.Proxy.ResponseHeaderTimeout = -1
	if _, err := New(cfg); err == nil {
		t.Fatal("New with invalid config succeeded")
	}
	if _, err := New(DefaultConfig(), WithLogger(nil)); err == nil {
		t.Fatal("New with nil logger option succeeded")
	}
	if _, err := New(DefaultConfig(), WithRateLimitClock(nil)); err == nil {
		t.Fatal("New with nil clock option succeeded")
	}
	limits := DefaultRateLimits()
	limits.UpdatesPublic.Burst = 0
	if _, err := New(DefaultConfig(), WithRateLimits(limits)); err == nil {
		t.Fatal("New with invalid rate limits option succeeded")
	}
	proxy := DefaultProxyConfig()
	proxy.DialTimeout = 0
	if _, err := New(DefaultConfig(), WithProxyConfig(proxy)); err == nil {
		t.Fatal("New with invalid proxy option succeeded")
	}
}
