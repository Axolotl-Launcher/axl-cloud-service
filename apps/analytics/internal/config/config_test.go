// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"strings"
	"testing"
	"time"
)

func lookupFromMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(lookupFromMap(map[string]string{}))
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if cfg.Service.ServiceName != "axl-analytics" {
		t.Errorf("ServiceName = %q", cfg.Service.ServiceName)
	}
	if cfg.Service.HTTPAddr != ":8087" {
		t.Errorf("HTTPAddr = %q", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":9097" {
		t.Errorf("InternalAddr = %q", cfg.Service.InternalAddr)
	}
	if cfg.DatabaseURL != "" || cfg.RawToken != "" || cfg.IPHashSecret != "" {
		t.Errorf("unexpected non-empty values: %+v", cfg)
	}
	if cfg.RawRetentionDays != 14 {
		t.Errorf("RawRetentionDays = %d, want 14", cfg.RawRetentionDays)
	}
	if cfg.RetentionInterval != time.Hour {
		t.Errorf("RetentionInterval = %v, want 1h", cfg.RetentionInterval)
	}
	if cfg.MaxEventAgeDays != 7 {
		t.Errorf("MaxEventAgeDays = %d, want 7", cfg.MaxEventAgeDays)
	}
	if cfg.Service.AdminToken != "" || cfg.Service.ServiceToken != "" {
		t.Errorf("tokens should default empty")
	}
	if cfg.Service.MaxBodyBytes != 2<<20 {
		t.Errorf("MaxBodyBytes = %d, want %d", cfg.Service.MaxBodyBytes, 2<<20)
	}
}

func TestLoadOverrides(t *testing.T) {
	values := map[string]string{
		"SERVICE_NAME":                 "analytics-test",
		"SERVICE_VERSION":              "1.2.3",
		"LOG_LEVEL":                    "debug",
		"ANALYTICS_HTTP_ADDR":          ":18087",
		"HTTP_ADDR":                    ":19999",
		"INTERNAL_ADDR":                ":19097",
		"ADMIN_TOKEN":                  "admin-token",
		"INTERNAL_SERVICE_TOKEN":       "service-token",
		"ANALYTICS_RAW_TOKEN":          "raw-token",
		"ANALYTICS_IP_HASH_SECRET":     "super-secret",
		"DATABASE_URL":                 "postgres://user:pw@localhost:5432/db",
		"ANALYTICS_RAW_RETENTION_DAYS": "21",
		"ANALYTICS_RETENTION_INTERVAL": "30m",
		"ANALYTICS_MAX_EVENT_AGE_DAYS": "3",
	}
	cfg, err := Load(lookupFromMap(values))
	if err != nil {
		t.Fatalf("Load overrides: %v", err)
	}
	if cfg.Service.ServiceName != "analytics-test" || cfg.Service.Version != "1.2.3" || cfg.Service.LogLevel != "debug" {
		t.Errorf("unexpected service config: %+v", cfg.Service)
	}
	if cfg.Service.HTTPAddr != ":18087" {
		t.Errorf("HTTPAddr = %q, want ANALYTICS_HTTP_ADDR", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":19097" {
		t.Errorf("InternalAddr = %q", cfg.Service.InternalAddr)
	}
	if cfg.Service.AdminToken != "admin-token" || cfg.Service.ServiceToken != "service-token" {
		t.Errorf("tokens not loaded: %+v", cfg.Service)
	}
	if cfg.RawToken != "raw-token" || cfg.IPHashSecret != "super-secret" {
		t.Errorf("raw config not loaded: %+v", cfg)
	}
	if cfg.DatabaseURL != "postgres://user:pw@localhost:5432/db" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.RawRetentionDays != 21 || cfg.MaxEventAgeDays != 3 || cfg.RetentionInterval != 30*time.Minute {
		t.Errorf("unexpected analytics config: %+v", cfg)
	}
}

func TestHTTPAddrFallback(t *testing.T) {
	cfg, err := Load(lookupFromMap(map[string]string{"HTTP_ADDR": ":18088"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.HTTPAddr != ":18088" {
		t.Errorf("HTTPAddr = %q, want :18088", cfg.Service.HTTPAddr)
	}
}

func TestLoadInvalidValues(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{"zero retention days", map[string]string{"ANALYTICS_RAW_RETENTION_DAYS": "0"}, "ANALYTICS_RAW_RETENTION_DAYS"},
		{"negative retention days", map[string]string{"ANALYTICS_RAW_RETENTION_DAYS": "-1"}, "ANALYTICS_RAW_RETENTION_DAYS"},
		{"non-numeric retention days", map[string]string{"ANALYTICS_RAW_RETENTION_DAYS": "soon"}, "ANALYTICS_RAW_RETENTION_DAYS"},
		{"bad interval", map[string]string{"ANALYTICS_RETENTION_INTERVAL": "soon"}, "ANALYTICS_RETENTION_INTERVAL"},
		{"zero interval", map[string]string{"ANALYTICS_RETENTION_INTERVAL": "0s"}, "ANALYTICS_RETENTION_INTERVAL"},
		{"negative interval", map[string]string{"ANALYTICS_RETENTION_INTERVAL": "-5m"}, "ANALYTICS_RETENTION_INTERVAL"},
		{"zero max age", map[string]string{"ANALYTICS_MAX_EVENT_AGE_DAYS": "0"}, "ANALYTICS_MAX_EVENT_AGE_DAYS"},
		{"bad max age", map[string]string{"ANALYTICS_MAX_EVENT_AGE_DAYS": "abc"}, "ANALYTICS_MAX_EVENT_AGE_DAYS"},
		{"bad log level", map[string]string{"LOG_LEVEL": "loud"}, "LogLevel"},
		{"bad listen addr", map[string]string{"ANALYTICS_HTTP_ADDR": "8087"}, "HTTPAddr"},
		{"bad service name", map[string]string{"SERVICE_NAME": "bad name"}, "ServiceName"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(lookupFromMap(tc.values))
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err.Error(), tc.want)
			}
		})
	}
}
