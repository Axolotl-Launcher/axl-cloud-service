// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Report window limits.
const (
	TrafficInterval    = 5 * time.Minute
	TrafficRetention   = 14 * 24 * time.Hour
	MaxReportRangeDays = 366
	DefaultReportDays  = 7
	maxReportBoundLen  = 64
	dateLayout         = "2006-01-02"
)

// TrafficWindow covers exactly 14 days of completed, UTC-aligned intervals.
func TrafficWindow(now time.Time) (from, to time.Time) {
	to = now.UTC().Truncate(TrafficInterval)
	return to.Add(-TrafficRetention), to
}

// DateRange is an inclusive range of UTC days. FromDay and ToDay are UTC
// midnights.
type DateRange struct {
	FromDay time.Time
	ToDay   time.Time
}

// From returns the inclusive start of the window as a UTC timestamp.
func (r DateRange) From() time.Time { return r.FromDay.UTC() }

// ToExclusive returns the exclusive end of the window (midnight UTC of the day
// after ToDay).
func (r DateRange) ToExclusive() time.Time { return r.ToDay.UTC().AddDate(0, 0, 1) }

// Days returns the number of UTC days in the inclusive range.
func (r DateRange) Days() int {
	return int(r.ToDay.UTC().Sub(r.FromDay.UTC())/(24*time.Hour)) + 1
}

// ParseReportWindow parses the from/to query parameters and converts them to
// UTC days. Bounds may be RFC3339 timestamps or YYYY-MM-DD dates. Missing
// bounds default to the last 7 UTC days ending today (now determines today).
// The end must not precede the start and the inclusive day span may not exceed
// MaxReportRangeDays.
func ParseReportWindow(fromRaw, toRaw string, now time.Time) (DateRange, error) {
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	fromRaw = strings.TrimSpace(fromRaw)
	toRaw = strings.TrimSpace(toRaw)

	var fromTime, toTime time.Time
	var fromSet, toSet bool
	if fromRaw != "" {
		t, err := parseReportBound(fromRaw)
		if err != nil {
			return DateRange{}, fmt.Errorf("invalid from: %w", err)
		}
		fromTime, fromSet = t, true
	}
	if toRaw != "" {
		t, err := parseReportBound(toRaw)
		if err != nil {
			return DateRange{}, fmt.Errorf("invalid to: %w", err)
		}
		toTime, toSet = t, true
	}
	if !toSet {
		toTime = now
	}
	if fromSet && toSet && toTime.Before(fromTime) {
		return DateRange{}, errors.New("to must not be before from")
	}

	toDay := utcDay(toTime)
	var fromDay time.Time
	if fromSet {
		fromDay = utcDay(fromTime)
	} else {
		fromDay = toDay.AddDate(0, 0, -(DefaultReportDays - 1))
	}
	if toDay.Before(fromDay) {
		return DateRange{}, errors.New("to must not be before from")
	}
	days := int(toDay.Sub(fromDay)/(24*time.Hour)) + 1
	if days > MaxReportRangeDays {
		return DateRange{}, fmt.Errorf("date range must not exceed %d days", MaxReportRangeDays)
	}
	return DateRange{FromDay: fromDay, ToDay: toDay}, nil
}

func parseReportBound(raw string) (time.Time, error) {
	if len(raw) > maxReportBoundLen {
		return time.Time{}, errors.New("bound is too long")
	}
	if t, err := time.Parse(dateLayout, raw); err == nil {
		return utcDay(t), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, errors.New("must be RFC3339 or YYYY-MM-DD")
}

// UTCDay returns midnight UTC of t's UTC calendar day.
func UTCDay(t time.Time) time.Time { return utcDay(t) }

func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// DimensionColumn maps report dimension names to daily_rollups columns.
var DimensionColumn = map[string]string{
	"client_version":   "launcher_version",
	"channel":          "channel",
	"platform":         "platform",
	"arch":             "arch",
	"package_kind":     "package_kind",
	"source":           "source",
	"user_agent_class": "user_agent_class",
}

var dimensionOrder = []string{
	"client_version", "channel", "platform", "arch", "package_kind", "source", "user_agent_class",
}

// Dimensions returns the accepted breakdown dimensions in documented order.
func Dimensions() []string { return append([]string(nil), dimensionOrder...) }

// IsKnownDimension reports whether dimension is an accepted breakdown
// dimension.
func IsKnownDimension(dimension string) bool {
	_, ok := DimensionColumn[dimension]
	return ok
}
