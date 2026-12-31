// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

func TestParseReportWindow(t *testing.T) {
	now := time.Date(2027, 1, 5, 12, 30, 0, 0, time.UTC)
	cases := []struct {
		name     string
		from, to string
		wantFrom string
		wantTo   string
		wantDays int
		wantErr  bool
	}{
		{"defaults last 7 days", "", "", "2026-12-30", "2027-01-05", 7, false},
		{"date only", "2027-01-01", "2027-01-03", "2027-01-01", "2027-01-03", 3, false},
		{"rfc3339 utc", "2027-01-01T00:00:00Z", "2027-01-02T23:59:59Z", "2027-01-01", "2027-01-02", 2, false},
		{"rfc3339 offset converts to utc day", "2027-01-02T01:00:00+02:00", "2027-01-02T23:00:00-02:00", "2027-01-01", "2027-01-03", 3, false},
		{"same day", "2027-01-01", "2027-01-01", "2027-01-01", "2027-01-01", 1, false},
		{"missing from uses 7 day default ending at to", "", "2027-01-03", "2026-12-28", "2027-01-03", 7, false},
		{"missing to uses today", "2027-01-01", "", "2027-01-01", "2027-01-05", 5, false},
		{"366 days allowed", "2026-01-01", "2027-01-01", "2026-01-01", "2027-01-01", 366, false},
		{"367 days rejected", "2025-12-31", "2027-01-01", "", "", 0, true},
		{"to before from", "2027-01-03", "2027-01-01", "", "", 0, true},
		{"timestamp to before from same day", "2027-01-03T12:00:00Z", "2027-01-03T06:00:00Z", "", "", 0, true},
		{"invalid from", "yesterday", "2027-01-03", "", "", 0, true},
		{"invalid to", "2027-01-01", "2027/01/03", "", "", 0, true},
		{"garbage date", "2027-13-01", "2027-01-03", "", "", 0, true},
		{"future from with default to", "2027-02-01", "", "", "", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseReportWindow(tc.from, tc.to, now)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.FromDay.Format("2006-01-02") != tc.wantFrom || got.ToDay.Format("2006-01-02") != tc.wantTo {
				t.Errorf("window = %s..%s, want %s..%s", got.FromDay.Format("2006-01-02"), got.ToDay.Format("2006-01-02"), tc.wantFrom, tc.wantTo)
			}
			if got.Days() != tc.wantDays {
				t.Errorf("Days = %d, want %d", got.Days(), tc.wantDays)
			}
			if !got.ToExclusive().Equal(got.ToDay.AddDate(0, 0, 1)) {
				t.Errorf("ToExclusive = %v", got.ToExclusive())
			}
		})
	}
}

func TestDimensions(t *testing.T) {
	for _, d := range Dimensions() {
		if !IsKnownDimension(d) {
			t.Errorf("dimension %q not recognized", d)
		}
	}
	if IsKnownDimension("unknown") {
		t.Errorf("unexpected dimension accepted")
	}
	if len(DimensionColumn) != 7 {
		t.Errorf("DimensionColumn has %d entries", len(DimensionColumn))
	}
}
