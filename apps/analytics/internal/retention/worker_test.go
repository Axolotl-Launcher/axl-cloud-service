// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package retention

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
)

func retentionEvent(at time.Time, ipHash, route string) domain.Event {
	return domain.Event{
		OccurredAt:           at,
		Service:              "updates",
		RouteClass:           route,
		Outcome:              "ok",
		Bytes:                10,
		Source:               "auto",
		UserAgentClass:       "launcher",
		IPHashDaily:          ipHash,
		InconsistencyReasons: []string{},
		RequestID:            "req",
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestTrafficUsesFourteenDaysRegardlessOfRawRetention(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2027, 1, 20, 12, 3, 0, 0, time.UTC)
	boundary := time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)
	st := store.NewMemoryStoreWithClock(func() time.Time { return now })
	if err := st.IngestEvents(ctx, []domain.Event{
		retentionEvent(boundary.Add(-time.Second), "expired", domain.RouteUpdateCheck),
		retentionEvent(boundary, "kept", domain.RouteUpdateCheck),
	}); err != nil {
		t.Fatal(err)
	}
	worker := New(st, 1, time.Hour, discardLogger(), WithClock(func() time.Time { return now }))
	result, err := worker.RunRetention(ctx)
	if err != nil || result.EventsDeleted != 2 || result.TrafficDeleted != 1 || len(st.EgressRows()) != 2 {
		t.Fatalf("prune = %+v, err = %v", result, err)
	}
	rows, err := st.Traffic(ctx, boundary.Add(-time.Hour), now)
	if err != nil || len(rows) != 1 || rows[boundary].Requests != 1 {
		t.Fatalf("retained traffic = %v, err = %v", rows, err)
	}
}

func TestRunRetentionDeletesOnlyOldRawEventsAndAudit(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	st := store.NewMemoryStoreWithClock(func() time.Time { return now })
	events := []domain.Event{
		retentionEvent(now.Add(-14*24*time.Hour-time.Second), "ip-old", domain.RouteUpdateCheck), // deleted
		retentionEvent(now.Add(-14*24*time.Hour), "ip-boundary", domain.RouteUpdateCheck),        // exactly at cutoff: kept
		retentionEvent(now.Add(-10*24*time.Hour), "ip-mid", domain.RouteDownloadResolve),         // kept
		retentionEvent(now.Add(-time.Hour), "ip-fresh", domain.RouteUpdateCheck),                 // kept
	}
	if err := st.IngestEvents(ctx, events); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	if _, err := st.QueryRawEvents(ctx, store.RawQuery{
		From: now.Add(-24 * time.Hour), To: now.Add(time.Hour), Limit: 10,
	}, store.RawAccessLogEntry{Actor: "admin", RequestID: "req-audit"}); err != nil {
		t.Fatalf("QueryRawEvents: %v", err)
	}
	if len(st.AccessLogEntries()) != 1 {
		t.Fatalf("expected one audit row before retention")
	}

	worker := New(st, 14, time.Hour, discardLogger(), WithClock(func() time.Time { return now }))
	result, err := worker.RunRetention(ctx)
	if err != nil {
		t.Fatalf("RunRetention: %v", err)
	}
	if result.EventsDeleted != 1 || result.AccessLogDeleted != 0 {
		t.Errorf("result = %+v, want 1 event deleted and 0 access log", result)
	}
	remaining := st.Events()
	if len(remaining) != 3 {
		t.Fatalf("remaining events = %d, want 3", len(remaining))
	}
	for _, ev := range remaining {
		if ev.OccurredAt.Before(now.Add(-14 * 24 * time.Hour)) {
			t.Errorf("expired event survived: %+v", ev)
		}
	}
	// Rollups and egress rows for the deleted day are kept.
	rows, err := st.RouteClassAggregates(ctx, store.RangeQuery{
		FromDay: now.Add(-14 * 24 * time.Hour).Add(-24 * time.Hour),
		ToDay:   now,
	})
	if err != nil {
		t.Fatalf("RouteClassAggregates: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rollups after retention = %+v, want update_check and download_resolve", rows)
	}
	for _, row := range rows {
		if row.RouteClass == domain.RouteUpdateCheck && row.Requests != 3 {
			t.Errorf("update_check rollup requests = %d, want 3", row.Requests)
		}
	}
	if len(st.EgressRows()) != 4 {
		t.Errorf("egress rows = %d, want 4", len(st.EgressRows()))
	}

	// Advance 100 days: remaining raw events and the audit row are now stale.
	now = now.Add(100 * 24 * time.Hour)
	result, err = worker.RunRetention(ctx)
	if err != nil {
		t.Fatalf("second RunRetention: %v", err)
	}
	if result.EventsDeleted != 3 || result.AccessLogDeleted != 1 {
		t.Errorf("second result = %+v, want 3 events and 1 audit row", result)
	}
	if len(st.Events()) != 0 {
		t.Errorf("expected no raw events left")
	}
	if len(st.AccessLogEntries()) != 0 {
		t.Errorf("expected audit row to be pruned after 90 days")
	}
	if len(st.Rollups()) == 0 || len(st.EgressRows()) != 4 {
		t.Errorf("rollups/egress must be kept forever")
	}
}

func TestRunExecutesImmediatelyAndStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	st := store.NewMemoryStoreWithClock(func() time.Time { return now })
	if err := st.IngestEvents(ctx, []domain.Event{
		retentionEvent(now.Add(-30*24*time.Hour), "ip-old", domain.RouteOther),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	worker := New(st, 14, time.Hour, discardLogger(), WithClock(func() time.Time { return now }))
	done := make(chan struct{})
	go func() {
		worker.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(st.Events()) != 0 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("worker did not prune on start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("worker did not stop after context cancellation")
	}
}
