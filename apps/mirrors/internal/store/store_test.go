// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
)

var storeTestNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func runStoreBehaviorTests(t *testing.T, st Store, token string) {
	t.Helper()
	ctx := context.Background()
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	tokenHash := domain.HashToken(token)
	base := domain.Mirror{
		ID:            "mir_test_" + tokenHash[:8],
		Name:          "Test Mirror",
		PublicBaseURL: "https://mirror.example/axolotl",
		Regions:       []string{"CN"},
		ASNs:          []int64{4134},
		ISPs:          []string{"Chinanet"},
		Weight:        100,
		Enabled:       true,
		TokenHash:     tokenHash,
		Kind:          domain.KindManaged,
		CreatedAt:     storeTestNow,
		UpdatedAt:     storeTestNow,
		Revision:      1,
	}
	auditCreate := domain.AuditEntry{
		Actor:     "alice",
		Action:    "create_mirror",
		After:     json.RawMessage(`{"revision":1}`),
		CreatedAt: storeTestNow,
	}
	created, err := st.CreateMirror(ctx, base, auditCreate)
	if err != nil {
		t.Fatalf("CreateMirror: %v", err)
	}
	if created.ID != base.ID || created.Revision != 1 || !created.CreatedAt.Equal(storeTestNow) {
		t.Fatalf("unexpected created mirror: %+v", created)
	}
	if _, err := st.CreateMirror(ctx, base, domain.AuditEntry{}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists for duplicate create, got %v", err)
	}

	got, err := st.GetMirror(ctx, base.ID)
	if err != nil || got.Name != "Test Mirror" || len(got.Regions) != 1 || got.Regions[0] != "CN" || got.ASNs[0] != 4134 || got.ISPs[0] != "Chinanet" {
		t.Fatalf("GetMirror: %+v err=%v", got, err)
	}
	byHash, err := st.GetMirrorByTokenHash(ctx, tokenHash)
	if err != nil || byHash.ID != base.ID {
		t.Fatalf("GetMirrorByTokenHash: %+v err=%v", byHash, err)
	}
	if _, err := st.GetMirrorByTokenHash(ctx, domain.HashToken("unknown-"+token)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown token hash, got %v", err)
	}
	if _, err := st.GetMirror(ctx, "mir_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	list, err := st.ListMirrors(ctx)
	if err != nil {
		t.Fatalf("ListMirrors: %v", err)
	}
	found := false
	for _, m := range list {
		if m.ID == base.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("created mirror not returned by ListMirrors")
	}

	// Update with optimistic concurrency.
	patchTime := storeTestNow.Add(time.Minute)
	regions := []string{"US", "CA"}
	asns := []int64{701}
	isps := []string{"Verizon"}
	weight := 500
	enabled := false
	kind := domain.KindStatic
	name := "Renamed"
	baseURL := "https://mirror2.example/base"
	auditUpdate := domain.AuditEntry{
		Actor:     "bob",
		Action:    "update_mirror",
		Before:    json.RawMessage(`{"revision":1}`),
		After:     json.RawMessage(`{"revision":2}`),
		CreatedAt: patchTime,
	}
	updated, err := st.UpdateMirror(ctx, base.ID, intPtr(1), domain.MirrorPatch{
		Name:          &name,
		PublicBaseURL: &baseURL,
		Regions:       &regions,
		ASNs:          &asns,
		ISPs:          &isps,
		Weight:        &weight,
		Enabled:       &enabled,
		Kind:          &kind,
	}, auditUpdate, patchTime)
	if err != nil {
		t.Fatalf("UpdateMirror: %v", err)
	}
	if updated.Name != "Renamed" || updated.PublicBaseURL != baseURL || updated.Weight != 500 || updated.Enabled ||
		updated.Kind != domain.KindStatic || updated.Revision != 2 || !updated.UpdatedAt.Equal(patchTime) {
		t.Fatalf("unexpected updated mirror: %+v", updated)
	}
	if len(updated.Regions) != 2 || updated.Regions[0] != "US" || updated.ASNs[0] != 701 || len(updated.ISPs) != 1 {
		t.Fatalf("patch slices not applied: %+v", updated)
	}
	var conflict *RevisionConflict
	if _, err := st.UpdateMirror(ctx, base.ID, intPtr(1), domain.MirrorPatch{Name: &name}, domain.AuditEntry{}, patchTime); !errors.As(err, &conflict) {
		t.Fatalf("expected RevisionConflict, got %v", err)
	} else if conflict.Current != 2 {
		t.Fatalf("conflict current=%d, want 2", conflict.Current)
	}
	if _, err := st.UpdateMirror(ctx, "mir_missing", nil, domain.MirrorPatch{Name: &name}, domain.AuditEntry{}, patchTime); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound updating missing mirror, got %v", err)
	}

	// Heartbeat telemetry.
	seenAt := storeTestNow.Add(2 * time.Minute)
	capacity := int64(1000)
	used := int64(400)
	hb, err := st.RecordHeartbeat(ctx, base.ID, seenAt, "0.1.0", &capacity, &used)
	if err != nil {
		t.Fatalf("RecordHeartbeat: %v", err)
	}
	if hb.LastSeenAt == nil || !hb.LastSeenAt.Equal(seenAt) || hb.AgentVersion == nil || *hb.AgentVersion != "0.1.0" ||
		hb.CapacityBytes == nil || *hb.CapacityBytes != 1000 || hb.UsedBytes == nil || *hb.UsedBytes != 400 {
		t.Fatalf("unexpected heartbeat result: %+v", hb)
	}
	hb2, err := st.RecordHeartbeat(ctx, base.ID, seenAt.Add(time.Minute), "0.2.0", nil, nil)
	if err != nil {
		t.Fatalf("RecordHeartbeat without capacity: %v", err)
	}
	if hb2.AgentVersion == nil || *hb2.AgentVersion != "0.2.0" || hb2.CapacityBytes == nil || *hb2.CapacityBytes != 1000 || hb2.UsedBytes == nil || *hb2.UsedBytes != 400 {
		t.Fatalf("capacity fields must persist when omitted: %+v", hb2)
	}
	if _, err := st.RecordHeartbeat(ctx, "mir_missing", seenAt, "0.1.0", nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound heartbeat, got %v", err)
	}
	if err := st.TouchMirrorSeen(ctx, base.ID, seenAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("TouchMirrorSeen: %v", err)
	}
	if err := st.TouchMirrorSeen(ctx, "mir_missing", seenAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound TouchMirrorSeen, got %v", err)
	}

	// Artifact reports and states.
	reportAt := storeTestNow.Add(10 * time.Minute)
	reports := []domain.ArtifactReport{
		{ArtifactID: "art-a", State: domain.StateAvailable, Version: "1.9.4", Filename: "a.exe"},
		{ArtifactID: "art-b", State: domain.StatePending, Version: "1.9.4", Filename: "b.exe"},
		{ArtifactID: "art-c", State: domain.StateFailed, Version: "1.9.4", Filename: "c.exe"},
		{ArtifactID: "art-d", State: domain.StatePurged, Version: "1.9.4", Filename: "d.exe"},
	}
	if err := st.UpsertMirrorArtifacts(ctx, base.ID, reports, reportAt); err != nil {
		t.Fatalf("UpsertMirrorArtifacts: %v", err)
	}
	rows, err := st.ListMirrorArtifacts(ctx, base.ID)
	if err != nil {
		t.Fatalf("ListMirrorArtifacts: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("expected 4 artifact rows, got %d", len(rows))
	}
	if rows[0].ArtifactID != "art-a" || rows[0].State != domain.StateAvailable || !rows[0].ReportedAt.Equal(reportAt) ||
		rows[0].PurgeRequestedAt != nil || rows[0].PurgedAt != nil {
		t.Fatalf("unexpected art-a row: %+v", rows[0])
	}
	if rows[3].ArtifactID != "art-d" || rows[3].State != domain.StatePurged || rows[3].PurgedAt == nil || !rows[3].PurgedAt.Equal(reportAt) {
		t.Fatalf("unexpected purged art-d row: %+v", rows[3])
	}
	counts, err := st.ListArtifactCounts(ctx)
	if err != nil {
		t.Fatalf("ListArtifactCounts: %v", err)
	}
	c := counts[base.ID]
	if c.Total != 4 || c.Available != 1 || c.Pending != 1 || c.Failed != 1 || c.Purged != 1 || c.PendingPurge != 0 {
		t.Fatalf("unexpected counts: %+v", c)
	}
	avail, err := st.ListAvailableArtifactsForArtifact(ctx, "art-a")
	if err != nil || avail[base.ID].ArtifactID != "art-a" {
		t.Fatalf("expected art-a available, got %+v err=%v", avail, err)
	}
	for _, id := range []string{"art-b", "art-c", "art-d", "unknown"} {
		m, err := st.ListAvailableArtifactsForArtifact(ctx, id)
		if err != nil || len(m) != 0 {
			t.Fatalf("expected %s not available, got %+v err=%v", id, m, err)
		}
	}

	// Purge requests are stamped once and exclude rows from availability.
	requestAt := storeTestNow.Add(20 * time.Minute)
	if err := st.RequestPurge(ctx, base.ID, []string{"art-a", "art-b", "art-c", "unknown"}, requestAt); err != nil {
		t.Fatalf("RequestPurge: %v", err)
	}
	if err := st.RequestPurge(ctx, base.ID, []string{"art-a", "art-b", "art-c"}, requestAt.Add(time.Hour)); err != nil {
		t.Fatalf("RequestPurge second: %v", err)
	}
	rows, _ = st.ListMirrorArtifacts(ctx, base.ID)
	for _, row := range rows {
		switch row.ArtifactID {
		case "art-a", "art-b", "art-c":
			if row.PurgeRequestedAt == nil || !row.PurgeRequestedAt.Equal(requestAt) {
				t.Fatalf("purge_requested_at for %s = %v, want %s", row.ArtifactID, row.PurgeRequestedAt, requestAt)
			}
		case "art-d":
			if row.PurgeRequestedAt != nil {
				t.Fatalf("art-d must not get purge_requested_at: %+v", row)
			}
		}
	}
	avail, _ = st.ListAvailableArtifactsForArtifact(ctx, "art-a")
	if len(avail) != 0 {
		t.Fatalf("purge-pending art-a must not be available: %+v", avail)
	}
	counts, _ = st.ListArtifactCounts(ctx)
	if counts[base.ID].PendingPurge != 3 {
		t.Fatalf("pending_purge=%d, want 3", counts[base.ID].PendingPurge)
	}
	pending, err := st.ListPendingPurges(ctx)
	if err != nil {
		t.Fatalf("ListPendingPurges: %v", err)
	}
	var pendingIDs []string
	for _, p := range pending {
		if p.MirrorID == base.ID {
			pendingIDs = append(pendingIDs, p.ArtifactID)
			if p.MirrorName != "Renamed" || !p.PurgeRequestedAt.Equal(requestAt) {
				t.Fatalf("unexpected pending purge row: %+v", p)
			}
		}
	}
	if len(pendingIDs) != 3 || pendingIDs[0] != "art-a" || pendingIDs[1] != "art-b" || pendingIDs[2] != "art-c" {
		t.Fatalf("unexpected pending purge ids: %v", pendingIDs)
	}

	// Reporting available while purge is pending records state but keeps the
	// purge flags, so the row stays excluded.
	if err := st.UpsertMirrorArtifacts(ctx, base.ID, []domain.ArtifactReport{
		{ArtifactID: "art-a", State: domain.StateAvailable, Version: "1.9.4", Filename: "a.exe"},
	}, reportAt.Add(time.Minute)); err != nil {
		t.Fatalf("UpsertMirrorArtifacts after purge: %v", err)
	}
	avail, _ = st.ListAvailableArtifactsForArtifact(ctx, "art-a")
	if len(avail) != 0 {
		t.Fatalf("re-reported purge-pending art-a must stay excluded")
	}
	rows, _ = st.ListMirrorArtifacts(ctx, base.ID)
	for _, row := range rows {
		if row.ArtifactID == "art-a" && (row.State != domain.StateAvailable || row.PurgeRequestedAt == nil) {
			t.Fatalf("art-a purge flag must persist: %+v", row)
		}
	}
	// ClearPurge restores eligibility for a desired artifact.
	if err := st.UpsertMirrorArtifacts(ctx, base.ID, []domain.ArtifactReport{
		{ArtifactID: "art-a", State: domain.StateAvailable, Version: "1.9.4", Filename: "a.exe", ClearPurge: true},
	}, reportAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("UpsertMirrorArtifacts clear purge: %v", err)
	}
	avail, _ = st.ListAvailableArtifactsForArtifact(ctx, "art-a")
	if len(avail) != 1 {
		t.Fatalf("cleared art-a must be available again: %+v", avail)
	}
	// Request purge again before acknowledging so the row is pending again.
	if err := st.RequestPurge(ctx, base.ID, []string{"art-a"}, requestAt.Add(30*time.Minute)); err != nil {
		t.Fatalf("RequestPurge art-a again: %v", err)
	}

	// Purge acknowledgements.
	completeAt := storeTestNow.Add(25 * time.Minute)
	if err := st.PurgeAck(ctx, base.ID, []string{"art-b", "art-a", "unknown"}, completeAt); err != nil {
		t.Fatalf("PurgeAck: %v", err)
	}
	if err := st.PurgeAck(ctx, base.ID, []string{"art-a"}, completeAt.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAck second: %v", err)
	}
	rows, _ = st.ListMirrorArtifacts(ctx, base.ID)
	for _, row := range rows {
		switch row.ArtifactID {
		case "art-a", "art-b":
			if row.State != domain.StatePurged || row.PurgedAt == nil || !row.PurgedAt.Equal(completeAt) {
				t.Fatalf("unexpected acked row %s: %+v", row.ArtifactID, row)
			}
			if row.PurgeRequestedAt == nil {
				t.Fatalf("purge ack must keep purge_requested_at for %s: %+v", row.ArtifactID, row)
			}
		}
	}
	pending, _ = st.ListPendingPurges(ctx)
	pendingIDs = pendingIDs[:0]
	for _, p := range pending {
		if p.MirrorID == base.ID {
			pendingIDs = append(pendingIDs, p.ArtifactID)
		}
	}
	if len(pendingIDs) != 1 || pendingIDs[0] != "art-c" {
		t.Fatalf("expected only art-c pending purge, got %v", pendingIDs)
	}
	// Reporting state purged stamps purged_at and clears pending purge.
	if err := st.UpsertMirrorArtifacts(ctx, base.ID, []domain.ArtifactReport{
		{ArtifactID: "art-c", State: domain.StatePurged, Version: "1.9.4", Filename: "c.exe"},
	}, reportAt.Add(3*time.Minute)); err != nil {
		t.Fatalf("UpsertMirrorArtifacts purged report: %v", err)
	}
	pending, _ = st.ListPendingPurges(ctx)
	for _, p := range pending {
		if p.MirrorID == base.ID {
			t.Fatalf("expected no pending purges, got %+v", p)
		}
	}
	if err := st.UpsertMirrorArtifacts(ctx, base.ID, []domain.ArtifactReport{
		{ArtifactID: "art-e", State: domain.StateAvailable, Version: "1.9.5", Filename: "e.exe"},
	}, reportAt.Add(4*time.Minute)); err != nil {
		t.Fatalf("UpsertMirrorArtifacts new artifact: %v", err)
	}
	avail, _ = st.ListAvailableArtifactsForArtifact(ctx, "art-e")
	if len(avail) != 1 {
		t.Fatalf("art-e must be available: %+v", avail)
	}

	// Audit trail.
	entries, err := st.ListAudit(ctx, base.ID, 0)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(entries) < 2 || entries[0].Action != "update_mirror" || entries[1].Action != "create_mirror" {
		t.Fatalf("unexpected audit entries: %+v", entries)
	}
	if entries[0].Actor != "bob" || string(entries[0].Before) != `{"revision": 1}` && string(entries[0].Before) != `{"revision":1}` {
		t.Fatalf("unexpected update audit entry: %+v", entries[0])
	}
	limited, err := st.ListAudit(ctx, base.ID, 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("ListAudit limit=1: len=%d err=%v", len(limited), err)
	}

	// Delete cascades artifacts and writes an audit entry.
	deleteAudit := domain.AuditEntry{Actor: "carol", Action: "delete_mirror", Before: json.RawMessage(`{"revision":2}`), CreatedAt: storeTestNow.Add(time.Hour)}
	if err := st.DeleteMirror(ctx, base.ID, deleteAudit); err != nil {
		t.Fatalf("DeleteMirror: %v", err)
	}
	if _, err := st.GetMirror(ctx, base.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if _, err := st.GetMirrorByTokenHash(ctx, tokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected token hash lookup to fail after delete, got %v", err)
	}
	rows, err = st.ListMirrorArtifacts(ctx, base.ID)
	if err != nil || len(rows) != 0 {
		t.Fatalf("expected cascade delete of artifacts, got %d rows err=%v", len(rows), err)
	}
	if err := st.DeleteMirror(ctx, base.ID, domain.AuditEntry{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
	entries, _ = st.ListAudit(ctx, base.ID, 0)
	if len(entries) < 1 || entries[0].Action != "delete_mirror" || entries[0].Actor != "carol" {
		t.Fatalf("expected delete audit entry first, got %+v", entries)
	}
	all, err := st.ListAudit(ctx, "", 100)
	if err != nil || len(all) == 0 {
		t.Fatalf("ListAudit all: len=%d err=%v", len(all), err)
	}
}

func TestMemoryStoreBehavior(t *testing.T) {
	st := NewMemoryStore()
	defer st.Close()
	runStoreBehaviorTests(t, st, "memory-token")
}

func TestMemoryStoreGetByTokenHashUnknown(t *testing.T) {
	st := NewMemoryStore()
	defer st.Close()
	if _, err := st.GetMirrorByTokenHash(context.Background(), "deadbeef"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestMemoryStoreCountsForEmptyMirror(t *testing.T) {
	st := NewMemoryStore()
	defer st.Close()
	ctx := context.Background()
	now := storeTestNow
	m := domain.Mirror{
		ID: "mir_empty", Name: "Empty", PublicBaseURL: "https://e.example", Regions: []string{},
		ASNs: []int64{}, ISPs: []string{}, Weight: 100, Enabled: true, TokenHash: domain.HashToken("tok-empty"),
		Kind: domain.KindManaged, CreatedAt: now, UpdatedAt: now, Revision: 1,
	}
	if _, err := st.CreateMirror(ctx, m, domain.AuditEntry{}); err != nil {
		t.Fatalf("CreateMirror: %v", err)
	}
	counts, err := st.ListArtifactCounts(ctx)
	if err != nil {
		t.Fatalf("ListArtifactCounts: %v", err)
	}
	if c, ok := counts["mir_empty"]; ok && c != (domain.ArtifactCounts{}) {
		t.Fatalf("unexpected counts for empty mirror: %+v", c)
	}
	rows, err := st.ListMirrorArtifacts(ctx, "mir_empty")
	if err != nil || len(rows) != 0 {
		t.Fatalf("expected no artifacts, got %v err=%v", rows, err)
	}
}
