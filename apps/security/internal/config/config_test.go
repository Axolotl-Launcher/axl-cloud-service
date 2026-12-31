// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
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
	if cfg.Service.ServiceName != "axl-security" {
		t.Errorf("ServiceName = %q", cfg.Service.ServiceName)
	}
	if cfg.Service.HTTPAddr != ":8085" {
		t.Errorf("HTTPAddr = %q", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":9095" {
		t.Errorf("InternalAddr = %q", cfg.Service.InternalAddr)
	}
	if cfg.FeedMaxAge != time.Hour {
		t.Errorf("FeedMaxAge = %v", cfg.FeedMaxAge)
	}
	if cfg.DatabaseURL != "" || cfg.SigningKeySeed != nil || cfg.KeyID != "" || cfg.PreviousPublicKeys != nil {
		t.Errorf("unexpected non-empty defaults: %+v", cfg)
	}
	if cfg.Service.AdminToken != "" {
		t.Errorf("AdminToken should default empty")
	}
}

func TestLoadOverrides(t *testing.T) {
	seed := strings.Repeat("ab", 32)
	prevSeed := make([]byte, ed25519.SeedSize)
	for i := range prevSeed {
		prevSeed[i] = 0x7f
	}
	prevPriv := ed25519.NewKeyFromSeed(prevSeed)
	prevPub := prevPriv.Public().(ed25519.PublicKey)
	values := map[string]string{
		"SERVICE_NAME":                  "security-test",
		"SERVICE_VERSION":               "1.2.3",
		"LOG_LEVEL":                     "debug",
		"SECURITY_HTTP_ADDR":            ":18085",
		"HTTP_ADDR":                     ":19999",
		"INTERNAL_ADDR":                 ":19095",
		"ADMIN_TOKEN":                   "secret-admin-token",
		"DATABASE_URL":                  "postgres://user@localhost:5432/db",
		"SECURITY_FEED_MAX_AGE":         "30m",
		"SECURITY_SIGNING_KEY":          seed,
		"SECURITY_KEY_ID":               "prod-2027",
		"SECURITY_PREVIOUS_PUBLIC_KEYS": `{"old-1":"` + base64.StdEncoding.EncodeToString(prevPub) + `"}`,
		"SECURITY_SIGNING_KEY_FILE":     "/does/not/matter/because/env/wins",
	}
	cfg, err := Load(lookupFromMap(values))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Service.ServiceName != "security-test" || cfg.Service.Version != "1.2.3" || cfg.Service.LogLevel != "debug" {
		t.Errorf("service config not applied: %+v", cfg.Service)
	}
	if cfg.Service.HTTPAddr != ":18085" {
		t.Errorf("SECURITY_HTTP_ADDR should take precedence, got %q", cfg.Service.HTTPAddr)
	}
	if cfg.Service.InternalAddr != ":19095" {
		t.Errorf("InternalAddr = %q", cfg.Service.InternalAddr)
	}
	if cfg.Service.AdminToken != "secret-admin-token" {
		t.Errorf("AdminToken not loaded")
	}
	if cfg.DatabaseURL != "postgres://user@localhost:5432/db" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.FeedMaxAge != 30*time.Minute {
		t.Errorf("FeedMaxAge = %v", cfg.FeedMaxAge)
	}
	wantSeed, _ := hex.DecodeString(seed)
	if string(cfg.SigningKeySeed) != string(wantSeed) {
		t.Errorf("SigningKeySeed not decoded from hex")
	}
	if cfg.KeyID != "prod-2027" {
		t.Errorf("KeyID = %q", cfg.KeyID)
	}
	if len(cfg.PreviousPublicKeys) != 1 || string(cfg.PreviousPublicKeys["old-1"]) != string(prevPub) {
		t.Errorf("PreviousPublicKeys = %v", cfg.PreviousPublicKeys)
	}
}

func TestLoadHTTPAddrFallbackAndFeedMaxAgeForms(t *testing.T) {
	cfg, err := Load(lookupFromMap(map[string]string{"HTTP_ADDR": ":18085", "SECURITY_FEED_MAX_AGE": "120"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Service.HTTPAddr != ":18085" {
		t.Errorf("HTTPAddr fallback = %q", cfg.Service.HTTPAddr)
	}
	if cfg.FeedMaxAge != 120*time.Second {
		t.Errorf("integer seconds FeedMaxAge = %v", cfg.FeedMaxAge)
	}
}

func TestLoadKeyFile(t *testing.T) {
	dir := t.TempDir()
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	path := filepath.Join(dir, "signing.key")
	if err := os.WriteFile(path, []byte(base64.RawURLEncoding.EncodeToString(seed)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(lookupFromMap(map[string]string{"SECURITY_SIGNING_KEY_FILE": path}))
	if err != nil {
		t.Fatalf("Load key file: %v", err)
	}
	if string(cfg.SigningKeySeed) != string(seed) {
		t.Fatalf("seed from file mismatch")
	}

	if _, err := Load(lookupFromMap(map[string]string{"SECURITY_SIGNING_KEY_FILE": filepath.Join(dir, "missing.key")})); err == nil {
		t.Fatal("missing key file should fail")
	}
	badPath := filepath.Join(dir, "bad.key")
	if err := os.WriteFile(badPath, []byte("not-a-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(lookupFromMap(map[string]string{"SECURITY_SIGNING_KEY_FILE": badPath})); err == nil {
		t.Fatal("malformed key file should fail")
	}
}

func TestLoadRejectsMalformedConfig(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"malformed key", map[string]string{"SECURITY_SIGNING_KEY": "too-short"}},
		{"standard base64 with plus", map[string]string{"SECURITY_SIGNING_KEY": strings.Repeat("+", 43) + "="}},
		{"bad feed max age", map[string]string{"SECURITY_FEED_MAX_AGE": "forever"}},
		{"negative feed max age", map[string]string{"SECURITY_FEED_MAX_AGE": "-1h"}},
		{"zero feed max age", map[string]string{"SECURITY_FEED_MAX_AGE": "0s"}},
		{"bad key id", map[string]string{"SECURITY_KEY_ID": "bad key id!"}},
		{"bad previous keys json", map[string]string{"SECURITY_PREVIOUS_PUBLIC_KEYS": `[1,2]`}},
		{"bad previous pubkey", map[string]string{"SECURITY_PREVIOUS_PUBLIC_KEYS": `{"old-1":"abc"}`}},
		{"bad log level", map[string]string{"LOG_LEVEL": "verbose"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Load(lookupFromMap(tc.env)); err == nil {
				t.Fatalf("expected error for %v", tc.env)
			}
		})
	}
}
