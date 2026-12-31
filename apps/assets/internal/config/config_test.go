// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"strings"
	"testing"
	"time"
)

func envLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := LoadFromLookup(envLookup(map[string]string{}))
	if err != nil {
		t.Fatalf("LoadFromLookup: %v", err)
	}
	if cfg.Service.ServiceName != "axl-assets" {
		t.Fatalf("ServiceName = %q", cfg.Service.ServiceName)
	}
	if cfg.Service.HTTPAddr != ":8083" {
		t.Fatalf("HTTPAddr = %q", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":9093" {
		t.Fatalf("InternalAddr = %q", cfg.Service.InternalAddr)
	}
	if cfg.DistRoot != "./instance/dist" {
		t.Fatalf("DistRoot = %q", cfg.DistRoot)
	}
	if cfg.DatabaseURL != "" || cfg.InternalServiceToken != "" {
		t.Fatalf("unexpected database/token defaults: %+v", cfg)
	}
	if !cfg.CloudflareOnly {
		t.Fatalf("CloudflareOnly default should be true")
	}
	if cfg.AllowRevokedDownloads {
		t.Fatalf("AllowRevokedDownloads default should be false")
	}
	if cfg.GitHubRepo != "Axolotl-Launcher/Axolotl" {
		t.Fatalf("GitHubRepo = %q", cfg.GitHubRepo)
	}
	if cfg.DistServer != "" {
		t.Fatalf("DistServer = %q", cfg.DistServer)
	}
	if cfg.MaxArtifactBytes != DefaultMaxArtifactBytes {
		t.Fatalf("MaxArtifactBytes = %d", cfg.MaxArtifactBytes)
	}
	if DefaultMaxArtifactBytes != int64(4)<<30 {
		t.Fatalf("DefaultMaxArtifactBytes = %d, want 4 GiB", DefaultMaxArtifactBytes)
	}
	if cfg.DownloadTimeout != 30*time.Minute {
		t.Fatalf("DownloadTimeout = %s", cfg.DownloadTimeout)
	}
	if cfg.Service.LogLevel != "info" {
		t.Fatalf("LogLevel = %q", cfg.Service.LogLevel)
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	cfg, err := LoadFromLookup(envLookup(map[string]string{
		"SERVICE_NAME":                   "custom-assets",
		"SERVICE_VERSION":                "1.2.3",
		"HTTP_ADDR":                      ":8084",
		"INTERNAL_ADDR":                  ":9094",
		"LOG_LEVEL":                      "debug",
		"INTERNAL_SERVICE_TOKEN":         "s3cret",
		"DIST_ROOT":                      "/var/lib/axl-assets",
		"DATABASE_URL":                   "postgres://user:pw@localhost/db",
		"ASSETS_CLOUDFLARE_ONLY":         "false",
		"ASSETS_ALLOW_REVOKED_DOWNLOADS": "true",
		"GITHUB_REPO":                    "Acme/Widgets",
		"DIST_SERVER":                    "https://cdn.example/base/",
		"ASSETS_MAX_ARTIFACT_BYTES":      "1048576",
		"ASSETS_DOWNLOAD_TIMEOUT":        "45s",
	}))
	if err != nil {
		t.Fatalf("LoadFromLookup: %v", err)
	}
	if cfg.Service.ServiceName != "custom-assets" || cfg.Service.Version != "1.2.3" || cfg.Service.LogLevel != "debug" {
		t.Fatalf("service fields wrong: %+v", cfg.Service)
	}
	if cfg.Service.HTTPAddr != ":8084" || cfg.Service.InternalAddr != ":9094" {
		t.Fatalf("addrs wrong: %+v", cfg.Service)
	}
	if cfg.InternalServiceToken != "s3cret" || cfg.Service.ServiceToken != "s3cret" {
		t.Fatalf("token not propagated")
	}
	if cfg.DistRoot != "/var/lib/axl-assets" || cfg.DatabaseURL == "" {
		t.Fatalf("dist/database wrong: %q %q", cfg.DistRoot, cfg.DatabaseURL)
	}
	if cfg.CloudflareOnly || !cfg.AllowRevokedDownloads {
		t.Fatalf("booleans wrong: cf=%v allowRevoked=%v", cfg.CloudflareOnly, cfg.AllowRevokedDownloads)
	}
	if cfg.GitHubRepo != "Acme/Widgets" {
		t.Fatalf("GitHubRepo = %q", cfg.GitHubRepo)
	}
	if cfg.DistServer != "https://cdn.example/base" {
		t.Fatalf("DistServer = %q", cfg.DistServer)
	}
	if cfg.MaxArtifactBytes != 1048576 || cfg.DownloadTimeout != 45*time.Second {
		t.Fatalf("limits wrong: %d %s", cfg.MaxArtifactBytes, cfg.DownloadTimeout)
	}
}

func TestAssetsHTTPAddrPrecedence(t *testing.T) {
	cfg, err := LoadFromLookup(envLookup(map[string]string{
		"HTTP_ADDR":        ":1111",
		"ASSETS_HTTP_ADDR": ":2222",
	}))
	if err != nil {
		t.Fatalf("LoadFromLookup: %v", err)
	}
	if cfg.Service.HTTPAddr != ":2222" {
		t.Fatalf("ASSETS_HTTP_ADDR should take precedence, got %q", cfg.Service.HTTPAddr)
	}
	cfg, err = LoadFromLookup(envLookup(map[string]string{"HTTP_ADDR": ":1111"}))
	if err != nil {
		t.Fatalf("LoadFromLookup: %v", err)
	}
	if cfg.Service.HTTPAddr != ":1111" {
		t.Fatalf("HTTP_ADDR fallback got %q", cfg.Service.HTTPAddr)
	}
}

func TestLoadExplicitEmptyInternalAddrDisablesListener(t *testing.T) {
	cfg, err := LoadFromLookup(envLookup(map[string]string{"INTERNAL_ADDR": ""}))
	if err != nil {
		t.Fatalf("LoadFromLookup: %v", err)
	}
	if cfg.Service.InternalAddr != "" {
		t.Fatalf("InternalAddr = %q, want empty", cfg.Service.InternalAddr)
	}
}

func TestLoadInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"bad cloudflare bool", map[string]string{"ASSETS_CLOUDFLARE_ONLY": "maybe"}, "ASSETS_CLOUDFLARE_ONLY"},
		{"bad allow revoked bool", map[string]string{"ASSETS_ALLOW_REVOKED_DOWNLOADS": "nope"}, "ASSETS_ALLOW_REVOKED_DOWNLOADS"},
		{"github repo missing slash", map[string]string{"GITHUB_REPO": "Axolotl"}, "GITHUB_REPO"},
		{"github repo extra slash", map[string]string{"GITHUB_REPO": "a/b/c"}, "GITHUB_REPO"},
		{"github repo dotdot", map[string]string{"GITHUB_REPO": "a/.."}, "GITHUB_REPO"},
		{"dist server bad scheme", map[string]string{"DIST_SERVER": "ftp://example.com"}, "DIST_SERVER"},
		{"dist server no host", map[string]string{"DIST_SERVER": "https://"}, "DIST_SERVER"},
		{"dist server query", map[string]string{"DIST_SERVER": "https://cdn.example/?a=1"}, "DIST_SERVER"},
		{"dist server fragment", map[string]string{"DIST_SERVER": "https://cdn.example/#x"}, "DIST_SERVER"},
		{"dist server credentials", map[string]string{"DIST_SERVER": "https://user:pw@cdn.example"}, "DIST_SERVER"},
		{"max bytes zero", map[string]string{"ASSETS_MAX_ARTIFACT_BYTES": "0"}, "ASSETS_MAX_ARTIFACT_BYTES"},
		{"max bytes negative", map[string]string{"ASSETS_MAX_ARTIFACT_BYTES": "-5"}, "ASSETS_MAX_ARTIFACT_BYTES"},
		{"max bytes not number", map[string]string{"ASSETS_MAX_ARTIFACT_BYTES": "huge"}, "ASSETS_MAX_ARTIFACT_BYTES"},
		{"download timeout zero", map[string]string{"ASSETS_DOWNLOAD_TIMEOUT": "0s"}, "ASSETS_DOWNLOAD_TIMEOUT"},
		{"download timeout invalid", map[string]string{"ASSETS_DOWNLOAD_TIMEOUT": "soon"}, "ASSETS_DOWNLOAD_TIMEOUT"},
		{"servicekit bad log level", map[string]string{"LOG_LEVEL": "loud"}, "LogLevel"},
		{"servicekit bad http addr", map[string]string{"ASSETS_HTTP_ADDR": "nope"}, "HTTPAddr"},
		{"dist root control char", map[string]string{"DIST_ROOT": "bad\x01path"}, "DIST_ROOT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFromLookup(envLookup(tc.env))
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want mention of %q", err, tc.want)
			}
		})
	}
}
