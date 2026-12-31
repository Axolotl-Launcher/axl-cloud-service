// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads and validates the news service configuration from
// environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Defaults.
const (
	DefaultServiceName   = "axl-news"
	DefaultHTTPAddr      = ":8086"
	DefaultInternalAddr  = ":9096"
	DefaultPublicBaseURL = "https://api.axlmc.org"
	// DefaultMaxBodyBytes leaves headroom over the 2 MiB body_html limit for
	// JSON escaping and the remaining article metadata.
	DefaultMaxBodyBytes = 8 * 1024 * 1024
)

// Config is the complete runtime configuration of the news service.
type Config struct {
	Service       servicekit.Config
	DatabaseURL   string
	DefaultLang   string
	PublicBaseURL string
}

// LoadFromEnv loads the configuration from the process environment.
func LoadFromEnv() (Config, error) {
	return Load(os.LookupEnv)
}

// Load builds and validates the configuration from a lookup function, which
// makes defaults and overrides testable.
func Load(lookup func(string) (string, bool)) (Config, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	serviceLookup := func(key string) (string, bool) {
		switch key {
		case servicekit.EnvServiceName:
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return DefaultServiceName, true
		case servicekit.EnvHTTPAddr:
			if v, ok := lookup("NEWS_HTTP_ADDR"); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return DefaultHTTPAddr, true
		case servicekit.EnvInternalAddr:
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return DefaultInternalAddr, true
		case servicekit.EnvMaxBodyBytes:
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return strconv.Itoa(DefaultMaxBodyBytes), true
		default:
			return lookup(key)
		}
	}
	serviceCfg, err := servicekit.ConfigFromLookupEnv(serviceLookup)
	if err != nil {
		return Config{}, fmt.Errorf("service config: %w", err)
	}
	cfg := Config{
		Service:       serviceCfg,
		DefaultLang:   domain.DefaultLang,
		PublicBaseURL: DefaultPublicBaseURL,
	}
	if v, ok := lookup("DATABASE_URL"); ok {
		cfg.DatabaseURL = strings.TrimSpace(v)
	}
	if v, ok := lookup("NEWS_DEFAULT_LANG"); ok && strings.TrimSpace(v) != "" {
		lang, err := domain.NormalizeLang(v)
		if err != nil {
			return Config{}, fmt.Errorf("NEWS_DEFAULT_LANG: %w", err)
		}
		cfg.DefaultLang = lang
	}
	if v, ok := lookup("NEWS_PUBLIC_BASE_URL"); ok && strings.TrimSpace(v) != "" {
		base := strings.TrimRight(strings.TrimSpace(v), "/")
		parsed, err := url.Parse(base)
		if err != nil || parsed.Host == "" {
			return Config{}, fmt.Errorf("NEWS_PUBLIC_BASE_URL must be an absolute http(s) URL")
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" {
			return Config{}, fmt.Errorf("NEWS_PUBLIC_BASE_URL must be an absolute http(s) URL")
		}
		cfg.PublicBaseURL = base
	}
	return cfg, nil
}
