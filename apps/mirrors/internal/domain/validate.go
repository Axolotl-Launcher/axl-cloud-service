// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Limit constants for admin supplied fields.
const (
	MaxMirrorNameLength = 100
	MaxMirrorListItems  = 100
	MaxPublicBaseURLLen = 512
	MaxISPNameLength    = 128
	MaxASN              = int64(4294967295)
)

// ValidKind reports whether k is a supported mirror kind.
func ValidKind(k string) bool {
	return k == KindManaged || k == KindStatic
}

// ValidState reports whether s is a supported mirror artifact state.
func ValidState(s string) bool {
	switch s {
	case StateAvailable, StatePending, StateFailed, StatePurged:
		return true
	default:
		return false
	}
}

// NormalizeName trims and validates a mirror name.
func NormalizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("name is required")
	}
	if !utf8.ValidString(name) {
		return "", errors.New("name must be valid UTF-8")
	}
	if utf8.RuneCountInString(name) > MaxMirrorNameLength {
		return "", fmt.Errorf("name must be at most %d characters", MaxMirrorNameLength)
	}
	return name, nil
}

// NormalizePublicBaseURL validates an absolute http(s) base URL without a
// query string, fragment or userinfo, and normalizes trailing slashes away.
func NormalizePublicBaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("public_base_url is required")
	}
	if len(s) > MaxPublicBaseURLLen {
		return "", fmt.Errorf("public_base_url must be at most %d characters", MaxPublicBaseURLLen)
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return "", errors.New("public_base_url must not contain whitespace")
	}
	if strings.Contains(s, "#") {
		return "", errors.New("public_base_url must not contain a fragment")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("public_base_url is not a valid URL: %v", err)
	}
	if !u.IsAbs() || u.Opaque != "" {
		return "", errors.New("public_base_url must be an absolute URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("public_base_url must use http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("public_base_url must include a host")
	}
	if u.User != nil {
		return "", errors.New("public_base_url must not include userinfo")
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("public_base_url must not include a query string")
	}
	if u.Fragment != "" {
		return "", errors.New("public_base_url must not include a fragment")
	}
	u.Scheme = scheme
	normalized := strings.TrimRight(u.String(), "/")
	if normalized == "" {
		return "", errors.New("public_base_url must be an absolute URL")
	}
	return normalized, nil
}

// NormalizeRegions trims, upper-cases, validates and deduplicates mirror
// regions. Entries are ISO 3166-1 alpha-2 codes or "*" for any region.
func NormalizeRegions(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		region := strings.ToUpper(strings.TrimSpace(raw))
		if region == "" {
			return nil, errors.New("regions must not contain empty values")
		}
		if region != "*" && !isAlpha2(region) {
			return nil, fmt.Errorf("region %q must be a two-letter country code or \"*\"", raw)
		}
		if seen[region] {
			continue
		}
		seen[region] = true
		out = append(out, region)
		if len(out) > MaxMirrorListItems {
			return nil, fmt.Errorf("at most %d regions are allowed", MaxMirrorListItems)
		}
	}
	return out, nil
}

// NormalizeASNs validates and deduplicates 32-bit autonomous system numbers.
func NormalizeASNs(in []int64) ([]int64, error) {
	out := make([]int64, 0, len(in))
	seen := map[int64]bool{}
	for _, asn := range in {
		if asn <= 0 || asn > MaxASN {
			return nil, fmt.Errorf("asn %d must be between 1 and %d", asn, MaxASN)
		}
		if seen[asn] {
			continue
		}
		seen[asn] = true
		out = append(out, asn)
		if len(out) > MaxMirrorListItems {
			return nil, fmt.Errorf("at most %d ASNs are allowed", MaxMirrorListItems)
		}
	}
	return out, nil
}

// NormalizeISPs trims, validates and deduplicates ISP names
// case-insensitively while keeping the first spelling.
func NormalizeISPs(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		isp := strings.TrimSpace(raw)
		if isp == "" {
			return nil, errors.New("isps must not contain empty values")
		}
		if !utf8.ValidString(isp) {
			return nil, errors.New("isps must be valid UTF-8")
		}
		if utf8.RuneCountInString(isp) > MaxISPNameLength {
			return nil, fmt.Errorf("isp names must be at most %d characters", MaxISPNameLength)
		}
		key := strings.ToLower(isp)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, isp)
		if len(out) > MaxMirrorListItems {
			return nil, fmt.Errorf("at most %d ISPs are allowed", MaxMirrorListItems)
		}
	}
	return out, nil
}

// NormalizeCountry normalizes a two-letter country code hint. Unknown or
// invalid values (including Cloudflare's "XX") yield "".
func NormalizeCountry(raw string) string {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if !isAlpha2(code) || code == "XX" {
		return ""
	}
	return code
}

func isAlpha2(s string) bool {
	if len(s) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// HashToken returns the lowercase hexadecimal SHA-256 digest of a mirror
// agent token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewMirrorToken returns a fresh random 32-byte base64url (unpadded) agent
// token.
func NewMirrorToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate mirror token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// NewMirrorID returns a fresh opaque mirror identifier.
func NewMirrorID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate mirror id: %w", err)
	}
	return "mir_" + hex.EncodeToString(buf), nil
}
