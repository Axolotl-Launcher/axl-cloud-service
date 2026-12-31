// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"testing"
)

func lookupFrom(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.ServiceName != "axl-news" {
		t.Errorf("ServiceName = %q, want axl-news", cfg.Service.ServiceName)
	}
	if cfg.Service.HTTPAddr != ":8086" {
		t.Errorf("HTTPAddr = %q, want :8086", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":9096" {
		t.Errorf("InternalAddr = %q, want :9096", cfg.Service.InternalAddr)
	}
	if cfg.Service.ServiceToken != "" {
		t.Errorf("ServiceToken = %q, want empty", cfg.Service.ServiceToken)
	}
	if cfg.Service.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info", cfg.Service.LogLevel)
	}
	if cfg.Service.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Errorf("MaxBodyBytes = %d, want %d", cfg.Service.MaxBodyBytes, DefaultMaxBodyBytes)
	}
	if cfg.DatabaseURL != "" {
		t.Errorf("DatabaseURL = %q, want empty", cfg.DatabaseURL)
	}
	if cfg.DefaultLang != "zh-CN" {
		t.Errorf("DefaultLang = %q, want zh-CN", cfg.DefaultLang)
	}
	if cfg.PublicBaseURL != "https://api.axlmc.org" {
		t.Errorf("PublicBaseURL = %q", cfg.PublicBaseURL)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{
		"SERVICE_NAME":             "news-test",
		"SERVICE_VERSION":          "v1.2.3",
		"NEWS_HTTP_ADDR":           ":18086",
		"HTTP_ADDR":                ":9999",
		"INTERNAL_ADDR":            ":19096",
		"INTERNAL_SERVICE_TOKEN":   "s3cret",
		"DATABASE_URL":             " postgres://localhost/news ",
		"NEWS_DEFAULT_LANG":        "zh-cn",
		"NEWS_PUBLIC_BASE_URL":     "https://api.example.com/",
		"LOG_LEVEL":                "debug",
		"MAX_BODY_BYTES":           "5242880",
		"TRUSTED_PROXY_CIDRS":      "10.0.0.0/8",
		"INTERNAL_ADDR_IGNORED":    "x",
		"NEWS_HTTP_ADDR_EMPTY":     "",
		"NEWS_PUBLIC_BASE_URL_KEY": "ignored",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.ServiceName != "news-test" || cfg.Service.Version != "v1.2.3" {
		t.Errorf("service identity = %+v", cfg.Service)
	}
	if cfg.Service.HTTPAddr != ":18086" {
		t.Errorf("HTTPAddr = %q, want NEWS_HTTP_ADDR precedence :18086", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":19096" {
		t.Errorf("InternalAddr = %q, want :19096", cfg.Service.InternalAddr)
	}
	if cfg.Service.ServiceToken != "s3cret" {
		t.Errorf("ServiceToken = %q", cfg.Service.ServiceToken)
	}
	if cfg.DatabaseURL != "postgres://localhost/news" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.DefaultLang != "zh-CN" {
		t.Errorf("DefaultLang = %q, want normalized zh-CN", cfg.DefaultLang)
	}
	if cfg.PublicBaseURL != "https://api.example.com" {
		t.Errorf("PublicBaseURL = %q", cfg.PublicBaseURL)
	}
	if cfg.Service.LogLevel != "debug" {
		t.Errorf("LogLevel = %q", cfg.Service.LogLevel)
	}
	if cfg.Service.MaxBodyBytes != 5242880 {
		t.Errorf("MaxBodyBytes = %d", cfg.Service.MaxBodyBytes)
	}
}

func TestLoadHTTPAddrFallbackPrecedence(t *testing.T) {
	cfg, err := Load(lookupFrom(map[string]string{"HTTP_ADDR": ":17000"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.HTTPAddr != ":17000" {
		t.Errorf("HTTPAddr = %q, want :17000", cfg.Service.HTTPAddr)
	}
	cfg, err = Load(lookupFrom(map[string]string{"HTTP_ADDR": ":17000", "NEWS_HTTP_ADDR": " "}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.HTTPAddr != ":17000" {
		t.Errorf("HTTPAddr = %q, want :17000 when NEWS_HTTP_ADDR blank", cfg.Service.HTTPAddr)
	}
}

func TestLoadInvalid(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{name: "bad lang", env: map[string]string{"NEWS_DEFAULT_LANG": "zh_CN"}},
		{name: "too long lang", env: map[string]string{"NEWS_DEFAULT_LANG": "abcdefghijklmnopqrstuvwxyzabcdefghij"}},
		{name: "bad public base ftp", env: map[string]string{"NEWS_PUBLIC_BASE_URL": "ftp://api.example.com"}},
		{name: "bad public base relative", env: map[string]string{"NEWS_PUBLIC_BASE_URL": "/api"}},
		{name: "bad http addr", env: map[string]string{"NEWS_HTTP_ADDR": "not-an-addr"}},
		{name: "same addrs", env: map[string]string{"NEWS_HTTP_ADDR": ":8080", "INTERNAL_ADDR": ":8080"}},
		{name: "bad max body", env: map[string]string{"MAX_BODY_BYTES": "nope"}},
		{name: "bad service name", env: map[string]string{"SERVICE_NAME": "bad name"}},
		{name: "bad log level", env: map[string]string{"LOG_LEVEL": "trace"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Load(lookupFrom(tc.env)); err == nil {
				t.Fatalf("Load(%v) succeeded, want error", tc.env)
			}
		})
	}
}
