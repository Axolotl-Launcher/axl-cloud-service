// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package httprange

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		name   string
		header string
		size   int64
		want   Range
	}{
		{"explicit range", "bytes=0-9", 100, Range{Start: 0, End: 9}},
		{"single byte", "bytes=0-0", 100, Range{Start: 0, End: 0}},
		{"open ended", "bytes=90-", 100, Range{Start: 90, End: 99}},
		{"end clamped to size", "bytes=90-200", 100, Range{Start: 90, End: 99}},
		{"full range", "bytes=0-99", 100, Range{Start: 0, End: 99}},
		{"suffix range", "bytes=-10", 100, Range{Start: 90, End: 99, Suffix: true}},
		{"suffix longer than size", "bytes=-500", 100, Range{Start: 0, End: 99, Suffix: true}},
		{"suffix equal to size", "bytes=-100", 100, Range{Start: 0, End: 99, Suffix: true}},
		{"case insensitive unit", "Bytes=0-4", 100, Range{Start: 0, End: 4}},
		{"whitespace around header", "  bytes=2-5  ", 10, Range{Start: 2, End: 5}},
		{"single byte representation", "bytes=0-0", 1, Range{Start: 0, End: 0}},
		{"suffix single byte rep", "bytes=-1", 1, Range{Start: 0, End: 0, Suffix: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.header, tc.size)
			if err != nil {
				t.Fatalf("Parse(%q, %d) error: %v", tc.header, tc.size, err)
			}
			if got != tc.want {
				t.Errorf("Parse(%q, %d) = %+v, want %+v", tc.header, tc.size, got, tc.want)
			}
			if tc.want.End-tc.want.Start+1 != got.Length() {
				t.Errorf("Length() = %d", got.Length())
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []struct {
		name   string
		header string
		size   int64
		want   error
	}{
		{"empty header", "", 100, ErrInvalid},
		{"missing equals", "bytes", 100, ErrInvalid},
		{"wrong unit", "items=0-5", 100, ErrInvalid},
		{"empty spec", "bytes=", 100, ErrInvalid},
		{"just dash", "bytes=-", 100, ErrInvalid},
		{"non numeric", "bytes=abc-def", 100, ErrInvalid},
		{"plus sign", "bytes=+1-2", 100, ErrInvalid},
		{"negative start", "bytes=-5-10", 100, ErrInvalid},
		{"too many dashes", "bytes=1-2-3", 100, ErrInvalid},
		{"end before start", "bytes=5-4", 100, ErrInvalid},
		{"multiple ranges", "bytes=0-1,2-3", 100, ErrInvalid},
		{"overflow", "bytes=0-99999999999999999999999", 100, ErrInvalid},
		{"negative size", "bytes=0-1", -1, ErrInvalid},
		{"start beyond size", "bytes=100-", 100, ErrUnsatisfiable},
		{"start beyond size explicit end", "bytes=100-200", 100, ErrUnsatisfiable},
		{"suffix zero", "bytes=-0", 100, ErrUnsatisfiable},
		{"open ended on empty rep", "bytes=0-", 0, ErrUnsatisfiable},
		{"suffix on empty rep", "bytes=-5", 0, ErrUnsatisfiable},
		{"explicit on empty rep", "bytes=0-0", 0, ErrUnsatisfiable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.header, tc.size)
			if err == nil {
				t.Fatalf("Parse(%q, %d) unexpectedly succeeded", tc.header, tc.size)
			}
			if !errors.Is(err, tc.want) {
				t.Errorf("Parse(%q, %d) error = %v, want errors.Is(_, %v)", tc.header, tc.size, err, tc.want)
			}
		})
	}
}

func TestHeaderFormatters(t *testing.T) {
	r := Range{Start: 0, End: 9}
	if got := ContentRange(r, 100); got != "bytes 0-9/100" {
		t.Errorf("ContentRange = %q", got)
	}
	if got := UnsatisfiedContentRange(100); got != "bytes */100" {
		t.Errorf("UnsatisfiedContentRange = %q", got)
	}
	if got := (Range{Start: 5, End: 4}).Length(); got != 0 {
		t.Errorf("empty Range.Length = %d", got)
	}
}

func TestIfRangeMatches(t *testing.T) {
	modTime := time.Date(2026, 12, 31, 10, 20, 30, 500_000_000, time.UTC)
	dateHeader := modTime.Format(http.TimeFormat)

	cases := []struct {
		name         string
		header       string
		etag         string
		lastModified time.Time
		want         bool
	}{
		{"empty header", "", `"abc"`, modTime, true},
		{"matching strong etag", `"abc"`, `"abc"`, modTime, true},
		{"matching strong etag with spaces", ` "abc" `, `"abc"`, modTime, true},
		{"different etag", `"def"`, `"abc"`, modTime, false},
		{"weak header never matches", `W/"abc"`, `"abc"`, modTime, false},
		{"weak current etag never matches", `"abc"`, `W/"abc"`, modTime, false},
		{"empty etag never matches", `"abc"`, "", modTime, false},
		{"matching date", dateHeader, `"abc"`, modTime, true},
		{"different date", modTime.Add(time.Second).Format(http.TimeFormat), `"abc"`, modTime, false},
		{"zero last modified with date", dateHeader, `"abc"`, time.Time{}, false},
		{"garbage", "not-a-date-or-etag", `"abc"`, modTime, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := IfRangeMatches(tc.header, tc.etag, tc.lastModified)
			if got != tc.want {
				t.Errorf("IfRangeMatches(%q, %q, %v) = %v, want %v", tc.header, tc.etag, tc.lastModified, got, tc.want)
			}
		})
	}
}
