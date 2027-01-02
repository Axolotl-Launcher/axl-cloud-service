// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store defines the analytics storage contract and provides an
// in-memory implementation for tests/development and a pgx-backed PostgreSQL
// implementation for production.
package store

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
)

const (
	dateLayout      = "2006-01-02"
	defaultRawLimit = 50
	maxRawLimit     = 200
)

// RangeQuery selects an inclusive range of UTC days and an optional route
// class filter. FromDay and ToDay should be UTC midnights.
type RangeQuery struct {
	FromDay    time.Time
	ToDay      time.Time
	RouteClass string
}

func (q RangeQuery) fromDate() string { return q.FromDay.UTC().Format(dateLayout) }
func (q RangeQuery) toDate() string   { return q.ToDay.UTC().Format(dateLayout) }

// OverviewRow is the per-route-class aggregate over daily_rollups.
type OverviewRow struct {
	RouteClass           string
	Requests             int64
	Failures             int64
	Bytes                int64
	InconsistentRequests int64
}

// LatencySummary holds latency percentiles computed from raw events.
type LatencySummary struct {
	P50MS float64
	P95MS float64
}

// BreakdownQuery selects a dimension for a breakdown report.
type BreakdownQuery struct {
	RangeQuery
	Dimension string
}

// BreakdownRow is one dimension value and its request count.
type BreakdownRow struct {
	Value    string
	Requests int64
}

// FailureRow is one (route_class, error_code) failure aggregate.
type FailureRow struct {
	RouteClass string
	Code       string
	Count      int64
}

// ActiveRow is one UTC day of the active report.
type ActiveRow struct {
	Date              string
	DistinctEgressIPs int64
	CheckRequests     int64
	DownloadRequests  int64
	SecurityRequests  int64
}

// TrafficCounts combines all route classes in one five-minute interval.
type TrafficCounts struct {
	DistinctEgressIPs int64
	Requests          int64
}

// RawCursor is the opaque pagination position of the raw event listing.
type RawCursor struct {
	OccurredAt time.Time
	ID         int64
}

// RawQuery selects retained raw events in [From, To) ordered by
// occurred_at DESC, id DESC. Limit is the page size; stores return at most
// Limit+1 rows so callers can detect a following page.
type RawQuery struct {
	From       time.Time
	To         time.Time
	RouteClass string
	Limit      int
	Before     *RawCursor
}

// RawAccessLogEntry is the audit information recorded for a successful raw
// detail query. The store stamps OccurredAt from its own clock.
type RawAccessLogEntry struct {
	Actor       string
	RequestID   string
	QueryParams map[string]string
}

// RawAccessLog is a recorded raw access audit row.
type RawAccessLog struct {
	ID          int64
	Actor       string
	RequestID   string
	QueryParams map[string]string
	OccurredAt  time.Time
}

// PruneResult reports how many rows the retention job deleted.
type PruneResult struct {
	EventsDeleted    int64
	AccessLogDeleted int64
	TrafficDeleted   int64
}

// Store is the persistence contract shared by MemoryStore and PostgresStore.
type Store interface {
	Ping(ctx context.Context) error
	Close()
	IngestEvents(ctx context.Context, events []domain.Event) error
	RouteClassAggregates(ctx context.Context, q RangeQuery) ([]OverviewRow, error)
	LatencyPercentiles(ctx context.Context, q RangeQuery) (map[string]LatencySummary, error)
	Breakdown(ctx context.Context, q BreakdownQuery) ([]BreakdownRow, error)
	FailureCounts(ctx context.Context, q RangeQuery) ([]FailureRow, error)
	ActiveDaily(ctx context.Context, q RangeQuery) ([]ActiveRow, error)
	Traffic(ctx context.Context, from, to time.Time) (map[time.Time]TrafficCounts, error)
	DistinctEgressByDay(ctx context.Context, fromDay, toDay time.Time, routeClass string) (map[string]int64, error)
	QueryRawEvents(ctx context.Context, q RawQuery, audit RawAccessLogEntry) ([]domain.Event, error)
	Prune(ctx context.Context, rawCutoff, accessCutoff, trafficCutoff time.Time) (PruneResult, error)
}

func roundLatency(ms float64) int64 {
	return int64(math.Round(ms))
}

func failureCode(e domain.Event) string {
	if e.ErrorCode != "" {
		return e.ErrorCode
	}
	if e.Outcome != "" {
		return e.Outcome
	}
	return "unknown"
}

func dayOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Percentile returns the p-quantile of an ascending sorted slice using linear
// interpolation between closest ranks (the same definition as PostgreSQL
// percentile_cont). It returns 0 for an empty slice.
func Percentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[n-1]
	}
	pos := p * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

func summarizeLatencies(groups map[string][]float64) map[string]LatencySummary {
	out := make(map[string]LatencySummary, len(groups))
	for class, values := range groups {
		if len(values) == 0 {
			continue
		}
		sorted := append([]float64(nil), values...)
		sort.Float64s(sorted)
		out[class] = LatencySummary{
			P50MS: Percentile(sorted, 0.50),
			P95MS: Percentile(sorted, 0.95),
		}
	}
	return out
}

func cloneEvent(e domain.Event) domain.Event {
	out := e
	out.InconsistencyReasons = append([]string{}, e.InconsistencyReasons...)
	if e.Status != nil {
		v := *e.Status
		out.Status = &v
	}
	if e.LatencyMS != nil {
		v := *e.LatencyMS
		out.LatencyMS = &v
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func rawLimit(limit int) int {
	if limit <= 0 {
		return defaultRawLimit
	}
	if limit > maxRawLimit {
		return maxRawLimit
	}
	return limit
}

func normalizeRawQuery(q RawQuery) RawQuery {
	q.Limit = rawLimit(q.Limit)
	q.From = q.From.UTC()
	q.To = q.To.UTC()
	return q
}

func eventBeforeCursor(e domain.Event, cursor *RawCursor) bool {
	if cursor == nil {
		return true
	}
	if e.OccurredAt.Before(cursor.OccurredAt) {
		return true
	}
	if e.OccurredAt.Equal(cursor.OccurredAt) {
		return e.ID < cursor.ID
	}
	return false
}
