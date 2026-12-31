// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
)

func verifyManifestSignature(t *testing.T, rec *httptest.ResponseRecorder) mirrorManifest {
	t.Helper()
	var m mirrorManifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode manifest: %v; body=%s", err, rec.Body.String())
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	signable := signableManifest{
		Revision:         m.Revision,
		IssuedAt:         m.IssuedAt,
		KeyID:            m.KeyID,
		DesiredArtifacts: m.DesiredArtifacts,
		PurgeArtifactIDs: m.PurgeArtifactIDs,
	}
	canonical, err := canonicalJSON(signable)
	if err != nil {
		t.Fatalf("canonicalJSON: %v", err)
	}
	if !ed25519.Verify(testManifestPub, canonical, sig) {
		t.Fatalf("manifest signature verification failed; canonical=%s", canonical)
	}
	return m
}

func jsonKeys(t *testing.T, m map[string]any) []string {
	t.Helper()
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestMirrorAgentAuth(t *testing.T) {
	ts := newTestServer(t)
	disabled := ts.seedHealthyMirror("tok-disabled", func(m *domain.Mirror) {
		m.Enabled = false
	})
	_ = disabled
	valid := ts.seedHealthyMirror("tok-valid", nil)
	_ = valid

	heartbeat := map[string]any{"agent_version": "0.1.0"}
	ack := map[string]any{"artifact_ids": []string{}, "completed_at": apiFixedNow.Format(time.RFC3339)}
	report := map[string]any{"artifacts": []any{}}
	endpoints := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/v1/mirror-agent/manifest", nil},
		{http.MethodPost, "/v1/mirror-agent/heartbeat", heartbeat},
		{http.MethodPost, "/v1/mirror-agent/purge-ack", ack},
		{http.MethodPost, "/v1/mirror-agent/artifacts", report},
	}
	for _, ep := range endpoints {
		t.Run(ep.method+" "+ep.path, func(t *testing.T) {
			requireError(t, ts.do(ep.method, ep.path, nil, ep.body, ""), http.StatusUnauthorized, "unauthorized")
			requireError(t, ts.do(ep.method, ep.path, map[string]string{HeaderMirrorToken: "wrong-token"}, ep.body, ""), http.StatusUnauthorized, "unauthorized")
			requireError(t, ts.do(ep.method, ep.path, map[string]string{HeaderMirrorToken: "tok-disabled"}, ep.body, ""), http.StatusUnauthorized, "unauthorized")
		})
	}
}

func TestManifestDesiredPurgeSignatureFlow(t *testing.T) {
	ts := newTestServer(t)
	a1 := testArtifact("a1")
	a2 := testArtifact("a2")
	a2.URLOrigin = ""
	a2.URLGitHub = strPtr("https://github.com/Axolotl-Launcher/Axolotl/releases/download/v1.9.4/a2.exe")
	r1 := testArtifact("r1")
	r1.Revoked = true
	u1 := testArtifact("u1")
	u1.Ready = false
	n1 := testArtifact("n1")
	n1.URLOrigin = ""
	n1.URLGitHub = nil
	for _, a := range []catalog.Artifact{a1, a2, r1, u1, n1} {
		ts.catalog.put(a)
	}

	staleSeen := ts.clock.Now().UTC().Add(-20 * time.Minute)
	mirror := ts.seedMirror("tok-manifest", func(m *domain.Mirror) {
		m.LastSeenAt = &staleSeen
	})
	ts.reportArtifacts(mirror.ID,
		domain.ArtifactReport{ArtifactID: "a1", State: domain.StateAvailable, Version: "1.9.4", Filename: "a1.exe"},
		domain.ArtifactReport{ArtifactID: "a2", State: domain.StatePending, Version: "1.9.4", Filename: "a2.exe"},
		domain.ArtifactReport{ArtifactID: "r1", State: domain.StateAvailable, Version: "1.9.4", Filename: "r1.exe"},
		domain.ArtifactReport{ArtifactID: "gone1", State: domain.StateAvailable, Version: "1.8.0", Filename: "gone1.exe"},
		domain.ArtifactReport{ArtifactID: "gone2", State: domain.StatePending, Version: "1.8.0", Filename: "gone2.exe"},
		domain.ArtifactReport{ArtifactID: "gone3", State: domain.StateFailed, Version: "1.8.0", Filename: "gone3.exe"},
		domain.ArtifactReport{ArtifactID: "done", State: domain.StateAvailable, Version: "1.7.0", Filename: "done.exe"},
	)
	ctx := context.Background()
	oldRequest := apiFixedNow.Add(-time.Hour)
	oldPurge := apiFixedNow.Add(-30 * time.Minute)
	if err := ts.store.RequestPurge(ctx, mirror.ID, []string{"done"}, oldRequest); err != nil {
		t.Fatalf("RequestPurge done: %v", err)
	}
	if err := ts.store.PurgeAck(ctx, mirror.ID, []string{"done"}, oldPurge); err != nil {
		t.Fatalf("PurgeAck done: %v", err)
	}

	rec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-manifest", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest status=%d body=%s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("manifest Cache-Control=%q", cc)
	}
	manifest := verifyManifestSignature(t, rec)
	if manifest.KeyID != "test-key" {
		t.Fatalf("key_id=%q", manifest.KeyID)
	}
	if !manifest.IssuedAt.Equal(apiFixedNow) {
		t.Fatalf("issued_at=%s", manifest.IssuedAt)
	}
	if !strings.HasPrefix(manifest.Revision, "mrev_") {
		t.Fatalf("revision=%q", manifest.Revision)
	}
	raw := decodeJSONMap(t, rec)
	if got := jsonKeys(t, raw); strings.Join(got, ",") != "desired_artifacts,issued_at,key_id,purge_artifact_ids,revision,signature" {
		t.Fatalf("manifest keys=%v", got)
	}
	if len(manifest.DesiredArtifacts) != 2 || manifest.DesiredArtifacts[0].ArtifactID != "a1" || manifest.DesiredArtifacts[1].ArtifactID != "a2" {
		t.Fatalf("unexpected desired artifacts: %+v", manifest.DesiredArtifacts)
	}
	if manifest.DesiredArtifacts[0].URL != a1.URLOrigin || manifest.DesiredArtifacts[0].SHA256 != a1.SHA256 || manifest.DesiredArtifacts[0].SizeBytes != a1.SizeBytes ||
		manifest.DesiredArtifacts[0].Version != a1.Version || manifest.DesiredArtifacts[0].Filename != a1.Filename {
		t.Fatalf("unexpected a1 desired entry: %+v", manifest.DesiredArtifacts[0])
	}
	if manifest.DesiredArtifacts[1].URL != *a2.URLGitHub {
		t.Fatalf("a2 must fall back to GitHub URL: %+v", manifest.DesiredArtifacts[1])
	}
	if strings.Join(manifest.PurgeArtifactIDs, ",") != "gone1,gone2,gone3,r1" {
		t.Fatalf("purge ids=%v", manifest.PurgeArtifactIDs)
	}
	// Verify desired artifact objects only carry contract fields.
	rawDesired := raw["desired_artifacts"].([]any)
	firstDesired := rawDesired[0].(map[string]any)
	if got := jsonKeys(t, firstDesired); strings.Join(got, ",") != "artifact_id,filename,sha256,size_bytes,url,version" {
		t.Fatalf("desired artifact keys=%v", got)
	}

	// Manifest touches last_seen.
	updatedMirror, err := ts.store.GetMirror(ctx, mirror.ID)
	if err != nil {
		t.Fatalf("GetMirror: %v", err)
	}
	if updatedMirror.LastSeenAt == nil || !updatedMirror.LastSeenAt.Equal(apiFixedNow) {
		t.Fatalf("manifest must touch last_seen_at: %v", updatedMirror.LastSeenAt)
	}
	rows := map[string]domain.MirrorArtifact{}
	allRows, _ := ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range allRows {
		rows[row.ArtifactID] = row
	}
	for _, id := range []string{"gone1", "gone2", "gone3", "r1"} {
		if rows[id].PurgeRequestedAt == nil || !rows[id].PurgeRequestedAt.Equal(apiFixedNow) {
			t.Fatalf("%s purge_requested_at=%v, want %s", id, rows[id].PurgeRequestedAt, apiFixedNow)
		}
	}
	if rows["a1"].PurgeRequestedAt != nil || rows["a2"].PurgeRequestedAt != nil {
		t.Fatalf("desired artifacts must not get purge_requested_at")
	}
	if rows["done"].PurgeRequestedAt == nil || !rows["done"].PurgeRequestedAt.Equal(oldRequest) || rows["done"].PurgedAt == nil || !rows["done"].PurgedAt.Equal(oldPurge) {
		t.Fatalf("done row timestamps changed: %+v", rows["done"])
	}
	if _, ok := rows["n1"]; ok {
		t.Fatalf("artifact without URL must not get a row")
	}

	// Second manifest at T+1m: revision stable, purge_requested_at set once.
	ts.clock.Advance(time.Minute)
	second := decodeJSONMap(t, ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-manifest", nil))
	secondRec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-manifest", nil)
	secondManifest := verifyManifestSignature(t, secondRec)
	if secondManifest.Revision != manifest.Revision {
		t.Fatalf("revision changed without state change: %q -> %q", manifest.Revision, secondManifest.Revision)
	}
	if !secondManifest.IssuedAt.Equal(apiFixedNow.Add(time.Minute)) {
		t.Fatalf("issued_at=%s", secondManifest.IssuedAt)
	}
	_ = second
	rowsAfter, _ := ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range rowsAfter {
		if row.ArtifactID == "gone1" && (row.PurgeRequestedAt == nil || !row.PurgeRequestedAt.Equal(apiFixedNow)) {
			t.Fatalf("purge_requested_at must be set once: %v", row.PurgeRequestedAt)
		}
	}

	// Purge-ack gone1 and r1.
	nowAck := ts.clock.Now().UTC()
	ackRec := ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-manifest", map[string]any{
		"artifact_ids": []string{"r1", "gone1"},
		"completed_at": nowAck.Format(time.RFC3339),
	})
	if ackRec.Code != http.StatusOK {
		t.Fatalf("purge-ack status=%d body=%s", ackRec.Code, ackRec.Body.String())
	}
	ackBody := decodeJSONMap(t, ackRec)
	if got := jsonKeys(t, ackBody); strings.Join(got, ",") != "acknowledged,server_time" {
		t.Fatalf("purge-ack keys=%v", got)
	}
	if ackBody["acknowledged"] != true {
		t.Fatalf("acknowledged=%v", ackBody["acknowledged"])
	}
	if _, err := time.Parse(time.RFC3339, ackBody["server_time"].(string)); err != nil {
		t.Fatalf("server_time=%v", ackBody["server_time"])
	}
	rowsAfter, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	rows = map[string]domain.MirrorArtifact{}
	for _, row := range rowsAfter {
		rows[row.ArtifactID] = row
	}
	for _, id := range []string{"r1", "gone1"} {
		row := rows[id]
		if row.State != domain.StatePurged || row.PurgedAt == nil || !row.PurgedAt.Equal(nowAck) {
			t.Fatalf("unexpected acked row %s: %+v", id, row)
		}
		if row.PurgeRequestedAt == nil || !row.PurgeRequestedAt.Equal(apiFixedNow) {
			t.Fatalf("acked row %s purged_requested_at=%v", id, row.PurgeRequestedAt)
		}
	}

	// Idempotent purge ack keeps the first purged_at.
	ts.clock.Advance(time.Minute)
	ackRec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-manifest", map[string]any{
		"artifact_ids": []string{"gone1"},
		"completed_at": ts.clock.Now().UTC().Format(time.RFC3339),
	})
	if ackRec.Code != http.StatusOK {
		t.Fatalf("second purge-ack status=%d body=%s", ackRec.Code, ackRec.Body.String())
	}
	rowsAfter, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range rowsAfter {
		if row.ArtifactID == "gone1" && (row.PurgedAt == nil || !row.PurgedAt.Equal(nowAck)) {
			t.Fatalf("purge ack must be idempotent: purged_at=%v", row.PurgedAt)
		}
	}

	// Third manifest: purged rows leave the purge list and the revision changes.
	thirdRec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-manifest", nil)
	third := verifyManifestSignature(t, thirdRec)
	if strings.Join(third.PurgeArtifactIDs, ",") != "gone2,gone3" {
		t.Fatalf("purge ids after ack=%v", third.PurgeArtifactIDs)
	}
	if third.Revision == manifest.Revision {
		t.Fatalf("revision must change after purge acknowledgement")
	}

	// Catalog outage: 503 and no purge side effects.
	ts.reportArtifacts(mirror.ID, domain.ArtifactReport{ArtifactID: "late1", State: domain.StateAvailable, Version: "1.0.0", Filename: "late1.exe"})
	ts.catalog.setListErr(catalog.ErrUnavailable)
	rec = ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-manifest", nil)
	requireError(t, rec, http.StatusServiceUnavailable, "artifact_catalog_unavailable")
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}
	lateRows, _ := ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range lateRows {
		if row.ArtifactID == "late1" && row.PurgeRequestedAt != nil {
			t.Fatalf("catalog outage must not mark purge requests: %+v", row)
		}
	}
}

func TestHeartbeatValidationAndUpdates(t *testing.T) {
	ts := newTestServer(t)
	a1 := testArtifact("a1")
	r1 := testArtifact("r1")
	r1.Revoked = true
	ts.catalog.put(a1)
	ts.catalog.put(r1)

	staleSeen := ts.clock.Now().UTC().Add(-15 * time.Minute)
	mirror := ts.seedMirror("tok-heartbeat", func(m *domain.Mirror) {
		m.LastSeenAt = &staleSeen
	})
	ctx := context.Background()

	invalid := []struct {
		name string
		body any
		code string
	}{
		{"empty body", "", "invalid_heartbeat"},
		{"missing agent_version", map[string]any{}, "invalid_heartbeat"},
		{"blank agent_version", map[string]any{"agent_version": "   "}, "invalid_heartbeat"},
		{"long agent_version", map[string]any{"agent_version": strings.Repeat("v", 65)}, "invalid_heartbeat"},
		{"negative capacity", map[string]any{"agent_version": "0.1.0", "capacity_bytes": -1}, "invalid_heartbeat"},
		{"negative used", map[string]any{"agent_version": "0.1.0", "used_bytes": -1}, "invalid_heartbeat"},
		{"negative synced", map[string]any{"agent_version": "0.1.0", "artifacts_synced": -1}, "invalid_heartbeat"},
		{"unknown field", map[string]any{"agent_version": "0.1.0", "bogus": true}, "invalid_heartbeat"},
		{"bad report state", map[string]any{"agent_version": "0.1.0", "artifacts": []any{map[string]any{"artifact_id": "a1", "state": "weird"}}}, "invalid_artifact_report"},
		{"report missing id", map[string]any{"agent_version": "0.1.0", "artifacts": []any{map[string]any{"state": "available"}}}, "invalid_artifact_report"},
		{"report bad sha", map[string]any{"agent_version": "0.1.0", "artifacts": []any{map[string]any{"artifact_id": "a1", "state": "available", "sha256": "xyz"}}}, "invalid_artifact_report"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			var body any = tc.body
			if s, ok := tc.body.(string); ok {
				body = s
			}
			rec := ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", body)
			requireError(t, rec, http.StatusBadRequest, tc.code)
		})
	}
	// Invalid requests must not touch last_seen.
	m, _ := ts.store.GetMirror(ctx, mirror.ID)
	if m.LastSeenAt == nil || !m.LastSeenAt.Equal(staleSeen) {
		t.Fatalf("invalid heartbeat changed last_seen_at: %v", m.LastSeenAt)
	}

	rec := ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{"agent_version": "0.1.0"})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["acknowledged"] != true || body["heartbeat_interval_seconds"] != float64(60) {
		t.Fatalf("unexpected heartbeat response: %v", body)
	}
	if rev, ok := body["desired_revision"].(string); !ok || !strings.HasPrefix(rev, "mrev_") {
		t.Fatalf("expected desired_revision, got %v", body["desired_revision"])
	}
	m, _ = ts.store.GetMirror(ctx, mirror.ID)
	if m.LastSeenAt == nil || !m.LastSeenAt.Equal(apiFixedNow) || m.AgentVersion == nil || *m.AgentVersion != "0.1.0" {
		t.Fatalf("heartbeat did not update mirror: %+v", m)
	}
	if m.CapacityBytes != nil || m.UsedBytes != nil {
		t.Fatalf("absent capacity fields must stay nil: %+v", m)
	}

	// Full heartbeat with additive artifacts extension.
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{
		"agent_version":    "0.2.0",
		"capacity_bytes":   10000,
		"used_bytes":       2500,
		"artifacts_synced": 2,
		"artifacts": []any{
			map[string]any{"artifact_id": "a1", "state": "available", "version": "9.9.9", "filename": "wrong.exe"},
			map[string]any{"artifact_id": "unknown1", "state": "pending", "version": "2.0.0", "filename": "u.bin"},
			map[string]any{"artifact_id": "bad1", "state": "failed", "error": "checksum mismatch", "sha256": strings.Repeat("b", 64)},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat full status=%d body=%s", rec.Code, rec.Body.String())
	}
	m, _ = ts.store.GetMirror(ctx, mirror.ID)
	if m.AgentVersion == nil || *m.AgentVersion != "0.2.0" || m.CapacityBytes == nil || *m.CapacityBytes != 10000 ||
		m.UsedBytes == nil || *m.UsedBytes != 2500 {
		t.Fatalf("capacity/agent fields not updated: %+v", m)
	}
	rows := map[string]domain.MirrorArtifact{}
	allRows, _ := ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range allRows {
		rows[row.ArtifactID] = row
	}
	if rows["a1"].State != domain.StateAvailable || rows["a1"].Version != a1.Version || rows["a1"].Filename != a1.Filename {
		t.Fatalf("catalog metadata must override report for known artifacts: %+v", rows["a1"])
	}
	if rows["unknown1"].State != domain.StatePending || rows["unknown1"].Version != "2.0.0" || rows["unknown1"].Filename != "u.bin" {
		t.Fatalf("unknown artifact must use report metadata: %+v", rows["unknown1"])
	}
	if rows["bad1"].State != domain.StateFailed || rows["bad1"].Version != "" {
		t.Fatalf("unexpected bad1 row: %+v", rows["bad1"])
	}
	avail, _ := ts.store.ListAvailableArtifactsForArtifact(ctx, "a1")
	if _, ok := avail[mirror.ID]; !ok {
		t.Fatalf("a1 should be available: %+v", avail)
	}
	if _, ok := avail[mirror.ID]; !ok {
		t.Fatalf("unexpected")
	}
	availPending, _ := ts.store.ListAvailableArtifactsForArtifact(ctx, "unknown1")
	if len(availPending) != 0 {
		t.Fatalf("pending artifact must not be available")
	}

	// Subsequent heartbeat omitting capacity keeps previous values.
	ts.clock.Advance(time.Minute)
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{"agent_version": "0.3.0"})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat omit capacity status=%d body=%s", rec.Code, rec.Body.String())
	}
	m, _ = ts.store.GetMirror(ctx, mirror.ID)
	if m.CapacityBytes == nil || *m.CapacityBytes != 10000 || m.UsedBytes == nil || *m.UsedBytes != 2500 {
		t.Fatalf("omitted capacity must keep previous values: %+v", m)
	}

	// Desired artifact reported non-purged clears stale purge flags.
	if err := ts.store.RequestPurge(ctx, mirror.ID, []string{"a1"}, ts.clock.Now().UTC()); err != nil {
		t.Fatalf("RequestPurge a1: %v", err)
	}
	avail, _ = ts.store.ListAvailableArtifactsForArtifact(ctx, "a1")
	if len(avail) != 0 {
		t.Fatalf("purge-pending a1 must be excluded")
	}
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{
		"agent_version": "0.3.0",
		"artifacts":     []any{map[string]any{"artifact_id": "a1", "state": "available"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat clear purge status=%d body=%s", rec.Code, rec.Body.String())
	}
	allRows, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range allRows {
		if row.ArtifactID == "a1" && (row.PurgeRequestedAt != nil || row.PurgedAt != nil) {
			t.Fatalf("desired artifact report must clear purge flags: %+v", row)
		}
	}
	avail, _ = ts.store.ListAvailableArtifactsForArtifact(ctx, "a1")
	if len(avail) != 1 {
		t.Fatalf("a1 must be available after purge flag clear")
	}

	// Revoked artifact reported available while purge pending stays excluded
	// and remains in the manifest purge list.
	ts.reportArtifacts(mirror.ID, domain.ArtifactReport{ArtifactID: "r1", State: domain.StateAvailable, Version: "1.9.4", Filename: "r1.exe"})
	purgeAt := ts.clock.Now().UTC()
	if err := ts.store.RequestPurge(ctx, mirror.ID, []string{"r1"}, purgeAt); err != nil {
		t.Fatalf("RequestPurge r1: %v", err)
	}
	ts.clock.Advance(time.Minute)
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{
		"agent_version": "0.3.0",
		"artifacts":     []any{map[string]any{"artifact_id": "r1", "state": "available"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat revoked report status=%d body=%s", rec.Code, rec.Body.String())
	}
	allRows, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range allRows {
		if row.ArtifactID == "r1" {
			if row.State != domain.StateAvailable || row.PurgeRequestedAt == nil || !row.PurgeRequestedAt.Equal(purgeAt) || row.PurgedAt != nil {
				t.Fatalf("available report while purge pending must keep purge flag: %+v", row)
			}
		}
	}
	availR, _ := ts.store.ListAvailableArtifactsForArtifact(ctx, "r1")
	if len(availR) != 0 {
		t.Fatalf("purge-pending r1 must stay excluded from candidates")
	}
	manifestRec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-heartbeat", nil)
	if manifestRec.Code != http.StatusOK {
		t.Fatalf("manifest status=%d body=%s", manifestRec.Code, manifestRec.Body.String())
	}
	manifest := verifyManifestSignature(t, manifestRec)
	foundR1 := false
	for _, id := range manifest.PurgeArtifactIDs {
		if id == "r1" {
			foundR1 = true
		}
	}
	if !foundR1 {
		t.Fatalf("r1 must remain in manifest purge list: %v", manifest.PurgeArtifactIDs)
	}

	// Reporting state purged stamps purged_at and removes pending purge.
	ts.clock.Advance(time.Minute)
	purgedAt := ts.clock.Now().UTC()
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{
		"agent_version": "0.3.0",
		"artifacts":     []any{map[string]any{"artifact_id": "r1", "state": "purged"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat purged report status=%d body=%s", rec.Code, rec.Body.String())
	}
	allRows, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range allRows {
		if row.ArtifactID == "r1" {
			if row.State != domain.StatePurged || row.PurgedAt == nil || !row.PurgedAt.Equal(purgedAt) || row.PurgeRequestedAt == nil {
				t.Fatalf("purged report row wrong: %+v", row)
			}
		}
	}

	// Catalog unavailable: heartbeat still succeeds without desired_revision.
	ts.catalog.setListErr(catalog.ErrUnavailable)
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/heartbeat", "tok-heartbeat", map[string]any{
		"agent_version": "0.4.0",
		"artifacts":     []any{map[string]any{"artifact_id": "offline1", "state": "available", "version": "3.0.0", "filename": "offline.bin"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat during catalog outage status=%d body=%s", rec.Code, rec.Body.String())
	}
	body = decodeJSONMap(t, rec)
	if _, exists := body["desired_revision"]; exists {
		t.Fatalf("desired_revision must be omitted when catalog unavailable: %v", body)
	}
	allRows, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	foundOffline := false
	for _, row := range allRows {
		if row.ArtifactID == "offline1" && row.State == domain.StateAvailable && row.Version == "3.0.0" && row.Filename == "offline.bin" {
			foundOffline = true
		}
	}
	if !foundOffline {
		t.Fatalf("report metadata must be stored during catalog outage")
	}
}

func TestArtifactsExtensionEndpoint(t *testing.T) {
	ts := newTestServer(t)
	ts.catalog.put(testArtifact("a1"))
	staleSeen := ts.clock.Now().UTC().Add(-20 * time.Minute)
	mirror := ts.seedMirror("tok-artifacts", func(m *domain.Mirror) {
		m.LastSeenAt = &staleSeen
	})

	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/artifacts", "tok-artifacts", map[string]any{}), http.StatusBadRequest, "invalid_artifact_report")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/artifacts", "tok-artifacts", map[string]any{"artifacts": nil}), http.StatusBadRequest, "invalid_artifact_report")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/artifacts", "tok-artifacts", map[string]any{
		"artifacts": []any{map[string]any{"artifact_id": "a1", "state": "nope"}},
	}), http.StatusBadRequest, "invalid_artifact_report")

	rec := ts.doAgent(http.MethodPost, "/v1/mirror-agent/artifacts", "tok-artifacts", map[string]any{
		"artifacts": []any{
			map[string]any{"artifact_id": "a1", "state": "available"},
			map[string]any{"artifact_id": "extra", "state": "pending", "version": "1.0.0", "filename": "extra.bin"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("artifacts extension status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["acknowledged"] != true || body["reported"] != float64(2) {
		t.Fatalf("unexpected artifacts extension response: %v", body)
	}
	ctx := context.Background()
	m, _ := ts.store.GetMirror(ctx, mirror.ID)
	if m.LastSeenAt == nil || !m.LastSeenAt.Equal(apiFixedNow) {
		t.Fatalf("artifacts report must touch last_seen: %v", m.LastSeenAt)
	}
	rows, _ := ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	if len(rows) != 2 || rows[0].ArtifactID != "a1" || rows[0].State != domain.StateAvailable || rows[1].ArtifactID != "extra" || rows[1].State != domain.StatePending {
		t.Fatalf("unexpected artifact rows: %+v", rows)
	}
}

func TestPurgeAckValidationAndIdempotency(t *testing.T) {
	ts := newTestServer(t)
	mirror := ts.seedHealthyMirror("tok-ack", nil)
	ctx := context.Background()
	ts.reportArtifacts(mirror.ID,
		domain.ArtifactReport{ArtifactID: "a1", State: domain.StateAvailable, Version: "1", Filename: "a1"},
		domain.ArtifactReport{ArtifactID: "a2", State: domain.StateAvailable, Version: "1", Filename: "a2"},
		domain.ArtifactReport{ArtifactID: "a3", State: domain.StateAvailable, Version: "1", Filename: "a3"},
	)
	if err := ts.store.RequestPurge(ctx, mirror.ID, []string{"a1", "a2"}, apiFixedNow); err != nil {
		t.Fatalf("RequestPurge: %v", err)
	}

	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", ""), http.StatusBadRequest, "invalid_purge_ack")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{}), http.StatusBadRequest, "invalid_purge_ack")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{"artifact_ids": []string{""}}), http.StatusBadRequest, "invalid_purge_ack")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{"artifact_ids": "a1"}), http.StatusBadRequest, "invalid_purge_ack")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{"artifact_ids": []string{"a1"}, "completed_at": "not-a-time"}), http.StatusBadRequest, "invalid_purge_ack")
	requireError(t, ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", `{"artifact_ids":["a1"],"unknown":1}`), http.StatusBadRequest, "invalid_purge_ack")

	// Empty list is accepted as a no-op.
	rec := ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{"artifact_ids": []string{}})
	if rec.Code != http.StatusOK {
		t.Fatalf("empty purge-ack status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["acknowledged"] != true {
		t.Fatalf("acknowledged=%v", body["acknowledged"])
	}

	completed := apiFixedNow.Add(-time.Hour)
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{
		"artifact_ids": []string{"a1", "a1", "unknown"},
		"completed_at": completed.Format(time.RFC3339),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("purge-ack a1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	rows := map[string]domain.MirrorArtifact{}
	all, _ := ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range all {
		rows[row.ArtifactID] = row
	}
	if rows["a1"].State != domain.StatePurged || rows["a1"].PurgedAt == nil || !rows["a1"].PurgedAt.Equal(completed) {
		t.Fatalf("unexpected a1 after ack: %+v", rows["a1"])
	}
	if rows["a1"].PurgeRequestedAt == nil || !rows["a1"].PurgeRequestedAt.Equal(apiFixedNow) {
		t.Fatalf("a1 purge_requested_at=%v", rows["a1"].PurgeRequestedAt)
	}
	if rows["a2"].State != domain.StateAvailable || rows["a2"].PurgedAt != nil {
		t.Fatalf("a2 must remain unchanged: %+v", rows["a2"])
	}

	// Re-ack with a later completed_at keeps the first purged_at.
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{
		"artifact_ids": []string{"a1"},
		"completed_at": apiFixedNow.Add(-30 * time.Minute).Format(time.RFC3339),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("re-ack status=%d body=%s", rec.Code, rec.Body.String())
	}
	all, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range all {
		if row.ArtifactID == "a1" && (row.PurgedAt == nil || !row.PurgedAt.Equal(completed)) {
			t.Fatalf("purged_at must be idempotent: %v", row.PurgedAt)
		}
	}

	// Omitted completed_at uses server time.
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", "tok-ack", map[string]any{
		"artifact_ids": []string{"a2", "a3"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("purge-ack without completed_at status=%d body=%s", rec.Code, rec.Body.String())
	}
	all, _ = ts.store.ListMirrorArtifacts(ctx, mirror.ID)
	for _, row := range all {
		switch row.ArtifactID {
		case "a2":
			if row.State != domain.StatePurged || row.PurgedAt == nil || !row.PurgedAt.Equal(apiFixedNow) {
				t.Fatalf("a2 ack without completed_at wrong: %+v", row)
			}
		case "a3":
			if row.State != domain.StatePurged || row.PurgedAt == nil || !row.PurgedAt.Equal(apiFixedNow) || row.PurgeRequestedAt != nil {
				t.Fatalf("a3 spontaneous ack wrong: %+v", row)
			}
		}
	}
	pending, _ := ts.store.ListPendingPurges(ctx)
	if len(pending) != 0 {
		t.Fatalf("expected no pending purges, got %+v", pending)
	}
	// Next manifest has an empty purge list.
	manifestRec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", "tok-ack", nil)
	if manifestRec.Code != http.StatusOK {
		t.Fatalf("manifest status=%d body=%s", manifestRec.Code, manifestRec.Body.String())
	}
	manifest := verifyManifestSignature(t, manifestRec)
	if len(manifest.PurgeArtifactIDs) != 0 {
		t.Fatalf("expected empty purge list, got %v", manifest.PurgeArtifactIDs)
	}
	if manifest.DesiredArtifacts == nil || len(manifest.DesiredArtifacts) != 0 {
		t.Fatalf("expected empty desired list")
	}
}
