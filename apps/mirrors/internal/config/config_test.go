// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestFromLookupDefaults(t *testing.T) {
	cfg, err := FromLookup(mapLookup(map[string]string{}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.Service.ServiceName != DefaultServiceName {
		t.Fatalf("ServiceName=%q", cfg.Service.ServiceName)
	}
	if cfg.Service.HTTPAddr != DefaultHTTPAddr {
		t.Fatalf("HTTPAddr=%q", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != DefaultInternalAddr {
		t.Fatalf("InternalAddr=%q", cfg.Service.InternalAddr)
	}
	if cfg.Service.LogLevel != "info" {
		t.Fatalf("LogLevel=%q", cfg.Service.LogLevel)
	}
	if cfg.DatabaseURL != "" || cfg.InternalServiceToken != "" || cfg.Service.AdminToken != "" {
		t.Fatalf("unexpected secrets/db: %+v", cfg)
	}
	if cfg.UpdatesInternalURL != DefaultUpdatesInternalURL {
		t.Fatalf("UpdatesInternalURL=%q", cfg.UpdatesInternalURL)
	}
	if cfg.HeartbeatTTL != DefaultHeartbeatTTL {
		t.Fatalf("HeartbeatTTL=%s", cfg.HeartbeatTTL)
	}
	if cfg.UpdatesCacheTTL != DefaultUpdatesCacheTTL {
		t.Fatalf("UpdatesCacheTTL=%s", cfg.UpdatesCacheTTL)
	}
	if cfg.DefaultRegion != "" {
		t.Fatalf("DefaultRegion=%q", cfg.DefaultRegion)
	}
	if cfg.GeoRules == nil || cfg.GeoRules.Len() != 0 {
		t.Fatalf("GeoRules=%v", cfg.GeoRules)
	}
	if len(cfg.ManifestSigningKey) != ed25519.PrivateKeySize {
		t.Fatalf("signing key length=%d", len(cfg.ManifestSigningKey))
	}
	if !cfg.ManifestKeyEphemeral || cfg.ManifestKeyID != EphemeralManifestKeyID {
		t.Fatalf("ephemeral=%v keyID=%q", cfg.ManifestKeyEphemeral, cfg.ManifestKeyID)
	}
}

func TestFromLookupOverrides(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	wantKey := ed25519.NewKeyFromSeed(seed)
	encodedSeed := base64.StdEncoding.EncodeToString(seed)
	values := map[string]string{
		"SERVICE_NAME":                "custom-mirrors",
		"SERVICE_VERSION":             "1.2.3",
		"MIRRORS_HTTP_ADDR":           ":9100",
		"HTTP_ADDR":                   ":9200",
		"INTERNAL_ADDR":               ":9101",
		"DATABASE_URL":                "postgres://user:test-password@localhost/mirrors",
		"ADMIN_TOKEN":                 "admin-secret",
		"INTERNAL_SERVICE_TOKEN":      "service-secret",
		"UPDATES_INTERNAL_URL":        "https://updates.internal:8082/",
		"MIRROR_HEARTBEAT_TTL":        "2m30s",
		"UPDATES_CACHE_TTL":           "1m",
		"MIRRORS_DEFAULT_REGION":      "cn",
		"MIRRORS_CLIENT_GEO_RULES":    `[{"cidr":"10.0.0.0/8","region":"US"}]`,
		"MIRROR_MANIFEST_SIGNING_KEY": encodedSeed,
		"MIRROR_MANIFEST_KEY_ID":      "k2026",
		"TRUSTED_PROXY_CIDRS":         "127.0.0.1/32",
		"LOG_LEVEL":                   "debug",
		"MAX_BODY_BYTES":              "2048",
	}
	cfg, err := FromLookup(mapLookup(values))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.Service.ServiceName != "custom-mirrors" || cfg.Service.Version != "1.2.3" {
		t.Fatalf("service identity: %+v", cfg.Service)
	}
	if cfg.Service.HTTPAddr != ":9100" || cfg.Service.InternalAddr != ":9101" {
		t.Fatalf("addrs: http=%q internal=%q", cfg.Service.HTTPAddr, cfg.Service.InternalAddr)
	}
	if cfg.DatabaseURL != values["DATABASE_URL"] || cfg.Service.AdminToken != "admin-secret" || cfg.InternalServiceToken != "service-secret" {
		t.Fatalf("secrets not loaded: %+v", cfg)
	}
	if cfg.UpdatesInternalURL != "https://updates.internal:8082" {
		t.Fatalf("UpdatesInternalURL=%q", cfg.UpdatesInternalURL)
	}
	if cfg.HeartbeatTTL != 150*time.Second || cfg.UpdatesCacheTTL != time.Minute {
		t.Fatalf("ttls: %s %s", cfg.HeartbeatTTL, cfg.UpdatesCacheTTL)
	}
	if cfg.DefaultRegion != "CN" {
		t.Fatalf("DefaultRegion=%q", cfg.DefaultRegion)
	}
	if cfg.GeoRules.Len() != 1 {
		t.Fatalf("GeoRules len=%d", cfg.GeoRules.Len())
	}
	if cfg.ManifestKeyEphemeral {
		t.Fatalf("key must not be ephemeral")
	}
	if cfg.ManifestKeyID != "k2026" {
		t.Fatalf("key id=%q", cfg.ManifestKeyID)
	}
	if !cfg.ManifestSigningKey.Equal(wantKey) {
		t.Fatalf("signing key mismatch")
	}
	if cfg.Service.MaxBodyBytes != 2048 || cfg.Service.LogLevel != "debug" {
		t.Fatalf("servicekit fields: %+v", cfg.Service)
	}
}

func TestHTTPAddrFallbackToHTTPAddr(t *testing.T) {
	cfg, err := FromLookup(mapLookup(map[string]string{"HTTP_ADDR": ":8085"}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.Service.HTTPAddr != ":8085" {
		t.Fatalf("HTTPAddr=%q", cfg.Service.HTTPAddr)
	}
}

func TestHTTPAddrMirrorsVarWinsOverHTTPAddr(t *testing.T) {
	cfg, err := FromLookup(mapLookup(map[string]string{"HTTP_ADDR": ":8085", "MIRRORS_HTTP_ADDR": ":8090"}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.Service.HTTPAddr != ":8090" {
		t.Fatalf("HTTPAddr=%q", cfg.Service.HTTPAddr)
	}
}

func TestInternalAddrExplicitEmptyDisables(t *testing.T) {
	cfg, err := FromLookup(mapLookup(map[string]string{"INTERNAL_ADDR": ""}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.Service.InternalAddr != "" {
		t.Fatalf("InternalAddr=%q, want empty", cfg.Service.InternalAddr)
	}
}

func TestSigningKey64ByteForm(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(255 - i)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	encoded := base64.RawURLEncoding.EncodeToString(priv)
	cfg, err := FromLookup(mapLookup(map[string]string{
		"MIRROR_MANIFEST_SIGNING_KEY": encoded,
		"MIRROR_MANIFEST_KEY_ID":      "url-safe-key",
	}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.ManifestKeyEphemeral || !cfg.ManifestSigningKey.Equal(priv) {
		t.Fatalf("key not loaded from 64-byte URL-safe base64")
	}
	if cfg.ManifestKeyID != "url-safe-key" {
		t.Fatalf("key id=%q", cfg.ManifestKeyID)
	}
}

func TestFromLookupValidationErrors(t *testing.T) {
	badKeyInconsistent := make([]byte, ed25519.PrivateKeySize)
	for i := range badKeyInconsistent {
		badKeyInconsistent[i] = byte(i + 1)
	}
	cases := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{"zero heartbeat ttl", map[string]string{"MIRROR_HEARTBEAT_TTL": "0s"}, "MIRROR_HEARTBEAT_TTL"},
		{"negative heartbeat ttl", map[string]string{"MIRROR_HEARTBEAT_TTL": "-1m"}, "MIRROR_HEARTBEAT_TTL"},
		{"invalid heartbeat ttl", map[string]string{"MIRROR_HEARTBEAT_TTL": "soon"}, "MIRROR_HEARTBEAT_TTL"},
		{"zero cache ttl", map[string]string{"UPDATES_CACHE_TTL": "0s"}, "UPDATES_CACHE_TTL"},
		{"invalid cache ttl", map[string]string{"UPDATES_CACHE_TTL": "abc"}, "UPDATES_CACHE_TTL"},
		{"updates url scheme", map[string]string{"UPDATES_INTERNAL_URL": "ftp://updates"}, "UPDATES_INTERNAL_URL"},
		{"updates url relative", map[string]string{"UPDATES_INTERNAL_URL": "updates:8082"}, "UPDATES_INTERNAL_URL"},
		{"updates url query", map[string]string{"UPDATES_INTERNAL_URL": "http://updates:8082/?a=1"}, "UPDATES_INTERNAL_URL"},
		{"updates url fragment", map[string]string{"UPDATES_INTERNAL_URL": "http://updates:8082/#x"}, "UPDATES_INTERNAL_URL"},
		{"updates url userinfo", map[string]string{"UPDATES_INTERNAL_URL": "http://u:p@updates:8082"}, "UPDATES_INTERNAL_URL"},
		{"bad default region", map[string]string{"MIRRORS_DEFAULT_REGION": "CHN"}, "MIRRORS_DEFAULT_REGION"},
		{"unknown default region", map[string]string{"MIRRORS_DEFAULT_REGION": "XX"}, "MIRRORS_DEFAULT_REGION"},
		{"geo rules invalid cidr", map[string]string{"MIRRORS_CLIENT_GEO_RULES": `[{"cidr":"999.0.0.0/8","region":"US"}]`}, "cidr"},
		{"geo rules invalid json", map[string]string{"MIRRORS_CLIENT_GEO_RULES": `[`}, "MIRRORS_CLIENT_GEO_RULES"},
		{"signing key bad base64", map[string]string{"MIRROR_MANIFEST_SIGNING_KEY": "not-base64-value"}, "MIRROR_MANIFEST_SIGNING_KEY"},
		{"signing key short", map[string]string{"MIRROR_MANIFEST_SIGNING_KEY": base64.StdEncoding.EncodeToString([]byte("short"))}, "MIRROR_MANIFEST_SIGNING_KEY"},
		{"signing key inconsistent", map[string]string{"MIRROR_MANIFEST_SIGNING_KEY": base64.StdEncoding.EncodeToString(badKeyInconsistent)}, "inconsistent"},
		{"bad key id chars", map[string]string{"MIRROR_MANIFEST_KEY_ID": "bad key id"}, "MIRROR_MANIFEST_KEY_ID"},
		{"bad key id length", map[string]string{"MIRROR_MANIFEST_KEY_ID": strings.Repeat("a", 65)}, "MIRROR_MANIFEST_KEY_ID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := FromLookup(mapLookup(tc.values))
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}
