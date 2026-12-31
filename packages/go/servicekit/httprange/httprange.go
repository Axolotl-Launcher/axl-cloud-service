// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package httprange parses single byte Range headers and evaluates If-Range
// preconditions for HTTP file and blob handlers.
package httprange

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Sentinel errors returned by Parse. Use errors.Is to inspect them.
var (
	// ErrInvalid marks a malformed Range header or an unsupported form such
	// as multiple ranges.
	ErrInvalid = errors.New("invalid range")
	// ErrUnsatisfiable marks a well-formed range that does not overlap the
	// representation (for example a start beyond the size).
	ErrUnsatisfiable = errors.New("range not satisfiable")
)

// Range is a resolved, inclusive byte range within a representation.
type Range struct {
	// Start is the first byte position (inclusive).
	Start int64
	// End is the last byte position (inclusive).
	End int64
	// Suffix is true when the header used the bytes=-N suffix form.
	Suffix bool
}

// Length returns the number of bytes covered by the range.
func (r Range) Length() int64 {
	if r.End < r.Start {
		return 0
	}
	return r.End - r.Start + 1
}

// ContentRange formats the Content-Range header value for a satisfied range:
// "bytes <start>-<end>/<size>".
func ContentRange(r Range, size int64) string {
	return fmt.Sprintf("bytes %d-%d/%d", r.Start, r.End, size)
}

// UnsatisfiedContentRange formats the Content-Range header value for a 416
// response: "bytes */<size>".
func UnsatisfiedContentRange(size int64) string {
	return fmt.Sprintf("bytes */%d", size)
}

// Parse parses a single-range `Range: bytes=...` header for a representation
// of size bytes and resolves it to inclusive start/end positions. Supported
// forms are `bytes=start-end`, `bytes=start-` and the suffix form `bytes=-N`.
//
// On failure the error wraps ErrInvalid or ErrUnsatisfiable. Callers should
// respond with 416 Range Not Satisfiable and
// `Content-Range: bytes */<size>` (see UnsatisfiedContentRange); handlers may
// also choose to ignore malformed headers and serve the full representation.
func Parse(header string, size int64) (Range, error) {
	if size < 0 {
		return Range{}, fmt.Errorf("%w: negative representation size", ErrInvalid)
	}
	value := strings.TrimSpace(header)
	if value == "" {
		return Range{}, fmt.Errorf("%w: empty header", ErrInvalid)
	}
	unit, spec, ok := strings.Cut(value, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(unit), "bytes") {
		return Range{}, fmt.Errorf("%w: expected a bytes range", ErrInvalid)
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return Range{}, fmt.Errorf("%w: empty range spec", ErrInvalid)
	}
	if strings.Contains(spec, ",") {
		return Range{}, fmt.Errorf("%w: multiple ranges are not supported", ErrInvalid)
	}
	if strings.Count(spec, "-") != 1 {
		return Range{}, fmt.Errorf("%w: malformed range %q", ErrInvalid, spec)
	}
	dash := strings.IndexByte(spec, '-')
	startStr := spec[:dash]
	endStr := spec[dash+1:]
	if startStr == "" && endStr == "" {
		return Range{}, fmt.Errorf("%w: empty range spec", ErrInvalid)
	}

	if startStr == "" {
		suffix, err := parseDigits(endStr)
		if err != nil {
			return Range{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if suffix == 0 || size == 0 {
			return Range{}, fmt.Errorf("%w: suffix range of %d bytes for size %d", ErrUnsatisfiable, suffix, size)
		}
		if suffix >= size {
			return Range{Start: 0, End: size - 1, Suffix: true}, nil
		}
		return Range{Start: size - suffix, End: size - 1, Suffix: true}, nil
	}

	start, err := parseDigits(startStr)
	if err != nil {
		return Range{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if endStr == "" {
		if size == 0 || start >= size {
			return Range{}, fmt.Errorf("%w: start %d beyond size %d", ErrUnsatisfiable, start, size)
		}
		return Range{Start: start, End: size - 1}, nil
	}

	end, err := parseDigits(endStr)
	if err != nil {
		return Range{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if end < start {
		return Range{}, fmt.Errorf("%w: end %d before start %d", ErrInvalid, end, start)
	}
	if size == 0 || start >= size {
		return Range{}, fmt.Errorf("%w: start %d beyond size %d", ErrUnsatisfiable, start, size)
	}
	if end >= size {
		end = size - 1
	}
	return Range{Start: start, End: end}, nil
}

// IfRangeMatches evaluates an If-Range header against the current
// representation validator. An empty header matches (the Range header may be
// honored). Entity tags require a strong match: weak validators never match.
// HTTP dates must equal lastModified truncated to whole seconds, and a zero
// lastModified never matches a date.
func IfRangeMatches(header, etag string, lastModified time.Time) bool {
	value := strings.TrimSpace(header)
	if value == "" {
		return true
	}
	if strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "W/") {
		if strings.HasPrefix(value, "W/") || strings.HasPrefix(etag, "W/") {
			return false
		}
		return etag != "" && value == strings.TrimSpace(etag)
	}
	parsed, err := http.ParseTime(value)
	if err != nil {
		return false
	}
	if lastModified.IsZero() {
		return false
	}
	return lastModified.UTC().Truncate(time.Second).Equal(parsed.UTC())
}

func parseDigits(s string) (int64, error) {
	if s == "" {
		return 0, errors.New("missing number")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("invalid number %q", s)
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q", s)
	}
	return n, nil
}
