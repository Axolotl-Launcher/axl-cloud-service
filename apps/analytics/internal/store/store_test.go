// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"math"
	"os"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
)

func utcTime(day string, hour int) time.Time {
	base, err := time.Parse("2006-01-02", day)
	if err != nil {
		panic(err)
	}
	return base.UTC().Add(time.Duration(hour) * time.Hour)
}

func utcDay(day string) time.Time {
	base, err := time.Parse("2006-01-02", day)
	if err != nil {
		panic(err)
	}
	return base.UTC()
}

func intPtr(v int) *int { return &v }

func floatPtr(v float64) *float64 { return &v }

func contractEvents() []domain.Event {
	check := func(day string, hour int, outcome, version, channel, source, uaClass, ipHash string, latency *float64, bytes int64, inconsistent bool, errorCode string, requestID string) domain.Event {
		return domain.Event{
			OccurredAt:           utcTime(day, hour),
			Service:              "updates",
			RouteClass:           domain.RouteUpdateCheck,
			Outcome:              outcome,
			Status:               intPtr(200),
			LatencyMS:            latency,
			Bytes:                bytes,
			Source:               source,
			LauncherVersion:      version,
			Channel:              channel,
			Platform:             "windows",
			Arch:                 "x64",
			PackageKind:          "installer",
			UserAgent:            "AxolotlLauncher/1.9.4",
			ClientIP:             "203.0.113.10",
			UserAgentClass:       uaClass,
			IPHashDaily:          ipHash,
			InstallIDHash:        "install-hash-a",
			Inconsistent:         inconsistent,
			InconsistencyReasons: []string{},
			RequestID:            requestID,
			ErrorCode:            errorCode,
		}
	}
	e1 := check("2027-01-01", 10, "ok", "1.9.4", "stable", "auto", "launcher", "ip1", floatPtr(100), 1000, false, "", "r1")
	e2 := check("2027-01-01", 11, "error", "1.9.4", "stable", "auto", "launcher", "ip1", floatPtr(300), 0, true, "E1", "r2")
	e2.InconsistencyReasons = []string{"missing_check_fields"}

	e3 := domain.Event{
		OccurredAt: utcTime("2027-01-01", 12), Service: "assets", RouteClass: domain.RouteDownloadResolve,
		Outcome: "ok", LatencyMS: floatPtr(50), Bytes: 200, Source: "website", LauncherVersion: "1.9.4",
		Channel: "stable", Platform: "windows", Arch: "x64", PackageKind: "archive", UserAgent: "Mozilla/5.0",
		UserAgentClass: "browser", IPHashDaily: "ip2", InstallIDHash: "install-hash-b", InconsistencyReasons: []string{}, RequestID: "r3",
	}
	e4 := domain.Event{
		OccurredAt: utcTime("2027-01-01", 13), Service: "security", RouteClass: domain.RouteSecurityFetch,
		Outcome: "not_modified", Bytes: 0, Source: "auto", LauncherVersion: "1.9.4", Channel: "stable",
		Platform: "windows", Arch: "x64", PackageKind: "advisory", UserAgent: "curl/8.5.0",
		UserAgentClass: "curl", IPHashDaily: "ip2", InconsistencyReasons: []string{}, RequestID: "r4",
	}
	e5 := check("2027-01-02", 9, "ok", "1.8.0", "beta", "manual", "launcher", "ip1", floatPtr(200), 500, false, "", "r5")
	e5.Platform = "linux"
	e5.Arch = "arm64"
	e5.PackageKind = "deb"
	e6 := check("2027-01-02", 10, "ok", "1.9.4", "stable", "auto", "launcher", "ip3", floatPtr(400), 1000, false, "", "r6")
	e7 := domain.Event{
		OccurredAt: utcTime("2027-01-02", 11), Service: "assets", RouteClass: domain.RouteDownloadFetch,
		Outcome: "ok", Bytes: 2000, Source: "mirror", LauncherVersion: "1.9.4", Channel: "stable",
		Platform: "windows", Arch: "x64", PackageKind: "archive", UserAgent: "Go-http-client/1.1",
		UserAgentClass: "go-http-client", IPHashDaily: "ip2", InconsistencyReasons: []string{}, RequestID: "r7",
	}
	e8 := check("2027-01-02", 12, "error", "1.9.4", "stable", "auto", "launcher", "", floatPtr(150), 0, false, "", "r8")
	e8.ClientIP = ""
	e9 := domain.Event{
		OccurredAt: utcTime("2027-01-03", 8), Service: "news", RouteClass: domain.RouteNewsFetch,
		Outcome: "ok", Bytes: 300, Source: "auto", UserAgentClass: "curl", IPHashDaily: "ip1",
		InconsistencyReasons: []string{}, RequestID: "r9",
	}
	return []domain.Event{e1, e2, e3, e4, e5, e6, e7, e8, e9}
}

func approx(t *testing.T, got, want float64, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Errorf("got %v, want %v (tolerance %v)", got, want, tolerance)
	}
}

func TestMemoryStoreIngestAndRollups(t *testing.T) {
	ctx := context.Background()
	clock := utcTime("2027-01-05", 12)
	s := NewMemoryStoreWithClock(func() time.Time { return clock })
	if err := s.IngestEvents(ctx, contractEvents()); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}

	events := s.Events()
	if len(events) != 9 {
		t.Fatalf("stored events = %d, want 9", len(events))
	}
	for i, ev := range events {
		if ev.ID != int64(i+1) {
			t.Errorf("event %d ID = %d", i, ev.ID)
		}
		if !ev.IngestedAt.Equal(clock) {
			t.Errorf("event %d IngestedAt = %v, want %v", i, ev.IngestedAt, clock)
		}
		if ev.InstallIDHash == "" && ev.RouteClass != domain.RouteSecurityFetch && ev.RouteClass != domain.RouteNewsFetch && ev.RouteClass != domain.RouteDownloadFetch {
			t.Errorf("event %d lost install hash: %+v", i, ev)
		}
	}

	rows, err := s.RouteClassAggregates(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02")})
	if err != nil {
		t.Fatalf("RouteClassAggregates: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("route rows = %d, want 4: %+v", len(rows), rows)
	}
	byClass := make(map[string]OverviewRow)
	for _, row := range rows {
		byClass[row.RouteClass] = row
	}
	wantCheck := OverviewRow{RouteClass: domain.RouteUpdateCheck, Requests: 5, Failures: 2, Bytes: 2500, InconsistentRequests: 1}
	if byClass[domain.RouteUpdateCheck] != wantCheck {
		t.Errorf("update_check aggregate = %+v, want %+v", byClass[domain.RouteUpdateCheck], wantCheck)
	}
	if byClass[domain.RouteDownloadResolve].Requests != 1 || byClass[domain.RouteDownloadResolve].Bytes != 200 {
		t.Errorf("download_resolve aggregate = %+v", byClass[domain.RouteDownloadResolve])
	}
	if byClass[domain.RouteDownloadFetch].Requests != 1 || byClass[domain.RouteDownloadFetch].Bytes != 2000 {
		t.Errorf("download_fetch aggregate = %+v", byClass[domain.RouteDownloadFetch])
	}
	if byClass[domain.RouteSecurityFetch].Requests != 1 || byClass[domain.RouteSecurityFetch].Failures != 0 {
		t.Errorf("security_fetch aggregate = %+v", byClass[domain.RouteSecurityFetch])
	}
	filtered, err := s.RouteClassAggregates(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02"), RouteClass: domain.RouteUpdateCheck})
	if err != nil || len(filtered) != 1 || filtered[0].Requests != 5 {
		t.Errorf("filtered aggregate = %+v, err = %v", filtered, err)
	}

	latencies, err := s.LatencyPercentiles(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02")})
	if err != nil {
		t.Fatalf("LatencyPercentiles: %v", err)
	}
	check, ok := latencies[domain.RouteUpdateCheck]
	if !ok {
		t.Fatalf("missing update_check latency summary: %+v", latencies)
	}
	approx(t, check.P50MS, 200, 1e-9)
	approx(t, check.P95MS, 380, 1e-9)
	approx(t, latencies[domain.RouteDownloadResolve].P50MS, 50, 1e-9)
	approx(t, latencies[domain.RouteDownloadResolve].P95MS, 50, 1e-9)
	if _, ok := latencies[domain.RouteSecurityFetch]; ok {
		t.Errorf("security_fetch has no latency samples and must be absent")
	}

	// Rollup row counts: 9 unique keys (distinct day/version/channel/etc.).
	if got := len(s.Rollups()); got < 8 {
		t.Errorf("rollup rows = %d, want >= 8", got)
	}
	egress := s.EgressRows()
	if len(egress) != 7 {
		t.Errorf("egress rows = %d, want 7: %+v", len(egress), egress)
	}
}

func TestMemoryStoreBreakdownAndFailures(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	if err := s.IngestEvents(ctx, contractEvents()); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	rq := RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02")}

	platform, err := s.Breakdown(ctx, BreakdownQuery{RangeQuery: rq, Dimension: "platform"})
	if err != nil {
		t.Fatalf("Breakdown platform: %v", err)
	}
	if len(platform) != 2 || platform[0].Value != "windows" || platform[0].Requests != 7 || platform[1].Value != "linux" || platform[1].Requests != 1 {
		t.Errorf("platform breakdown = %+v", platform)
	}
	source, err := s.Breakdown(ctx, BreakdownQuery{RangeQuery: rq, Dimension: "source"})
	if err != nil {
		t.Fatalf("Breakdown source: %v", err)
	}
	if len(source) != 4 {
		t.Errorf("source items = %+v", source)
	}
	if source[0].Value != "auto" || source[0].Requests != 5 {
		t.Errorf("top source = %+v, want auto=5", source[0])
	}
	ua, err := s.Breakdown(ctx, BreakdownQuery{RangeQuery: rq, Dimension: "user_agent_class"})
	if err != nil {
		t.Fatalf("Breakdown user_agent_class: %v", err)
	}
	if len(ua) == 0 || ua[0].Value != "launcher" {
		t.Errorf("ua breakdown = %+v", ua)
	}
	if _, err := s.Breakdown(ctx, BreakdownQuery{RangeQuery: rq, Dimension: "nope"}); err == nil {
		t.Errorf("unknown dimension should error")
	}

	failures, err := s.FailureCounts(ctx, rq)
	if err != nil {
		t.Fatalf("FailureCounts: %v", err)
	}
	if len(failures) != 2 {
		t.Fatalf("failures = %+v", failures)
	}
	for _, f := range failures {
		if f.RouteClass != domain.RouteUpdateCheck || f.Count != 1 {
			t.Errorf("unexpected failure row: %+v", f)
		}
	}
	codes := map[string]bool{}
	for _, f := range failures {
		codes[f.Code] = true
	}
	if !codes["E1"] || !codes["error"] {
		t.Errorf("failure codes = %+v, want E1 and error fallback", codes)
	}
	filtered, err := s.FailureCounts(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02"), RouteClass: domain.RouteNewsFetch})
	if err != nil || len(filtered) != 0 {
		t.Errorf("filtered failures = %+v, err = %v", filtered, err)
	}
}

func TestMemoryStoreActiveAndEgress(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	if err := s.IngestEvents(ctx, contractEvents()); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	active, err := s.ActiveDaily(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-03")})
	if err != nil {
		t.Fatalf("ActiveDaily: %v", err)
	}
	if len(active) != 3 {
		t.Fatalf("active days = %d, want 3", len(active))
	}
	want := []ActiveRow{
		{Date: "2027-01-01", DistinctEgressIPs: 2, CheckRequests: 2, DownloadRequests: 1, SecurityRequests: 1},
		{Date: "2027-01-02", DistinctEgressIPs: 3, CheckRequests: 3, DownloadRequests: 1, SecurityRequests: 0},
		{Date: "2027-01-03", DistinctEgressIPs: 1, CheckRequests: 0, DownloadRequests: 0, SecurityRequests: 0},
	}
	for i := range want {
		if active[i] != want[i] {
			t.Errorf("active[%d] = %+v, want %+v", i, active[i], want[i])
		}
	}
	// A day with no data inside the range still yields a zero row.
	extended, err := s.ActiveDaily(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-04")})
	if err != nil || len(extended) != 4 || extended[3].Date != "2027-01-04" || extended[3] != (ActiveRow{Date: "2027-01-04"}) {
		t.Errorf("extended active = %+v, err = %v", extended, err)
	}

	checks, err := s.DistinctEgressByDay(ctx, utcDay("2027-01-01"), utcDay("2027-01-02"), domain.RouteUpdateCheck)
	if err != nil {
		t.Fatalf("DistinctEgressByDay: %v", err)
	}
	if len(checks) != 2 || checks["2027-01-01"] != 1 || checks["2027-01-02"] != 2 {
		t.Errorf("update_check distinct egress = %+v", checks)
	}
	all, err := s.DistinctEgressByDay(ctx, utcDay("2027-01-01"), utcDay("2027-01-02"), "")
	if err != nil || all["2027-01-01"] != 2 || all["2027-01-02"] != 3 {
		t.Errorf("all distinct egress = %+v, err = %v", all, err)
	}
}

func TestMemoryStoreRawQueryPaginationAndAudit(t *testing.T) {
	ctx := context.Background()
	clock := utcTime("2027-01-05", 12)
	s := NewMemoryStoreWithClock(func() time.Time { return clock })
	events := contractEvents()
	// Two events with identical timestamps exercise the id tie-breaker.
	events[1].OccurredAt = events[0].OccurredAt
	if err := s.IngestEvents(ctx, events); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	window := RawQuery{From: utcDay("2027-01-01"), To: utcDay("2027-01-03"), Limit: 3}
	audit := RawAccessLogEntry{Actor: "alice", RequestID: "req-raw-1", QueryParams: map[string]string{"limit": "3"}}
	page1, err := s.QueryRawEvents(ctx, window, audit)
	if err != nil {
		t.Fatalf("QueryRawEvents page1: %v", err)
	}
	if len(page1) != 4 {
		t.Fatalf("page1 len = %d, want limit+1 = 4", len(page1))
	}
	// Newest first: r8 (Jan 2 12:00), r7, r6, r5.
	if page1[0].RequestID != "r8" || page1[1].RequestID != "r7" || page1[2].RequestID != "r6" || page1[3].RequestID != "r5" {
		t.Errorf("page1 order = %s,%s,%s,%s", page1[0].RequestID, page1[1].RequestID, page1[2].RequestID, page1[3].RequestID)
	}
	page1 = page1[:3]
	last := page1[len(page1)-1]
	cursor := &RawCursor{OccurredAt: last.OccurredAt, ID: last.ID}

	q2 := window
	q2.Before = cursor
	page2, err := s.QueryRawEvents(ctx, q2, audit)
	if err != nil {
		t.Fatalf("QueryRawEvents page2: %v", err)
	}
	if len(page2) != 4 {
		t.Fatalf("page2 len = %d, want 4 (limit+1)", len(page2))
	}
	// r2 and r1 share the same timestamp; r2 has the higher id and comes first.
	if page2[0].RequestID != "r5" || page2[1].RequestID != "r4" || page2[2].RequestID != "r3" || page2[3].RequestID != "r2" {
		t.Errorf("unexpected page2 order: %+v", page2)
	}

	// Cursor tie-breaker: equal occurred_at returns the lower id next.
	r2Cursor := &RawCursor{OccurredAt: events[1].OccurredAt, ID: 2}
	tieQuery := RawQuery{From: utcDay("2027-01-01"), To: utcDay("2027-01-02"), Limit: 10, Before: r2Cursor}
	tie, err := s.QueryRawEvents(ctx, tieQuery, audit)
	if err != nil {
		t.Fatalf("tie query: %v", err)
	}
	if len(tie) != 1 || tie[0].RequestID != "r1" {
		t.Errorf("tie cursor result = %+v, want r1 only", tie)
	}

	// Route filter and raw retention visibility.
	filtered, err := s.QueryRawEvents(ctx, RawQuery{From: utcDay("2027-01-01"), To: utcDay("2027-01-03"), RouteClass: domain.RouteUpdateCheck, Limit: 100}, audit)
	if err != nil {
		t.Fatalf("filtered query: %v", err)
	}
	if len(filtered) != 5 {
		t.Errorf("filtered events = %d, want 5", len(filtered))
	}

	logs := s.AccessLogEntries()
	if len(logs) != 4 {
		t.Fatalf("audit rows = %d, want 4", len(logs))
	}
	entry := logs[0]
	if entry.ID != 1 || entry.Actor != "alice" || entry.RequestID != "req-raw-1" || entry.QueryParams["limit"] != "3" || !entry.OccurredAt.Equal(clock) {
		t.Errorf("audit entry = %+v", entry)
	}
}

func TestMemoryStorePruneKeepsRollupsAndEgress(t *testing.T) {
	ctx := context.Background()
	clock := utcTime("2027-01-20", 12)
	s := NewMemoryStoreWithClock(func() time.Time { return clock })
	if err := s.IngestEvents(ctx, contractEvents()); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	// Audit row produced now, plus a stale audit row inserted later via prune check.
	if _, err := s.QueryRawEvents(ctx, RawQuery{From: utcDay("2027-01-01"), To: utcDay("2027-01-04"), Limit: 5}, RawAccessLogEntry{Actor: "admin", RequestID: "req-a"}); err != nil {
		t.Fatalf("QueryRawEvents: %v", err)
	}

	rawCutoff := utcDay("2027-01-02") // deletes all Jan 1 events (id 1-4)
	accessCutoff := utcTime("2027-01-21", 12)
	result, err := s.Prune(ctx, rawCutoff, accessCutoff, rawCutoff)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if result.EventsDeleted != 4 || result.AccessLogDeleted != 1 {
		t.Errorf("prune result = %+v, want 4 events and 1 access log", result)
	}
	remaining := s.Events()
	if len(remaining) != 5 {
		t.Fatalf("remaining events = %d, want 5", len(remaining))
	}
	for _, ev := range remaining {
		if ev.OccurredAt.Before(rawCutoff) {
			t.Errorf("old event survived prune: %+v", ev)
		}
	}
	// An event exactly at the cutoff is retained: all remaining are >= cutoff, and Jan 2 09:00 is first.
	if remaining[0].OccurredAt.Before(rawCutoff) {
		t.Errorf("first remaining event before cutoff")
	}

	// Rollups and egress rows are untouched.
	rows, err := s.RouteClassAggregates(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02")})
	if err != nil {
		t.Fatalf("RouteClassAggregates after prune: %v", err)
	}
	foundCheck := false
	for _, row := range rows {
		if row.RouteClass == domain.RouteUpdateCheck {
			foundCheck = true
			if row.Requests != 5 || row.Failures != 2 || row.Bytes != 2500 || row.InconsistentRequests != 1 {
				t.Errorf("update_check rollups changed after prune: %+v", row)
			}
		}
	}
	if !foundCheck {
		t.Errorf("update_check rollups missing after prune")
	}
	if len(s.EgressRows()) != 7 {
		t.Errorf("egress rows changed after prune: %+v", s.EgressRows())
	}
	if len(s.AccessLogEntries()) != 0 {
		t.Errorf("stale access log rows survived prune")
	}

	// Deleting all raw events in the window leaves rollups but no latencies.
	if _, err := s.Prune(ctx, utcDay("2027-01-04"), accessCutoff, utcDay("2027-01-04")); err != nil {
		t.Fatalf("Prune all: %v", err)
	}
	latencies, err := s.LatencyPercentiles(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-03")})
	if err != nil {
		t.Fatalf("LatencyPercentiles after prune: %v", err)
	}
	if len(latencies) != 0 {
		t.Errorf("latencies should be empty after raw retention: %+v", latencies)
	}
	raw, err := s.QueryRawEvents(ctx, RawQuery{From: utcDay("2027-01-01"), To: utcDay("2027-01-04"), Limit: 10}, RawAccessLogEntry{Actor: "admin", RequestID: "req-b"})
	if err != nil || len(raw) != 0 {
		t.Errorf("raw events should be gone, got %d err=%v", len(raw), err)
	}
}

func TestPercentile(t *testing.T) {
	values := []float64{100, 150, 200, 300, 400}
	approx(t, Percentile(values, 0.5), 200, 1e-9)
	approx(t, Percentile(values, 0.95), 380, 1e-9)
	approx(t, Percentile([]float64{42}, 0.5), 42, 1e-9)
	if got := Percentile(nil, 0.5); got != 0 {
		t.Errorf("Percentile(nil) = %v", got)
	}
}

func TestMemoryTraffic(t *testing.T) {
	testTraffic(t, NewMemoryStore())
}

func testTraffic(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	start := utcDay("2027-02-01")
	next := start.Add(5 * time.Minute)
	end := next.Add(5 * time.Minute)
	if err := s.IngestEvents(ctx, []domain.Event{
		{OccurredAt: start, IPHashDaily: "first", RouteClass: domain.RouteUpdateCheck},
		{OccurredAt: next, IPHashDaily: "first"},
		{OccurredAt: end, IPHashDaily: "excluded"},
	}); err != nil {
		t.Fatal(err)
	}
	// A delayed batch can add a new IP and another request from a counted IP.
	if err := s.IngestEvents(ctx, []domain.Event{
		{OccurredAt: next.Add(-time.Microsecond), IPHashDaily: "first", RouteClass: domain.RouteDownloadFetch},
		{OccurredAt: start, IPHashDaily: "second"},
		{OccurredAt: start},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Traffic(ctx, start, end)
	if err != nil || len(got) != 2 ||
		got[start] != (TrafficCounts{DistinctEgressIPs: 2, Requests: 4}) ||
		got[next] != (TrafficCounts{DistinctEgressIPs: 1, Requests: 1}) {
		t.Fatalf("traffic = %v, err = %v", got, err)
	}
	if _, err := s.Prune(ctx, end, end, next); err != nil {
		t.Fatal(err)
	}
	after, err := s.Traffic(ctx, start, end)
	if err != nil || len(after) != 1 || after[next] != got[next] {
		t.Fatalf("traffic after independent pruning = %v, err = %v", after, err)
	}
}

func TestPostgresStoreIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Migrations are idempotent.
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	pg, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	defer pg.Close()
	if _, err := pg.pool.Exec(ctx, `TRUNCATE analytics.events, analytics.daily_rollups, analytics.daily_failure_rollups, analytics.daily_egress_ips, analytics.traffic_5m, analytics.raw_access_log RESTART IDENTITY`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if err := pg.IngestEvents(ctx, contractEvents()); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}

	rq := RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-02")}
	rows, err := pg.RouteClassAggregates(ctx, rq)
	if err != nil {
		t.Fatalf("RouteClassAggregates: %v", err)
	}
	byClass := make(map[string]OverviewRow)
	for _, row := range rows {
		byClass[row.RouteClass] = row
	}
	if got := byClass[domain.RouteUpdateCheck]; got.Requests != 5 || got.Failures != 2 || got.Bytes != 2500 || got.InconsistentRequests != 1 {
		t.Errorf("update_check aggregate = %+v", got)
	}
	latencies, err := pg.LatencyPercentiles(ctx, rq)
	if err != nil {
		t.Fatalf("LatencyPercentiles: %v", err)
	}
	approx(t, latencies[domain.RouteUpdateCheck].P50MS, 200, 1e-6)
	approx(t, latencies[domain.RouteUpdateCheck].P95MS, 380, 1e-6)

	platform, err := pg.Breakdown(ctx, BreakdownQuery{RangeQuery: rq, Dimension: "platform"})
	if err != nil {
		t.Fatalf("Breakdown: %v", err)
	}
	if len(platform) != 2 || platform[0].Value != "windows" || platform[0].Requests != 7 || platform[1].Value != "linux" || platform[1].Requests != 1 {
		t.Errorf("platform breakdown = %+v", platform)
	}
	failures, err := pg.FailureCounts(ctx, rq)
	if err != nil || len(failures) != 2 {
		t.Errorf("failures = %+v err=%v", failures, err)
	}
	active, err := pg.ActiveDaily(ctx, RangeQuery{FromDay: utcDay("2027-01-01"), ToDay: utcDay("2027-01-03")})
	if err != nil {
		t.Fatalf("ActiveDaily: %v", err)
	}
	wantActive := []ActiveRow{
		{Date: "2027-01-01", DistinctEgressIPs: 2, CheckRequests: 2, DownloadRequests: 1, SecurityRequests: 1},
		{Date: "2027-01-02", DistinctEgressIPs: 3, CheckRequests: 3, DownloadRequests: 1, SecurityRequests: 0},
		{Date: "2027-01-03", DistinctEgressIPs: 1, CheckRequests: 0, DownloadRequests: 0, SecurityRequests: 0},
	}
	for i := range wantActive {
		if active[i] != wantActive[i] {
			t.Errorf("active[%d] = %+v, want %+v", i, active[i], wantActive[i])
		}
	}
	checks, err := pg.DistinctEgressByDay(ctx, utcDay("2027-01-01"), utcDay("2027-01-02"), domain.RouteUpdateCheck)
	if err != nil || checks["2027-01-01"] != 1 || checks["2027-01-02"] != 2 {
		t.Errorf("distinct egress = %+v err=%v", checks, err)
	}

	// Raw query, cursor pagination and audit logging.
	q := RawQuery{From: utcDay("2027-01-02"), To: utcDay("2027-01-03"), Limit: 2}
	page1, err := pg.QueryRawEvents(ctx, q, RawAccessLogEntry{Actor: "dba", RequestID: "req-pg-1", QueryParams: map[string]string{"limit": "2"}})
	if err != nil {
		t.Fatalf("QueryRawEvents: %v", err)
	}
	if len(page1) != 3 || page1[0].RequestID != "r8" || page1[1].RequestID != "r7" || page1[2].RequestID != "r6" {
		t.Fatalf("raw page1 = %+v", page1)
	}
	q.Before = &RawCursor{OccurredAt: page1[1].OccurredAt, ID: page1[1].ID}
	page2, err := pg.QueryRawEvents(ctx, q, RawAccessLogEntry{Actor: "dba", RequestID: "req-pg-2"})
	if err != nil {
		t.Fatalf("QueryRawEvents page2: %v", err)
	}
	if len(page2) != 2 || page2[0].RequestID != "r6" || page2[1].RequestID != "r5" {
		t.Fatalf("raw page2 = %+v", page2)
	}
	var auditCount int
	if err := pg.pool.QueryRow(ctx, `SELECT COUNT(*) FROM analytics.raw_access_log`).Scan(&auditCount); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount != 2 {
		t.Errorf("audit rows = %d, want 2", auditCount)
	}

	// Retention: raw events pruned, rollups/egress kept, latency unavailable.
	pruned, err := pg.Prune(ctx, utcDay("2027-01-04"), time.Now().UTC().Add(24*time.Hour), utcDay("2027-01-04"))
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if pruned.EventsDeleted != 9 {
		t.Errorf("events deleted = %d, want 9", pruned.EventsDeleted)
	}
	after, err := pg.RouteClassAggregates(ctx, rq)
	if err != nil || len(after) != 4 {
		t.Errorf("rollups after prune = %+v err=%v", after, err)
	}
	latencies, err = pg.LatencyPercentiles(ctx, rq)
	if err != nil || len(latencies) != 0 {
		t.Errorf("latencies after prune = %+v err=%v", latencies, err)
	}
	raw, err := pg.QueryRawEvents(ctx, RawQuery{From: utcDay("2027-01-01"), To: utcDay("2027-01-04"), Limit: 10}, RawAccessLogEntry{Actor: "dba", RequestID: "req-pg-3"})
	if err != nil || len(raw) != 0 {
		t.Errorf("raw after prune = %d err=%v", len(raw), err)
	}
	testTraffic(t, pg)
}
