// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads and validates the security service configuration from
// environment variables.
package config

import (
	"crypto/ed25519"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/signing"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Default configuration values specific to the security service.
const (
	DefaultServiceName   = "axl-security"
	DefaultHTTPAddr      = ":8085"
	DefaultInternalAddr  = ":9095"
	DefaultFeedMaxAge    = time.Hour
	MaxSigningKeyFileLen = 4096
)

// Environment variable names specific to the security service.
const (
	EnvHTTPAddr          = "SECURITY_HTTP_ADDR"
	EnvDatabaseURL       = "DATABASE_URL"
	EnvSigningKey        = "SECURITY_SIGNING_KEY"
	EnvSigningKeyFile    = "SECURITY_SIGNING_KEY_FILE"
	EnvKeyID             = "SECURITY_KEY_ID"
	EnvPreviousPublicKey = "SECURITY_PREVIOUS_PUBLIC_KEYS"
	EnvFeedMaxAge        = "SECURITY_FEED_MAX_AGE"
)

// Config is the complete validated security service configuration.
type Config struct {
	Service            servicekit.Config
	DatabaseURL        string
	FeedMaxAge         time.Duration
	SigningKeySeed     []byte
	KeyID              string
	PreviousPublicKeys map[string]ed25519.PublicKey
}

// LoadFromEnv loads the configuration from the process environment.
func LoadFromEnv() (Config, error) {
	return Load(os.LookupEnv)
}

// Load loads the configuration from lookup. Empty SECURITY_* values are
// treated as unset. A malformed signing key, key file or duration is an error.
func Load(lookup func(string) (string, bool)) (Config, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	get := func(key string) (string, bool) {
		v, ok := lookup(key)
		if !ok {
			return "", false
		}
		v = strings.TrimSpace(v)
		if v == "" {
			return "", false
		}
		return v, true
	}
	serviceLookup := func(key string) (string, bool) {
		switch key {
		case servicekit.EnvServiceName:
			if v, ok := get(key); ok {
				return v, true
			}
			return DefaultServiceName, true
		case servicekit.EnvHTTPAddr:
			if v, ok := get(EnvHTTPAddr); ok {
				return v, true
			}
			if v, ok := get(servicekit.EnvHTTPAddr); ok {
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
	}
	serviceCfg, err := servicekit.ConfigFromLookupEnv(serviceLookup)
	if err != nil {
		return Config{}, fmt.Errorf("invalid service configuration: %w", err)
	}
	cfg := Config{
		Service:     serviceCfg,
		FeedMaxAge:  DefaultFeedMaxAge,
		DatabaseURL: strings.TrimSpace(mustGet(lookup, EnvDatabaseURL)),
	}

	if raw, ok := get(EnvFeedMaxAge); ok {
		d, err := parseFeedMaxAge(raw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvFeedMaxAge, err)
		}
		cfg.FeedMaxAge = d
	}
	if raw, ok := get(EnvKeyID); ok {
		if err := signing.ValidateKeyID(raw); err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvKeyID, err)
		}
		cfg.KeyID = raw
	}
	if raw, ok := get(EnvPreviousPublicKey); ok {
		prev, err := signing.ParsePreviousPublicKeys(raw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvPreviousPublicKey, err)
		}
		cfg.PreviousPublicKeys = prev
	}
	if raw, ok := get(EnvSigningKey); ok {
		seed, err := signing.ParseSeedString(raw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvSigningKey, err)
		}
		cfg.SigningKeySeed = seed
	} else if path, ok := get(EnvSigningKeyFile); ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read %s: %w", EnvSigningKeyFile, err)
		}
		if len(data) > MaxSigningKeyFileLen {
			return Config{}, fmt.Errorf("invalid %s: file is too large", EnvSigningKeyFile)
		}
		seed, err := signing.ParseSeedString(string(data))
		if err != nil {
			return Config{}, fmt.Errorf("invalid %s: %w", EnvSigningKeyFile, err)
		}
		cfg.SigningKeySeed = seed
	}
	return cfg, nil
}

func mustGet(lookup func(string) (string, bool), key string) string {
	v, _ := lookup(key)
	return v
}

func parseFeedMaxAge(raw string) (time.Duration, error) {
	if d, err := time.ParseDuration(raw); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("duration must be positive")
		}
		return d, nil
	}
	secs, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("must be a Go duration (for example 1h) or positive integer seconds, got %q", raw)
	}
	if secs <= 0 || secs > math.MaxInt64/int64(time.Second) {
		return 0, fmt.Errorf("duration must be a positive number of seconds, got %q", raw)
	}
	return time.Duration(secs) * time.Second, nil
}
