// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads and validates the assets service configuration from
// environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Default values for the assets service.
const (
	DefaultServiceName      = "axl-assets"
	DefaultHTTPAddr         = ":8083"
	DefaultInternalAddr     = ":9093"
	DefaultDistRoot         = "./instance/dist"
	DefaultGitHubRepo       = "Axolotl-Launcher/Axolotl"
	DefaultMaxArtifactBytes = int64(4) << 30 // 4 GiB
	DefaultDownloadTimeout  = 30 * time.Minute
)

var githubRepoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Config is the complete runtime configuration of the assets service.
// Secrets are held in Service.ServiceToken and never logged.
type Config struct {
	Service servicekit.Config

	DistRoot              string
	DatabaseURL           string
	InternalServiceToken  string
	CloudflareOnly        bool
	ReadOnly              bool
	AllowRevokedDownloads bool
	GitHubRepo            string
	DistServer            string
	MaxArtifactBytes      int64
	DownloadTimeout       time.Duration
}

// Load reads the configuration from the process environment.
func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup builds and validates the configuration from a lookup
// function that reports presence, such as os.LookupEnv.
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}

	skLookup := func(key string) (string, bool) {
		switch key {
		case servicekit.EnvServiceName:
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), true
			}
			return DefaultServiceName, true
		case servicekit.EnvHTTPAddr:
			if v, ok := lookup("ASSETS_HTTP_ADDR"); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), true
			}
			if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), true
			}
			return DefaultHTTPAddr, true
		case servicekit.EnvInternalAddr:
			if v, ok := lookup(key); ok {
				return strings.TrimSpace(v), true
			}
			return DefaultInternalAddr, true
		case servicekit.EnvServiceToken:
			return lookup(key)
		default:
			return lookup(key)
		}
	}
	skCfg, err := servicekit.ConfigFromLookupEnv(skLookup)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		Service:              skCfg,
		DistRoot:             DefaultDistRoot,
		DatabaseURL:          strings.TrimSpace(lookupString(lookup, "DATABASE_URL")),
		InternalServiceToken: skCfg.ServiceToken,
		GitHubRepo:           DefaultGitHubRepo,
		MaxArtifactBytes:     DefaultMaxArtifactBytes,
		DownloadTimeout:      DefaultDownloadTimeout,
	}

	if v := strings.TrimSpace(lookupString(lookup, "DIST_ROOT")); v != "" {
		if hasControlChars(v) {
			return Config{}, fmt.Errorf("DIST_ROOT must not contain control characters")
		}
		cfg.DistRoot = v
	}

	cfg.CloudflareOnly, err = booleanEnv(lookup, "ASSETS_CLOUDFLARE_ONLY", true)
	if err != nil {
		return Config{}, err
	}
	cfg.ReadOnly, err = booleanEnv(lookup, "ASSETS_READ_ONLY", false)
	if err != nil {
		return Config{}, err
	}
	cfg.AllowRevokedDownloads, err = booleanEnv(lookup, "ASSETS_ALLOW_REVOKED_DOWNLOADS", false)
	if err != nil {
		return Config{}, err
	}

	if v := strings.TrimSpace(lookupString(lookup, "GITHUB_REPO")); v != "" {
		if !validGitHubRepo(v) {
			return Config{}, fmt.Errorf("GITHUB_REPO must have the form owner/repository")
		}
		cfg.GitHubRepo = v
	}

	if v := strings.TrimSpace(lookupString(lookup, "DIST_SERVER")); v != "" {
		normalized, err := validateDistServer(v)
		if err != nil {
			return Config{}, err
		}
		cfg.DistServer = normalized
	}

	if v := strings.TrimSpace(lookupString(lookup, "ASSETS_MAX_ARTIFACT_BYTES")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return Config{}, fmt.Errorf("ASSETS_MAX_ARTIFACT_BYTES must be a positive integer")
		}
		cfg.MaxArtifactBytes = n
	}

	if v := strings.TrimSpace(lookupString(lookup, "ASSETS_DOWNLOAD_TIMEOUT")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("ASSETS_DOWNLOAD_TIMEOUT must be a positive duration such as 30m")
		}
		cfg.DownloadTimeout = d
	}

	return cfg, nil
}

func lookupString(lookup func(string) (string, bool), key string) string {
	v, ok := lookup(key)
	if !ok {
		return ""
	}
	return v
}

func booleanEnv(lookup func(string) (string, bool), key string, def bool) (bool, error) {
	v, ok := lookup(key)
	if !ok {
		return def, nil
	}
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(trimmed)
	if err != nil {
		return def, fmt.Errorf("%s must be true or false", key)
	}
	return b, nil
}

func validGitHubRepo(value string) bool {
	if !githubRepoPattern.MatchString(value) {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func validateDistServer(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("DIST_SERVER must be a valid http or https URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("DIST_SERVER must use http or https")
	}
	if u.Host == "" {
		return "", fmt.Errorf("DIST_SERVER must include a host")
	}
	if u.User != nil {
		return "", fmt.Errorf("DIST_SERVER must not include credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("DIST_SERVER must not include a query or fragment")
	}
	return strings.TrimRight(raw, "/"), nil
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}
