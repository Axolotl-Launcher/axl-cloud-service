// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package blob

import (
	"net/url"
	"regexp"
	"strings"
)

const (
	maxVersionLen  = 64
	maxFilenameLen = 255
)

var (
	versionPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	filenamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	hexSHA256       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidVersion reports whether version is a safe single path component and
// satisfies [A-Za-z0-9][A-Za-z0-9._+-]* with a length of at most 64.
func ValidVersion(version string) bool {
	if len(version) == 0 || len(version) > maxVersionLen {
		return false
	}
	if strings.Contains(version, "..") {
		return false
	}
	return versionPattern.MatchString(version)
}

// ValidFilename reports whether filename is a safe single path component and
// satisfies [A-Za-z0-9][A-Za-z0-9._+-]* with a length of at most 255. Names
// containing ".." are always rejected to rule out traversal fragments.
func ValidFilename(filename string) bool {
	if len(filename) == 0 || len(filename) > maxFilenameLen {
		return false
	}
	if strings.Contains(filename, "..") {
		return false
	}
	return filenamePattern.MatchString(filename)
}

func normalizeSHA256(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "", nil
	}
	if !hexSHA256.MatchString(value) {
		return "", errInvalid("sha256 must be 64 hexadecimal characters")
	}
	return value, nil
}

func validateHTTPURL(raw string) error {
	if raw == "" {
		return errInvalid("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errInvalid("url is invalid")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errInvalid("url scheme must be http or https")
	}
	if u.Host == "" {
		return errInvalid("url host is required")
	}
	return nil
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ContentTypeFor returns a deterministic content type derived from the
// filename extension. Unknown binary artifacts default to
// application/octet-stream.
func ContentTypeFor(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "application/gzip"
	case strings.HasSuffix(lower, ".tar"):
		return "application/x-tar"
	case strings.HasSuffix(lower, ".zip"):
		return "application/zip"
	case strings.HasSuffix(lower, ".gz"):
		return "application/gzip"
	case strings.HasSuffix(lower, ".json"):
		return "application/json"
	case strings.HasSuffix(lower, ".txt"):
		return "text/plain; charset=utf-8"
	case strings.HasSuffix(lower, ".msi"):
		return "application/x-msi"
	case strings.HasSuffix(lower, ".dmg"):
		return "application/x-apple-diskimage"
	case strings.HasSuffix(lower, ".deb"):
		return "application/vnd.debian.binary-package"
	case strings.HasSuffix(lower, ".rpm"):
		return "application/x-rpm"
	case strings.HasSuffix(lower, ".appimage"):
		return "application/vnd.appimage"
	default:
		return "application/octet-stream"
	}
}
