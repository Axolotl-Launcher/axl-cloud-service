// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads and validates the mirrors service configuration from
// environment variables.
package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/geo"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Environment variable defaults for the mirrors service.
const (
	DefaultServiceName        = "axl-mirrors"
	DefaultHTTPAddr           = ":8084"
	DefaultInternalAddr       = ":9094"
	DefaultUpdatesInternalURL = "http://127.0.0.1:8082"
	DefaultHeartbeatTTL       = 10 * time.Minute
	DefaultUpdatesCacheTTL    = 30 * time.Second
	DefaultManifestKeyID      = "mirrors-v1"
	EphemeralManifestKeyID    = "ephemeral-dev"

	EnvMirrorsHTTPAddr      = "MIRRORS_HTTP_ADDR"
	EnvDatabaseURL          = "DATABASE_URL"
	EnvUpdatesInternalURL   = "UPDATES_INTERNAL_URL"
	EnvHeartbeatTTL         = "MIRROR_HEARTBEAT_TTL"
	EnvUpdatesCacheTTL      = "UPDATES_CACHE_TTL"
	EnvDefaultRegion        = "MIRRORS_DEFAULT_REGION"
	EnvClientGeoCliRules    = "MIRRORS_CLIENT_GEO_RULES"
	EnvManifestSigningKey   = "MIRROR_MANIFEST_SIGNING_KEY"
	EnvManifestSigningKeyID = "MIRROR_MANIFEST_KEY_ID"
)

// Config is the complete mirrors service configuration.
type Config struct {
	Service              servicekit.Config
	DatabaseURL          string
	UpdatesInternalURL   string
	InternalServiceToken string
	HeartbeatTTL         time.Duration
	UpdatesCacheTTL      time.Duration
	DefaultRegion        string
	GeoRules             *geo.RuleSet
	ManifestSigningKey   ed25519.PrivateKey
	ManifestKeyID        string
	ManifestKeyEphemeral bool
}

// Load reads and validates configuration from the process environment.
func Load() (Config, error) {
	return FromLookup(os.LookupEnv)
}

// FromLookup builds and validates a Config from a lookup function. Unset or
// empty variables take their defaults, except INTERNAL_ADDR where an explicit
// empty value disables the internal listener (matching servicekit).
func FromLookup(lookup func(string) (string, bool)) (Config, error) {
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
	getNonEmpty := func(key string) (string, bool) {
		v, ok := get(key)
		if !ok || v == "" {
			return "", false
		}
		return v, true
	}

	serviceCfg, err := servicekit.ConfigFromLookupEnv(func(key string) (string, bool) {
		switch key {
		case servicekit.EnvServiceName:
			if v, ok := getNonEmpty(key); ok {
				return v, true
			}
			return DefaultServiceName, true
		case servicekit.EnvHTTPAddr:
			if v, ok := getNonEmpty(EnvMirrorsHTTPAddr); ok {
				return v, true
			}
			if v, ok := getNonEmpty(servicekit.EnvHTTPAddr); ok {
				return v, true
			}
			return DefaultHTTPAddr, true
		case servicekit.EnvInternalAddr:
			if v, ok := lookup(key); ok {
				return v, true
			}
			return DefaultInternalAddr, true
		default:
			return lookup(key)
		}
	})
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		Service:              serviceCfg,
		InternalServiceToken: serviceCfg.ServiceToken,
	}

	if v, ok := getNonEmpty(EnvDatabaseURL); ok {
		cfg.DatabaseURL = v
	}

	updatesURL := DefaultUpdatesInternalURL
	if v, ok := getNonEmpty(EnvUpdatesInternalURL); ok {
		updatesURL = v
	}
	normalizedUpdatesURL, err := normalizeBaseURL(updatesURL)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", EnvUpdatesInternalURL, err)
	}
	cfg.UpdatesInternalURL = normalizedUpdatesURL

	cfg.HeartbeatTTL = DefaultHeartbeatTTL
	if raw, ok := getNonEmpty(EnvHeartbeatTTL); ok {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("%s must be a positive duration", EnvHeartbeatTTL)
		}
		cfg.HeartbeatTTL = d
	}

	cfg.UpdatesCacheTTL = DefaultUpdatesCacheTTL
	if raw, ok := getNonEmpty(EnvUpdatesCacheTTL); ok {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("%s must be a positive duration", EnvUpdatesCacheTTL)
		}
		cfg.UpdatesCacheTTL = d
	}

	if raw, ok := getNonEmpty(EnvDefaultRegion); ok {
		region := domain.NormalizeCountry(raw)
		if region == "" {
			return Config{}, fmt.Errorf("%s must be a two-letter ISO country code", EnvDefaultRegion)
		}
		cfg.DefaultRegion = region
	}

	geoRaw, _ := lookup(EnvClientGeoCliRules)
	rules, err := geo.ParseRules(geoRaw)
	if err != nil {
		return Config{}, err
	}
	cfg.GeoRules = rules

	key, ephemeral, err := loadSigningKey(lookup)
	if err != nil {
		return Config{}, err
	}
	cfg.ManifestSigningKey = key
	cfg.ManifestKeyEphemeral = ephemeral

	keyID := DefaultManifestKeyID
	if ephemeral {
		keyID = EphemeralManifestKeyID
	}
	if raw, ok := getNonEmpty(EnvManifestSigningKeyID); ok {
		keyID = raw
	}
	if !validKeyID(keyID) {
		return Config{}, fmt.Errorf("%s must be 1-64 characters of [A-Za-z0-9._-]", EnvManifestSigningKeyID)
	}
	cfg.ManifestKeyID = keyID

	return cfg, nil
}

func loadSigningKey(lookup func(string) (string, bool)) (ed25519.PrivateKey, bool, error) {
	raw, ok := lookup(EnvManifestSigningKey)
	raw = strings.TrimSpace(raw)
	if !ok || raw == "" {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, true, fmt.Errorf("generate ephemeral manifest signing key: %w", err)
		}
		return priv, true, nil
	}
	decoded, err := decodeBase64Flexible(raw)
	if err != nil {
		return nil, false, fmt.Errorf("%s must be base64 (standard or URL-safe)", EnvManifestSigningKey)
	}
	switch len(decoded) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(decoded), false, nil
	case ed25519.PrivateKeySize:
		derived := ed25519.NewKeyFromSeed(decoded[:ed25519.SeedSize])
		if !equalBytes(derived, decoded) {
			return nil, false, fmt.Errorf("%s contains an inconsistent Ed25519 private key", EnvManifestSigningKey)
		}
		return ed25519.PrivateKey(decoded), false, nil
	default:
		return nil, false, fmt.Errorf("%s must decode to a 32-byte seed or 64-byte Ed25519 private key", EnvManifestSigningKey)
	}
}

func decodeBase64Flexible(raw string) ([]byte, error) {
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if b, err := enc.DecodeString(raw); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func validKeyID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func normalizeBaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("must not be empty")
	}
	if len(s) > 512 {
		return "", errors.New("must be at most 512 characters")
	}
	if strings.Contains(s, "#") {
		return "", errors.New("must not contain a fragment")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %v", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if !u.IsAbs() || (scheme != "http" && scheme != "https") || u.Host == "" || u.Opaque != "" {
		return "", errors.New("must be an absolute http(s) URL")
	}
	if u.User != nil {
		return "", errors.New("must not contain userinfo")
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("must not contain a query string")
	}
	if u.Fragment != "" {
		return "", errors.New("must not contain a fragment")
	}
	u.Scheme = scheme
	return strings.TrimRight(u.String(), "/"), nil
}
