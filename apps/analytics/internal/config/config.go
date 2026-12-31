// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads and validates the analytics service configuration from
// environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Default configuration values specific to the analytics service.
const (
	DefaultServiceName       = "axl-analytics"
	DefaultHTTPAddr          = ":8087"
	DefaultInternalAddr      = ":9097"
	DefaultRawRetentionDays  = 14
	DefaultRetentionInterval = time.Hour
	DefaultMaxEventAgeDays   = 7
	// DefaultMaxBodyBytes is 2 MiB so a batch of 500 events with maximum-length
	// fields fits without hitting the servicekit 1 MiB default.
	DefaultMaxBodyBytes = 2 << 20
)

// Environment variable names specific to the analytics service.
const (
	EnvHTTPAddr          = "ANALYTICS_HTTP_ADDR"
	EnvDatabaseURL       = "DATABASE_URL"
	EnvRawToken          = "ANALYTICS_RAW_TOKEN"
	EnvIPHashSecret      = "ANALYTICS_IP_HASH_SECRET"
	EnvRawRetentionDays  = "ANALYTICS_RAW_RETENTION_DAYS"
	EnvRetentionInterval = "ANALYTICS_RETENTION_INTERVAL"
	EnvMaxEventAgeDays   = "ANALYTICS_MAX_EVENT_AGE_DAYS"
)

// Config is the complete validated analytics service configuration.
type Config struct {
	Service           servicekit.Config
	DatabaseURL       string
	RawToken          string
	IPHashSecret      string
	RawRetentionDays  int
	RetentionInterval time.Duration
	MaxEventAgeDays   int
}

// LoadFromEnv loads the configuration from the process environment.
func LoadFromEnv() (Config, error) {
	return Load(os.LookupEnv)
}

// Load loads and validates the configuration from lookup. Empty ANALYTICS_*
// values are treated as unset. ANALYTICS_HTTP_ADDR takes precedence over
// HTTP_ADDR. Invalid durations or numbers are errors.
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
		case servicekit.EnvMaxBodyBytes:
			if v, ok := get(key); ok {
				return v, true
			}
			return strconv.Itoa(DefaultMaxBodyBytes), true
		default:
			return lookup(key)
		}
	}
	serviceCfg, err := servicekit.ConfigFromLookupEnv(serviceLookup)
	if err != nil {
		return Config{}, fmt.Errorf("invalid service configuration: %w", err)
	}
	cfg := Config{
		Service:           serviceCfg,
		RawRetentionDays:  DefaultRawRetentionDays,
		RetentionInterval: DefaultRetentionInterval,
		MaxEventAgeDays:   DefaultMaxEventAgeDays,
	}
	if v, ok := get(EnvDatabaseURL); ok {
		cfg.DatabaseURL = v
	}
	if v, ok := get(EnvRawToken); ok {
		cfg.RawToken = v
	}
	if v, ok := get(EnvIPHashSecret); ok {
		cfg.IPHashSecret = v
	}
	if raw, ok := get(EnvRawRetentionDays); ok {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("invalid %s: must be an integer >= 1", EnvRawRetentionDays)
		}
		cfg.RawRetentionDays = n
	}
	if raw, ok := get(EnvRetentionInterval); ok {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("invalid %s: must be a positive duration", EnvRetentionInterval)
		}
		cfg.RetentionInterval = d
	}
	if raw, ok := get(EnvMaxEventAgeDays); ok {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("invalid %s: must be an integer >= 1", EnvMaxEventAgeDays)
		}
		cfg.MaxEventAgeDays = n
	}
	return cfg, nil
}
