// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
)

type rollupKey struct {
	Day             string
	Service         string
	RouteClass      string
	Outcome         string
	Source          string
	LauncherVersion string
	Channel         string
	Platform        string
	Arch            string
	PackageKind     string
	UserAgentClass  string
}

type failureKey struct {
	Day        string
	RouteClass string
	Code       string
}

type egressKey struct {
	Day        string
	RouteClass string
	IPHash     string
}

// RollupRow mirrors one daily_rollups row (for tests and inspection).
type RollupRow struct {
	Day                  string
	Service              string
	RouteClass           string
	Outcome              string
	Source               string
	LauncherVersion      string
	Channel              string
	Platform             string
	Arch                 string
	PackageKind          string
	UserAgentClass       string
	Requests             int64
	Failures             int64
	Bytes                int64
	InconsistentRequests int64
	LatencySumMS         int64
	LatencyCount         int64
}

// EgressRow mirrors one daily_egress_ips row (for tests and inspection).
type EgressRow struct {
	Day        string
	RouteClass string
	IPHash     string
}

// MemoryStore is an in-memory Store with semantics equivalent to the
// PostgreSQL schema. Its clock is injectable for deterministic tests and is
// used for ingested_at and raw access audit timestamps.
type MemoryStore struct {
	mu           sync.RWMutex
	now          func() time.Time
	events       []domain.Event
	rollups      map[rollupKey]RollupRow
	failures     map[failureKey]int64
	egress       map[egressKey]struct{}
	traffic      map[time.Time]map[string]int64
	accessLog    []RawAccessLog
	nextEventID  int64
	nextAccessID int64
}

// NewMemoryStore returns a MemoryStore using time.Now.
func NewMemoryStore() *MemoryStore {
	return NewMemoryStoreWithClock(time.Now)
}

// NewMemoryStoreWithClock returns a MemoryStore using now as its clock. A nil
// clock falls back to time.Now.
func NewMemoryStoreWithClock(now func() time.Time) *MemoryStore {
	if now == nil {
		now = time.Now
	}
	return &MemoryStore{
		now:      now,
		rollups:  make(map[rollupKey]RollupRow),
		failures: make(map[failureKey]int64),
		egress:   make(map[egressKey]struct{}),
		traffic:  make(map[time.Time]map[string]int64),
	}
}

// Ping always succeeds for the in-memory store.
func (s *MemoryStore) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// Close is a no-op for the in-memory store.
func (s *MemoryStore) Close() {}

// IngestEvents stores raw events and updates five-minute traffic and daily
// aggregates in one atomic step.
func (s *MemoryStore) IngestEvents(ctx context.Context, events []domain.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ingestedAt := s.now().UTC()
	for _, ev := range events {
		s.nextEventID++
		stored := cloneEvent(ev)
		stored.ID = s.nextEventID
		stored.IngestedAt = ingestedAt
		s.events = append(s.events, stored)

		bucket := stored.OccurredAt.UTC().Truncate(domain.TrafficInterval)
		if s.traffic[bucket] == nil {
			s.traffic[bucket] = make(map[string]int64)
		}
		s.traffic[bucket][stored.IPHashDaily]++

		day := stored.OccurredAt.UTC().Format(dateLayout)
		failed := int64(0)
		if domain.IsFailureOutcome(stored.Outcome) {
			failed = 1
		}
		inconsistent := int64(0)
		if stored.Inconsistent {
			inconsistent = 1
		}
		var latSum, latCount int64
		if stored.LatencyMS != nil {
			latSum = int64(math.Round(*stored.LatencyMS))
			latCount = 1
		}
		key := rollupKey{
			Day:             day,
			Service:         stored.Service,
			RouteClass:      stored.RouteClass,
			Outcome:         stored.Outcome,
			Source:          stored.Source,
			LauncherVersion: stored.LauncherVersion,
			Channel:         stored.Channel,
			Platform:        stored.Platform,
			Arch:            stored.Arch,
			PackageKind:     stored.PackageKind,
			UserAgentClass:  stored.UserAgentClass,
		}
		row := s.rollups[key]
		row.Day = key.Day
		row.Service = key.Service
		row.RouteClass = key.RouteClass
		row.Outcome = key.Outcome
		row.Source = key.Source
		row.LauncherVersion = key.LauncherVersion
		row.Channel = key.Channel
		row.Platform = key.Platform
		row.Arch = key.Arch
		row.PackageKind = key.PackageKind
		row.UserAgentClass = key.UserAgentClass
		row.Requests++
		row.Failures += failed
		row.Bytes += stored.Bytes
		row.InconsistentRequests += inconsistent
		row.LatencySumMS += latSum
		row.LatencyCount += latCount
		s.rollups[key] = row

		if failed == 1 {
			fk := failureKey{Day: day, RouteClass: stored.RouteClass, Code: failureCode(stored)}
			s.failures[fk]++
		}
		if stored.IPHashDaily != "" {
			ek := egressKey{Day: day, RouteClass: stored.RouteClass, IPHash: stored.IPHashDaily}
			s.egress[ek] = struct{}{}
		}
	}
	return nil
}

// RouteClassAggregates sums rollups per route class over the inclusive day
// range.
func (s *MemoryStore) RouteClassAggregates(ctx context.Context, q RangeQuery) ([]OverviewRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	from, to := q.fromDate(), q.toDate()
	s.mu.RLock()
	defer s.mu.RUnlock()
	byClass := make(map[string]*OverviewRow)
	for _, row := range s.rollups {
		if row.Day < from || row.Day > to {
			continue
		}
		if q.RouteClass != "" && row.RouteClass != q.RouteClass {
			continue
		}
		agg, ok := byClass[row.RouteClass]
		if !ok {
			agg = &OverviewRow{RouteClass: row.RouteClass}
			byClass[row.RouteClass] = agg
		}
		agg.Requests += row.Requests
		agg.Failures += row.Failures
		agg.Bytes += row.Bytes
		agg.InconsistentRequests += row.InconsistentRequests
	}
	out := make([]OverviewRow, 0, len(byClass))
	for _, agg := range byClass {
		out = append(out, *agg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RouteClass < out[j].RouteClass })
	return out, nil
}

// LatencyPercentiles computes p50/p95 latency over retained raw events in the
// inclusive day range.
func (s *MemoryStore) LatencyPercentiles(ctx context.Context, q RangeQuery) (map[string]LatencySummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	from := dayOf(q.FromDay)
	to := dayOf(q.ToDay).AddDate(0, 0, 1)
	s.mu.RLock()
	defer s.mu.RUnlock()
	groups := make(map[string][]float64)
	for _, e := range s.events {
		if e.OccurredAt.Before(from) || !e.OccurredAt.Before(to) {
			continue
		}
		if q.RouteClass != "" && e.RouteClass != q.RouteClass {
			continue
		}
		if e.LatencyMS == nil {
			continue
		}
		groups[e.RouteClass] = append(groups[e.RouteClass], *e.LatencyMS)
	}
	return summarizeLatencies(groups), nil
}

// Breakdown groups requests by a client dimension over the inclusive day
// range.
func (s *MemoryStore) Breakdown(ctx context.Context, q BreakdownQuery) ([]BreakdownRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	valueOf, ok := breakdownValue(q.Dimension)
	if !ok {
		return nil, fmt.Errorf("unknown dimension %q", q.Dimension)
	}
	from, to := q.fromDate(), q.toDate()
	s.mu.RLock()
	defer s.mu.RUnlock()
	byValue := make(map[string]int64)
	for _, row := range s.rollups {
		if row.Day < from || row.Day > to {
			continue
		}
		if q.RouteClass != "" && row.RouteClass != q.RouteClass {
			continue
		}
		byValue[valueOf(row)] += row.Requests
	}
	out := make([]BreakdownRow, 0, len(byValue))
	for value, requests := range byValue {
		out = append(out, BreakdownRow{Value: value, Requests: requests})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Requests != out[j].Requests {
			return out[i].Requests > out[j].Requests
		}
		return out[i].Value < out[j].Value
	})
	return out, nil
}

func breakdownValue(dimension string) (func(RollupRow) string, bool) {
	switch dimension {
	case "client_version":
		return func(r RollupRow) string { return r.LauncherVersion }, true
	case "channel":
		return func(r RollupRow) string { return r.Channel }, true
	case "platform":
		return func(r RollupRow) string { return r.Platform }, true
	case "arch":
		return func(r RollupRow) string { return r.Arch }, true
	case "package_kind":
		return func(r RollupRow) string { return r.PackageKind }, true
	case "source":
		return func(r RollupRow) string { return r.Source }, true
	case "user_agent_class":
		return func(r RollupRow) string { return r.UserAgentClass }, true
	default:
		return nil, false
	}
}

// FailureCounts returns failure counts grouped by route class and error code.
func (s *MemoryStore) FailureCounts(ctx context.Context, q RangeQuery) ([]FailureRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	from, to := q.fromDate(), q.toDate()
	s.mu.RLock()
	defer s.mu.RUnlock()
	type key struct{ route, code string }
	grouped := make(map[key]int64)
	for fk, count := range s.failures {
		if fk.Day < from || fk.Day > to {
			continue
		}
		if q.RouteClass != "" && fk.RouteClass != q.RouteClass {
			continue
		}
		grouped[key{route: fk.RouteClass, code: fk.Code}] += count
	}
	out := make([]FailureRow, 0, len(grouped))
	for k, count := range grouped {
		out = append(out, FailureRow{RouteClass: k.route, Code: k.code, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].RouteClass != out[j].RouteClass {
			return out[i].RouteClass < out[j].RouteClass
		}
		return out[i].Code < out[j].Code
	})
	return out, nil
}

// ActiveDaily builds the per-day activity series for every day in the
// inclusive range, including days without data.
func (s *MemoryStore) ActiveDaily(ctx context.Context, q RangeQuery) ([]ActiveRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fromDay := dayOf(q.FromDay)
	toDay := dayOf(q.ToDay)
	s.mu.RLock()
	defer s.mu.RUnlock()

	ipsByDay := make(map[string]map[string]struct{})
	for ek := range s.egress {
		day := ek.Day
		if day < q.fromDate() || day > q.toDate() {
			continue
		}
		set := ipsByDay[day]
		if set == nil {
			set = make(map[string]struct{})
			ipsByDay[day] = set
		}
		set[ek.IPHash] = struct{}{}
	}
	type counts struct{ check, download, security int64 }
	reqByDay := make(map[string]*counts)
	for _, row := range s.rollups {
		if row.Day < q.fromDate() || row.Day > q.toDate() {
			continue
		}
		c := reqByDay[row.Day]
		if c == nil {
			c = &counts{}
			reqByDay[row.Day] = c
		}
		switch row.RouteClass {
		case domain.RouteUpdateCheck:
			c.check += row.Requests
		case domain.RouteDownloadResolve, domain.RouteDownloadFetch:
			c.download += row.Requests
		case domain.RouteSecurityFetch:
			c.security += row.Requests
		}
	}
	out := make([]ActiveRow, 0, int(toDay.Sub(fromDay)/(24*time.Hour))+1)
	for d := fromDay; !d.After(toDay); d = d.AddDate(0, 0, 1) {
		date := d.Format(dateLayout)
		row := ActiveRow{Date: date, DistinctEgressIPs: int64(len(ipsByDay[date]))}
		if c := reqByDay[date]; c != nil {
			row.CheckRequests = c.check
			row.DownloadRequests = c.download
			row.SecurityRequests = c.security
		}
		out = append(out, row)
	}
	return out, nil
}

// Traffic returns non-empty five-minute buckets in [from, to).
func (s *MemoryStore) Traffic(ctx context.Context, from, to time.Time) (map[time.Time]TrafficCounts, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[time.Time]TrafficCounts)
	for start, hashes := range s.traffic {
		if start.Before(from) || !start.Before(to) {
			continue
		}
		var counts TrafficCounts
		for hash, requests := range hashes {
			counts.Requests += requests
			if hash != "" {
				counts.DistinctEgressIPs++
			}
		}
		out[start] = counts
	}
	return out, nil
}

// DistinctEgressByDay returns the number of distinct daily IP hashes per day
// for days with at least one matching row. routeClass filters the rows when
// non-empty.
func (s *MemoryStore) DistinctEgressByDay(ctx context.Context, fromDay, toDay time.Time, routeClass string) (map[string]int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	from := dayOf(fromDay).Format(dateLayout)
	to := dayOf(toDay).Format(dateLayout)
	s.mu.RLock()
	defer s.mu.RUnlock()
	sets := make(map[string]map[string]struct{})
	for ek := range s.egress {
		if ek.Day < from || ek.Day > to {
			continue
		}
		if routeClass != "" && ek.RouteClass != routeClass {
			continue
		}
		set := sets[ek.Day]
		if set == nil {
			set = make(map[string]struct{})
			sets[ek.Day] = set
		}
		set[ek.IPHash] = struct{}{}
	}
	out := make(map[string]int64, len(sets))
	for day, set := range sets {
		if len(set) > 0 {
			out[day] = int64(len(set))
		}
	}
	return out, nil
}

// QueryRawEvents returns retained raw events in [From, To) ordered by
// occurred_at DESC, id DESC, records a raw access audit row, and returns at
// most Limit+1 rows.
func (s *MemoryStore) QueryRawEvents(ctx context.Context, q RawQuery, audit RawAccessLogEntry) ([]domain.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q = normalizeRawQuery(q)
	s.mu.Lock()
	defer s.mu.Unlock()
	matched := make([]domain.Event, 0)
	for _, e := range s.events {
		if e.OccurredAt.Before(q.From) || !e.OccurredAt.Before(q.To) {
			continue
		}
		if q.RouteClass != "" && e.RouteClass != q.RouteClass {
			continue
		}
		if !eventBeforeCursor(e, q.Before) {
			continue
		}
		matched = append(matched, cloneEvent(e))
	}
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].OccurredAt.Equal(matched[j].OccurredAt) {
			return matched[i].OccurredAt.After(matched[j].OccurredAt)
		}
		return matched[i].ID > matched[j].ID
	})
	if len(matched) > q.Limit+1 {
		matched = matched[:q.Limit+1]
	}
	s.nextAccessID++
	params := cloneStringMap(audit.QueryParams)
	if params == nil {
		params = map[string]string{}
	}
	s.accessLog = append(s.accessLog, RawAccessLog{
		ID:          s.nextAccessID,
		Actor:       audit.Actor,
		RequestID:   audit.RequestID,
		QueryParams: params,
		OccurredAt:  s.now().UTC(),
	})
	return matched, nil
}

// Prune applies independent retention cutoffs and keeps all daily aggregates.
func (s *MemoryStore) Prune(ctx context.Context, rawCutoff, accessCutoff, trafficCutoff time.Time) (PruneResult, error) {
	if err := ctx.Err(); err != nil {
		return PruneResult{}, err
	}
	rawCutoff = rawCutoff.UTC()
	accessCutoff = accessCutoff.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	result := PruneResult{}
	keptEvents := make([]domain.Event, 0, len(s.events))
	for _, e := range s.events {
		if e.OccurredAt.Before(rawCutoff) {
			result.EventsDeleted++
			continue
		}
		keptEvents = append(keptEvents, e)
	}
	s.events = keptEvents
	keptLogs := make([]RawAccessLog, 0, len(s.accessLog))
	for _, entry := range s.accessLog {
		if entry.OccurredAt.Before(accessCutoff) {
			result.AccessLogDeleted++
			continue
		}
		keptLogs = append(keptLogs, entry)
	}
	s.accessLog = keptLogs
	for start, hashes := range s.traffic {
		if start.Before(trafficCutoff) {
			result.TrafficDeleted += int64(len(hashes))
			delete(s.traffic, start)
		}
	}
	return result, nil
}

// Events returns a copy of all retained raw events in ingest order.
func (s *MemoryStore) Events() []domain.Event {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Event, 0, len(s.events))
	for _, e := range s.events {
		out = append(out, cloneEvent(e))
	}
	return out
}

// Rollups returns a sorted copy of all daily rollup rows.
func (s *MemoryStore) Rollups() []RollupRow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RollupRow, 0, len(s.rollups))
	for _, row := range s.rollups {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Day != b.Day {
			return a.Day < b.Day
		}
		if a.RouteClass != b.RouteClass {
			return a.RouteClass < b.RouteClass
		}
		if a.Service != b.Service {
			return a.Service < b.Service
		}
		if a.Outcome != b.Outcome {
			return a.Outcome < b.Outcome
		}
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		return a.LauncherVersion < b.LauncherVersion
	})
	return out
}

// EgressRows returns a sorted copy of all daily egress IP rows.
func (s *MemoryStore) EgressRows() []EgressRow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]EgressRow, 0, len(s.egress))
	for ek := range s.egress {
		out = append(out, EgressRow{Day: ek.Day, RouteClass: ek.RouteClass, IPHash: ek.IPHash})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day < out[j].Day
		}
		if out[i].RouteClass != out[j].RouteClass {
			return out[i].RouteClass < out[j].RouteClass
		}
		return out[i].IPHash < out[j].IPHash
	})
	return out
}

// AccessLogEntries returns a copy of all raw access audit rows.
func (s *MemoryStore) AccessLogEntries() []RawAccessLog {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RawAccessLog, 0, len(s.accessLog))
	for _, entry := range s.accessLog {
		entry.QueryParams = cloneStringMap(entry.QueryParams)
		out = append(out, entry)
	}
	return out
}
