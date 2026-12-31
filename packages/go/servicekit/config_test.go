// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func mapLookup(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestConfigFromLookupDefaults(t *testing.T) {
	cfg, err := ConfigFromLookup(mapLookup(map[string]string{
		EnvServiceName: "my-service",
	}))
	if err != nil {
		t.Fatalf("ConfigFromLookup: %v", err)
	}
	if cfg.ServiceName != "my-service" {
		t.Errorf("ServiceName = %q", cfg.ServiceName)
	}
	if cfg.HTTPAddr != DefaultHTTPAddr {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, DefaultHTTPAddr)
	}
	if cfg.InternalAddr != DefaultInternalAddr {
		t.Errorf("InternalAddr = %q, want %q", cfg.InternalAddr, DefaultInternalAddr)
	}
	if cfg.LogLevel != DefaultLogLevel {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, DefaultLogLevel)
	}
	if cfg.TrustedProxyCIDRs != DefaultTrustedProxyCIDRs {
		t.Errorf("TrustedProxyCIDRs = %q, want %q", cfg.TrustedProxyCIDRs, DefaultTrustedProxyCIDRs)
	}
	if cfg.RequestTimeout != DefaultRequestTimeout {
		t.Errorf("RequestTimeout = %s, want %s", cfg.RequestTimeout, DefaultRequestTimeout)
	}
	if cfg.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Errorf("MaxBodyBytes = %d, want %d", cfg.MaxBodyBytes, DefaultMaxBodyBytes)
	}
	if cfg.AdminToken != "" || cfg.ServiceToken != "" || cfg.WebhookSecret != "" {
		t.Errorf("secrets should default to empty")
	}
	if _, err := ParseCIDRs(cfg.TrustedProxyCIDRs); err != nil {
		t.Errorf("default trusted proxies should parse: %v", err)
	}
}

func TestConfigFromLookupOverrides(t *testing.T) {
	cfg, err := ConfigFromLookup(mapLookup(map[string]string{
		EnvServiceName:       "updates",
		EnvServiceVersion:    "0.9.0",
		EnvHTTPAddr:          "127.0.0.1:8081",
		EnvInternalAddr:      "127.0.0.1:9091",
		EnvLogLevel:          "WARN",
		EnvTrustedProxyCIDRs: "10.0.0.0/8, 192.168.0.0/16",
		EnvAdminToken:        "  admin token with spaces  ",
		EnvServiceToken:      "svc-token",
		EnvWebhookSecret:     "hook-secret",
		EnvRequestTimeout:    "30s",
		EnvMaxBodyBytes:      "2048",
	}))
	if err != nil {
		t.Fatalf("ConfigFromLookup: %v", err)
	}
	if cfg.ServiceName != "updates" || cfg.Version != "0.9.0" {
		t.Errorf("identity = %q/%q", cfg.ServiceName, cfg.Version)
	}
	if cfg.HTTPAddr != "127.0.0.1:8081" || cfg.InternalAddr != "127.0.0.1:9091" {
		t.Errorf("addrs = %q/%q", cfg.HTTPAddr, cfg.InternalAddr)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn", cfg.LogLevel)
	}
	if cfg.TrustedProxyCIDRs != "10.0.0.0/8, 192.168.0.0/16" {
		t.Errorf("TrustedProxyCIDRs = %q", cfg.TrustedProxyCIDRs)
	}
	if cfg.AdminToken != "  admin token with spaces  " {
		t.Errorf("AdminToken was modified: %q", cfg.AdminToken)
	}
	if cfg.ServiceToken != "svc-token" || cfg.WebhookSecret != "hook-secret" {
		t.Errorf("service/webhook secrets = %q/%q", cfg.ServiceToken, cfg.WebhookSecret)
	}
	if cfg.RequestTimeout != 30*time.Second {
		t.Errorf("RequestTimeout = %s", cfg.RequestTimeout)
	}
	if cfg.MaxBodyBytes != 2048 {
		t.Errorf("MaxBodyBytes = %d", cfg.MaxBodyBytes)
	}
}

func TestConfigFromLookupIntegerSeconds(t *testing.T) {
	cfg, err := ConfigFromLookup(mapLookup(map[string]string{
		EnvServiceName:    "svc",
		EnvRequestTimeout: "45",
	}))
	if err != nil {
		t.Fatalf("ConfigFromLookup: %v", err)
	}
	if cfg.RequestTimeout != 45*time.Second {
		t.Errorf("RequestTimeout = %s, want 45s", cfg.RequestTimeout)
	}
}

func TestConfigFromLookupEnvExplicitEmpty(t *testing.T) {
	env := map[string]string{
		EnvServiceName:       "svc",
		EnvInternalAddr:      "",
		EnvTrustedProxyCIDRs: "",
	}
	lookup := func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
	cfg, err := ConfigFromLookupEnv(lookup)
	if err != nil {
		t.Fatalf("ConfigFromLookupEnv: %v", err)
	}
	if cfg.InternalAddr != "" {
		t.Errorf("explicit empty INTERNAL_ADDR should disable internal listener, got %q", cfg.InternalAddr)
	}
	if cfg.TrustedProxyCIDRs != "" {
		t.Errorf("explicit empty TRUSTED_PROXY_CIDRS should disable trust, got %q", cfg.TrustedProxyCIDRs)
	}
	if cfg.HTTPAddr != DefaultHTTPAddr {
		t.Errorf("unset HTTP_ADDR should default, got %q", cfg.HTTPAddr)
	}

	// Unset variables fall back to defaults.
	cfg, err = ConfigFromLookupEnv(func(key string) (string, bool) {
		if key == EnvServiceName {
			return "svc", true
		}
		return "", false
	})
	if err != nil {
		t.Fatalf("ConfigFromLookupEnv defaults: %v", err)
	}
	if cfg.InternalAddr != DefaultInternalAddr || cfg.TrustedProxyCIDRs != DefaultTrustedProxyCIDRs {
		t.Errorf("defaults not applied: internal=%q trusted=%q", cfg.InternalAddr, cfg.TrustedProxyCIDRs)
	}
}

func TestConfigLoadErrors(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"missing service name", map[string]string{}, "SERVICE_NAME"},
		{"bad timeout", map[string]string{EnvServiceName: "svc", EnvRequestTimeout: "soon"}, "REQUEST_TIMEOUT"},
		{"bad max body", map[string]string{EnvServiceName: "svc", EnvMaxBodyBytes: "lots"}, "MAX_BODY_BYTES"},
		{"negative max body", map[string]string{EnvServiceName: "svc", EnvMaxBodyBytes: "-1"}, "MaxBodyBytes"},
		{"bad log level", map[string]string{EnvServiceName: "svc", EnvLogLevel: "trace"}, "LogLevel"},
		{"bad cidr", map[string]string{EnvServiceName: "svc", EnvTrustedProxyCIDRs: "not-a-cidr"}, "TrustedProxyCIDRs"},
		{"bad http addr", map[string]string{EnvServiceName: "svc", EnvHTTPAddr: "8080"}, "HTTPAddr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.env[EnvAdminToken] = "super-secret-admin-token"
			_, err := ConfigFromLookup(mapLookup(tc.env))
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "super-secret-admin-token") {
				t.Errorf("error leaked secret: %q", err)
			}
		})
	}
}

func TestConfigValidate(t *testing.T) {
	valid := testConfig()
	if err := valid.Validate(); err != nil {
		t.Fatalf("testConfig should be valid: %v", err)
	}
	if err := DefaultConfig("svc").Validate(); err != nil {
		t.Fatalf("DefaultConfig should be valid: %v", err)
	}
	if got := DefaultConfig("svc").HTTPAddr; got != DefaultHTTPAddr {
		t.Fatalf("DefaultConfig HTTPAddr = %q, want %q", got, DefaultHTTPAddr)
	}

	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"empty name", func(c *Config) { c.ServiceName = "" }, "SERVICE_NAME"},
		{"bad name", func(c *Config) { c.ServiceName = "bad name" }, "ServiceName"},
		{"empty http addr", func(c *Config) { c.HTTPAddr = "" }, "HTTPAddr"},
		{"http addr no port", func(c *Config) { c.HTTPAddr = "localhost" }, "HTTPAddr"},
		{"http port range", func(c *Config) { c.HTTPAddr = ":70000" }, "HTTPAddr"},
		{"same addrs", func(c *Config) { c.HTTPAddr = ":8080"; c.InternalAddr = ":8080" }, "must differ"},
		{"bad internal addr", func(c *Config) { c.InternalAddr = ":::" }, "InternalAddr"},
		{"empty log level", func(c *Config) { c.LogLevel = "" }, "LogLevel"},
		{"bad log level", func(c *Config) { c.LogLevel = "verbose" }, "LogLevel"},
		{"bad cidr", func(c *Config) { c.TrustedProxyCIDRs = "127.0.0.1" }, "TrustedProxyCIDRs"},
		{"zero timeout", func(c *Config) { c.RequestTimeout = 0 }, "RequestTimeout"},
		{"negative timeout", func(c *Config) { c.RequestTimeout = -time.Second }, "RequestTimeout"},
		{"zero body limit", func(c *Config) { c.MaxBodyBytes = 0 }, "MaxBodyBytes"},
		{"negative body limit", func(c *Config) { c.MaxBodyBytes = -5 }, "MaxBodyBytes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}

	// Empty internal address is valid and disables the internal listener.
	cfg := testConfig()
	cfg.InternalAddr = ""
	if err := cfg.Validate(); err != nil {
		t.Errorf("empty InternalAddr should be valid: %v", err)
	}
	// Empty trusted proxy list is valid.
	cfg = testConfig()
	cfg.TrustedProxyCIDRs = ""
	if err := cfg.Validate(); err != nil {
		t.Errorf("empty TrustedProxyCIDRs should be valid: %v", err)
	}
	// Log level is matched case-insensitively.
	cfg = testConfig()
	cfg.LogLevel = "DEBUG"
	if err := cfg.Validate(); err != nil {
		t.Errorf("uppercase LogLevel should be valid: %v", err)
	}
}

func TestConfigNeverLogsSecrets(t *testing.T) {
	cfg := testConfig()
	cfg.AdminToken = "admin-token-secret-xyz"
	cfg.ServiceToken = "service-token-secret-xyz"
	cfg.WebhookSecret = "webhook-secret-xyz"

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("config", "config", cfg)
	rendered := buf.String()

	for _, secret := range []string{cfg.AdminToken, cfg.ServiceToken, cfg.WebhookSecret} {
		if strings.Contains(rendered, secret) {
			t.Errorf("log output leaked secret %q: %s", secret, rendered)
		}
		if strings.Contains(cfg.String(), secret) {
			t.Errorf("Config.String leaked secret %q: %s", secret, cfg.String())
		}
	}
	for _, want := range []string{`"admin_token_set":true`, `"service_token_set":true`, `"webhook_secret_set":true`, `"service_name":"test-service"`} {
		if !strings.Contains(rendered, want) {
			t.Errorf("log output missing %s: %s", want, rendered)
		}
	}
	if strings.Contains(cfg.String(), "super") {
		t.Errorf("unexpected String() output: %s", cfg.String())
	}
}
