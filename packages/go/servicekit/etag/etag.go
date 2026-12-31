// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package etag provides strong SHA-256 entity tags and conditional request
// helpers for HTTP handlers.
package etag

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

// Strong returns a strong, quoted ETag computed from data with SHA-256, for
// example `"2cf24dba..."`.
func Strong(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// Match reports whether an If-None-Match header value matches etag using the
// weak comparison required by RFC 9110 for If-None-Match.
//
// It understands `*`, comma-separated lists, weak validators (W/"...") and
// opaque tags that contain commas inside quotes. Malformed headers simply do
// not match.
func Match(ifNoneMatch, etag string) bool {
	header := strings.TrimSpace(ifNoneMatch)
	current := strings.TrimSpace(etag)
	if header == "" || current == "" {
		return false
	}
	if header == "*" {
		return true
	}
	want := stripWeak(current)
	if want == "" {
		return false
	}
	for _, candidate := range splitList(header) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			return true
		}
		if stripWeak(candidate) == want {
			return true
		}
	}
	return false
}

// IfNoneMatch reports whether r's If-None-Match header matches etag.
func IfNoneMatch(r *http.Request, etag string) bool {
	if r == nil {
		return false
	}
	return Match(r.Header.Get("If-None-Match"), etag)
}

// NotModified sets the ETag response header and, when the request's
// If-None-Match condition matches, writes 304 Not Modified and returns true.
// Callers must return without writing a body when NotModified reports true.
func NotModified(w http.ResponseWriter, r *http.Request, etag string) bool {
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if !IfNoneMatch(r, etag) {
		return false
	}
	w.WriteHeader(http.StatusNotModified)
	return true
}

func stripWeak(tag string) string {
	return strings.TrimPrefix(tag, "W/")
}

// splitList splits a comma-separated list of entity tags while ignoring
// commas inside quoted opaque tags.
func splitList(header string) []string {
	var (
		parts    []string
		start    int
		inQuotes bool
	)
	for i := 0; i < len(header); i++ {
		switch header[i] {
		case '"':
			inQuotes = !inQuotes
		case ',':
			if !inQuotes {
				parts = append(parts, header[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, header[start:])
	return parts
}
