// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
)

func adminHeaders(actor string) map[string]string {
	h := map[string]string{"Authorization": "Bearer " + testAdminToken}
	if actor != "" {
		h[HeaderOperator] = actor
	}
	return h
}

func (ts *testServer) createMirrorViaAdmin(body map[string]any, actor string) (map[string]any, string) {
	ts.t.Helper()
	rec := ts.do(http.MethodPost, "/v1/admin/mirrors", adminHeaders(actor), body, "")
	if rec.Code != http.StatusCreated {
		ts.t.Fatalf("create mirror status=%d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeJSONMap(ts.t, rec)
	mirror, ok := resp["mirror"].(map[string]any)
	if !ok {
		ts.t.Fatalf("create response missing mirror: %v", resp)
	}
	token, _ := resp["token"].(string)
	if token == "" {
		ts.t.Fatalf("create response missing token: %v", resp)
	}
	return mirror, token
}

func TestAdminAuth(t *testing.T) {
	ts := newTestServerWith(t, func(o *Options, _ *fakeCatalog) {
		o.AdminToken = ""
	})
	requireError(t, ts.do(http.MethodGet, "/v1/admin/mirrors", nil, nil, ""), http.StatusServiceUnavailable, "admin_auth_unconfigured")
	requireError(t, ts.do(http.MethodGet, "/v1/admin/mirrors", map[string]string{"Authorization": "Bearer anything"}, nil, ""), http.StatusServiceUnavailable, "admin_auth_unconfigured")
	requireError(t, ts.do(http.MethodPost, "/v1/admin/mirrors", nil, map[string]any{"name": "x", "public_base_url": "https://x.example"}, ""), http.StatusServiceUnavailable, "admin_auth_unconfigured")

	ts = newTestServer(t)
	requireError(t, ts.do(http.MethodGet, "/v1/admin/mirrors", nil, nil, ""), http.StatusUnauthorized, "unauthorized")
	requireError(t, ts.do(http.MethodGet, "/v1/admin/mirrors", map[string]string{"Authorization": "Bearer wrong"}, nil, ""), http.StatusUnauthorized, "unauthorized")
	requireError(t, ts.do(http.MethodGet, "/v1/admin/audit", nil, nil, ""), http.StatusUnauthorized, "unauthorized")
	requireError(t, ts.do(http.MethodPost, "/v1/admin/mirrors", nil, map[string]any{"name": "x", "public_base_url": "https://x.example"}, ""), http.StatusUnauthorized, "unauthorized")

	rec := ts.doAdmin(http.MethodGet, "/v1/admin/mirrors", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin list status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	mirrors, ok := body["mirrors"].([]any)
	if !ok || len(mirrors) != 0 {
		t.Fatalf("expected empty mirrors array, got %v", body["mirrors"])
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type=%q", ct)
	}
}

func TestAdminCreateListGetMirror(t *testing.T) {
	ts := newTestServer(t)
	rec := ts.do(http.MethodPost, "/v1/admin/mirrors", adminHeaders("alice"), map[string]any{
		"name":            "  Frankfurt 1  ",
		"public_base_url": "https://mirror.example.com/axolotl/",
		"regions":         []string{"cn", "us", "CN"},
		"asns":            []int64{4134, 4134},
		"isps":            []string{"Chinanet", "chinanet"},
		"weight":          250,
		"enabled":         true,
		"kind":            "managed",
	}, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"1"` {
		t.Fatalf("ETag=%q", got)
	}
	resp := decodeJSONMap(t, rec)
	if _, ok := resp["token"].(string); !ok {
		t.Fatalf("create response missing token")
	}
	token := resp["token"].(string)
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token must be 32 bytes base64url, got len=%d err=%v", len(raw), err)
	}
	mirror := resp["mirror"].(map[string]any)
	id := mirror["id"].(string)
	if !strings.HasPrefix(id, "mir_") {
		t.Fatalf("unexpected mirror id %q", id)
	}
	if mirror["name"] != "Frankfurt 1" || mirror["public_base_url"] != "https://mirror.example.com/axolotl" {
		t.Fatalf("name/url not normalized: %v", mirror)
	}
	if !equalStrings(mirror["regions"], []string{"CN", "US"}) {
		t.Fatalf("regions=%v", mirror["regions"])
	}
	if !equalNumbers(mirror["asns"], []float64{4134}) {
		t.Fatalf("asns=%v", mirror["asns"])
	}
	if !equalStrings(mirror["isps"], []string{"Chinanet"}) {
		t.Fatalf("isps=%v", mirror["isps"])
	}
	if mirror["weight"] != float64(250) || mirror["enabled"] != true || mirror["kind"] != "managed" ||
		mirror["healthy"] != false || mirror["revision"] != float64(1) {
		t.Fatalf("unexpected mirror fields: %v", mirror)
	}
	if mirror["last_seen_at"] != nil || mirror["agent_version"] != nil || mirror["capacity_bytes"] != nil || mirror["used_bytes"] != nil {
		t.Fatalf("new mirror telemetry must be null: %v", mirror)
	}
	counts := mirror["artifact_counts"].(map[string]any)
	for _, key := range []string{"total", "available", "pending", "failed", "purged", "pending_purge"} {
		if counts[key] != float64(0) {
			t.Fatalf("count %s=%v, want 0", key, counts[key])
		}
	}
	if strings.Contains(rec.Body.String(), "token_hash") {
		t.Fatalf("create response leaked token_hash: %s", rec.Body.String())
	}

	ctx := context.Background()
	stored, err := ts.store.GetMirror(ctx, id)
	if err != nil {
		t.Fatalf("GetMirror: %v", err)
	}
	if stored.TokenHash != domain.HashToken(token) || stored.TokenHash == token {
		t.Fatalf("stored token hash mismatch")
	}
	if found, err := ts.store.GetMirrorByTokenHash(ctx, domain.HashToken(token)); err != nil || found.ID != id {
		t.Fatalf("GetMirrorByTokenHash: %+v err=%v", found, err)
	}

	// Minimal create applies defaults.
	rec = ts.doAdmin(http.MethodPost, "/v1/admin/mirrors", map[string]any{
		"name":            "Minimal",
		"public_base_url": "http://mirror.local",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("minimal create status=%d body=%s", rec.Code, rec.Body.String())
	}
	minResp := decodeJSONMap(t, rec)
	minimal := minResp["mirror"].(map[string]any)
	minimalToken := minResp["token"].(string)
	minimalID := minimal["id"].(string)
	if minimal["weight"] != float64(100) || minimal["enabled"] != true || minimal["kind"] != "managed" {
		t.Fatalf("unexpected defaults: %v", minimal)
	}
	if !equalStrings(minimal["regions"], []string{}) || !equalNumbers(minimal["asns"], []float64{}) || !equalStrings(minimal["isps"], []string{}) {
		t.Fatalf("expected empty arrays for defaults: %v", minimal)
	}

	// List hides tokens and hashes, sorted by id.
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	listBody := rec.Body.String()
	if strings.Contains(listBody, token) || strings.Contains(listBody, minimalToken) ||
		strings.Contains(listBody, stored.TokenHash) || strings.Contains(listBody, "token_hash") {
		t.Fatalf("list leaked token material: %s", listBody)
	}
	list := decodeJSONMap(t, rec)["mirrors"].([]any)
	if len(list) != 2 {
		t.Fatalf("expected 2 mirrors, got %d", len(list))
	}
	firstID := list[0].(map[string]any)["id"].(string)
	secondID := list[1].(map[string]any)["id"].(string)
	if firstID > secondID {
		t.Fatalf("list not sorted by id: %s > %s", firstID, secondID)
	}
	for _, item := range list {
		mv := item.(map[string]any)
		if _, ok := mv["token"]; ok {
			t.Fatalf("list item contains token field")
		}
		if _, ok := mv["token_hash"]; ok {
			t.Fatalf("list item contains token_hash field")
		}
	}

	// Single get + ETag + 404.
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/"+id, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"1"` {
		t.Fatalf("get status=%d etag=%q body=%s", rec.Code, rec.Header().Get("ETag"), rec.Body.String())
	}
	requireError(t, ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/mir_missing", nil), http.StatusNotFound, "mirror_not_found")

	// Healthy flag and artifact counts.
	now := apiFixedNow.UTC()
	capacity := int64(5000)
	used := int64(1200)
	if _, err := ts.store.RecordHeartbeat(ctx, id, now, "1.2.3", &capacity, &used); err != nil {
		t.Fatalf("RecordHeartbeat: %v", err)
	}
	if _, err := ts.store.RecordHeartbeat(ctx, minimalID, now.Add(-11*time.Minute), "0.1.0", nil, nil); err != nil {
		t.Fatalf("RecordHeartbeat stale: %v", err)
	}
	ts.reportArtifacts(id,
		domain.ArtifactReport{ArtifactID: "a", State: domain.StateAvailable, Version: "1", Filename: "a"},
		domain.ArtifactReport{ArtifactID: "b", State: domain.StatePending, Version: "1", Filename: "b"},
		domain.ArtifactReport{ArtifactID: "c", State: domain.StateFailed, Version: "1", Filename: "c"},
		domain.ArtifactReport{ArtifactID: "d", State: domain.StatePurged, Version: "1", Filename: "d"},
	)
	ts.requestPurge(id, "b")
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors", nil)
	list = decodeJSONMap(t, rec)["mirrors"].([]any)
	views := map[string]map[string]any{}
	for _, item := range list {
		mv := item.(map[string]any)
		views[mv["id"].(string)] = mv
	}
	healthyView := views[id]
	if healthyView["healthy"] != true || healthyView["agent_version"] != "1.2.3" ||
		healthyView["capacity_bytes"] != float64(5000) || healthyView["used_bytes"] != float64(1200) ||
		healthyView["last_seen_at"] == nil {
		t.Fatalf("unexpected healthy mirror view: %v", healthyView)
	}
	hc := healthyView["artifact_counts"].(map[string]any)
	if hc["total"] != float64(4) || hc["available"] != float64(1) || hc["pending"] != float64(1) ||
		hc["failed"] != float64(1) || hc["purged"] != float64(1) || hc["pending_purge"] != float64(1) {
		t.Fatalf("unexpected artifact counts: %v", hc)
	}
	if views[minimalID]["healthy"] != false {
		t.Fatalf("stale mirror must be unhealthy: %v", views[minimalID])
	}

	// Validation errors.
	badRequests := []struct {
		name string
		body any
		code string
	}{
		{"empty object", map[string]any{}, "invalid_mirror"},
		{"missing name", map[string]any{"public_base_url": "https://x.example"}, "invalid_mirror"},
		{"long name", map[string]any{"name": strings.Repeat("n", 101), "public_base_url": "https://x.example"}, "invalid_mirror"},
		{"missing url", map[string]any{"name": "x"}, "invalid_mirror"},
		{"ftp url", map[string]any{"name": "x", "public_base_url": "ftp://x.example"}, "invalid_mirror"},
		{"relative url", map[string]any{"name": "x", "public_base_url": "/mirror"}, "invalid_mirror"},
		{"url query", map[string]any{"name": "x", "public_base_url": "https://x.example/a?b=1"}, "invalid_mirror"},
		{"url fragment", map[string]any{"name": "x", "public_base_url": "https://x.example/a#frag"}, "invalid_mirror"},
		{"url userinfo", map[string]any{"name": "x", "public_base_url": "https://u:p@x.example"}, "invalid_mirror"},
		{"url whitespace", map[string]any{"name": "x", "public_base_url": "https://x.example/a b"}, "invalid_mirror"},
		{"weight low", map[string]any{"name": "x", "public_base_url": "https://x.example", "weight": -1}, "invalid_mirror"},
		{"weight high", map[string]any{"name": "x", "public_base_url": "https://x.example", "weight": 10001}, "invalid_mirror"},
		{"bad region", map[string]any{"name": "x", "public_base_url": "https://x.example", "regions": []string{"CHN"}}, "invalid_mirror"},
		{"empty region", map[string]any{"name": "x", "public_base_url": "https://x.example", "regions": []string{""}}, "invalid_mirror"},
		{"zero asn", map[string]any{"name": "x", "public_base_url": "https://x.example", "asns": []int64{0}}, "invalid_mirror"},
		{"negative asn", map[string]any{"name": "x", "public_base_url": "https://x.example", "asns": []int64{-1}}, "invalid_mirror"},
		{"huge asn", map[string]any{"name": "x", "public_base_url": "https://x.example", "asns": []int64{4294967296}}, "invalid_mirror"},
		{"empty isp", map[string]any{"name": "x", "public_base_url": "https://x.example", "isps": []string{"  "}}, "invalid_mirror"},
		{"bad kind", map[string]any{"name": "x", "public_base_url": "https://x.example", "kind": "dynamic"}, "invalid_mirror"},
		{"unknown field", map[string]any{"name": "x", "public_base_url": "https://x.example", "extra": 1}, "invalid_json"},
		{"malformed json", "{", "invalid_json"},
	}
	for _, tc := range badRequests {
		t.Run(tc.name, func(t *testing.T) {
			rec := ts.doAdmin(http.MethodPost, "/v1/admin/mirrors", tc.body)
			requireError(t, rec, http.StatusBadRequest, tc.code)
		})
	}
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors", nil)
	if got := len(decodeJSONMap(t, rec)["mirrors"].([]any)); got != 2 {
		t.Fatalf("validation failures created mirrors: count=%d", got)
	}
}

func TestAdminPatchIfMatchAndAudit(t *testing.T) {
	ts := newTestServer(t)
	mirror, token1 := ts.createMirrorViaAdmin(map[string]any{
		"name":            "Patch Me",
		"public_base_url": "https://old.example/axolotl",
	}, "creator")
	id := mirror["id"].(string)

	headers := adminHeaders("bob")
	headers["If-Match"] = `"1"`
	rec := ts.do(http.MethodPatch, "/v1/admin/mirrors/"+id, headers, map[string]any{
		"name":            "Renamed",
		"public_base_url": "https://new.example/base/",
		"regions":         []string{"jp"},
		"asns":            []int64{2516},
		"isps":            []string{"KDDI"},
		"weight":          800,
		"enabled":         false,
		"kind":            "static",
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"2"` {
		t.Fatalf("patch ETag=%q", got)
	}
	resp := decodeJSONMap(t, rec)
	if _, ok := resp["token"]; ok {
		t.Fatalf("patch without rotate must not return token: %v", resp)
	}
	mv := resp["mirror"].(map[string]any)
	if mv["name"] != "Renamed" || mv["public_base_url"] != "https://new.example/base" ||
		mv["weight"] != float64(800) || mv["enabled"] != false || mv["kind"] != "static" || mv["revision"] != float64(2) {
		t.Fatalf("unexpected patched mirror: %v", mv)
	}
	if !equalStrings(mv["regions"], []string{"JP"}) || !equalNumbers(mv["asns"], []float64{2516}) || !equalStrings(mv["isps"], []string{"KDDI"}) {
		t.Fatalf("patch slices wrong: %v", mv)
	}
	if mv["updated_at"] != apiFixedNow.Format(time.RFC3339) {
		t.Fatalf("updated_at=%v", mv["updated_at"])
	}

	// Stale If-Match.
	headers = adminHeaders("bob")
	headers["If-Match"] = `"1"`
	rec = ts.do(http.MethodPatch, "/v1/admin/mirrors/"+id, headers, map[string]any{"name": "Stale"}, "")
	requireError(t, rec, http.StatusConflict, "revision_conflict")
	errObj := decodeJSONMap(t, rec)["error"].(map[string]any)
	details := errObj["details"].(map[string]any)
	if details["current_revision"] != float64(2) {
		t.Fatalf("current_revision=%v", details["current_revision"])
	}

	// Invalid If-Match.
	headers = adminHeaders("bob")
	headers["If-Match"] = "abc"
	requireError(t, ts.do(http.MethodPatch, "/v1/admin/mirrors/"+id, headers, map[string]any{"name": "x"}, ""), http.StatusBadRequest, "if_match_invalid")

	// Empty or no-op patches.
	requireError(t, ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{}), http.StatusBadRequest, "invalid_mirror_update")
	requireError(t, ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{"rotate_token": false}), http.StatusBadRequest, "invalid_mirror_update")
	requireError(t, ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{"weight": 10001}), http.StatusBadRequest, "invalid_mirror")
	requireError(t, ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{"regions": []string{"BAD"}}), http.StatusBadRequest, "invalid_mirror")
	requireError(t, ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/mir_missing", map[string]any{"name": "x"}), http.StatusNotFound, "mirror_not_found")

	// Patch without If-Match -> revision 3 (also re-enable the mirror so the
	// rotated tokens can be exercised against the agent protocol).
	rec = ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{"name": "NoPrecondition", "enabled": true})
	if rec.Code != http.StatusOK || decodeJSONMap(t, rec)["mirror"].(map[string]any)["revision"] != float64(3) {
		t.Fatalf("patch without If-Match failed: %d %s", rec.Code, rec.Body.String())
	}
	headers = adminHeaders("")
	headers["If-Match"] = `W/"3"`
	rec = ts.do(http.MethodPatch, "/v1/admin/mirrors/"+id, headers, map[string]any{"weight": 900}, "")
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"4"` {
		t.Fatalf("weak If-Match patch failed: %d %s", rec.Code, rec.Body.String())
	}
	headers = adminHeaders("")
	headers["If-Match"] = "*"
	rec = ts.do(http.MethodPatch, "/v1/admin/mirrors/"+id, headers, map[string]any{"weight": 950}, "")
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"5"` {
		t.Fatalf("star If-Match patch failed: %d %s", rec.Code, rec.Body.String())
	}

	// Audit endpoint.
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/audit?mirror_id="+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status=%d body=%s", rec.Code, rec.Body.String())
	}
	items := decodeJSONMap(t, rec)["items"].([]any)
	if len(items) != 5 {
		t.Fatalf("expected 5 audit entries, got %d: %v", len(items), items)
	}
	newest := items[0].(map[string]any)
	if newest["action"] != "update_mirror" || newest["actor"] != "admin" || newest["mirror_id"] != id {
		t.Fatalf("unexpected newest audit entry: %v", newest)
	}
	oldest := items[len(items)-1].(map[string]any)
	if oldest["action"] != "create_mirror" || oldest["actor"] != "creator" {
		t.Fatalf("unexpected oldest audit entry: %v", oldest)
	}
	foundBob := false
	for _, rawItem := range items {
		item := rawItem.(map[string]any)
		encoded, _ := json.Marshal(item)
		if strings.Contains(string(encoded), "token_hash") || strings.Contains(string(encoded), token1) {
			t.Fatalf("audit entry leaked token material: %s", encoded)
		}
		if item["actor"] == "bob" && item["action"] == "update_mirror" {
			foundBob = true
			before := item["before"].(map[string]any)
			after := item["after"].(map[string]any)
			if before["revision"] != float64(1) || after["revision"] != float64(2) {
				t.Fatalf("audit before/after revisions wrong: %v -> %v", before, after)
			}
		}
	}
	if !foundBob {
		t.Fatalf("expected bob update audit entry: %v", items)
	}
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/audit?mirror_id="+id+"&limit=1", nil)
	if got := len(decodeJSONMap(t, rec)["items"].([]any)); got != 1 {
		t.Fatalf("audit limit=1 returned %d", got)
	}
	for _, bad := range []string{"0", "501", "abc"} {
		requireError(t, ts.doAdmin(http.MethodGet, "/v1/admin/audit?limit="+bad, nil), http.StatusBadRequest, "invalid_limit")
	}

	// Rotate token via PATCH.
	rec = ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{"rotate_token": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch rotate status=%d body=%s", rec.Code, rec.Body.String())
	}
	rotateResp := decodeJSONMap(t, rec)
	token2 := rotateResp["token"].(string)
	if token2 == "" || token2 == token1 {
		t.Fatalf("token not rotated: %q %q", token1, token2)
	}
	if rotateResp["mirror"].(map[string]any)["revision"] != float64(6) {
		t.Fatalf("unexpected revision after rotate: %v", rotateResp["mirror"])
	}
	requireError(t, ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token1, nil), http.StatusUnauthorized, "unauthorized")
	if rec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token2, nil); rec.Code != http.StatusOK {
		t.Fatalf("new token manifest status=%d body=%s", rec.Code, rec.Body.String())
	}
	stored, _ := ts.store.GetMirror(context.Background(), id)
	if stored.TokenHash != domain.HashToken(token2) {
		t.Fatalf("token hash not updated")
	}

	// Rotation endpoint.
	rec = ts.do(http.MethodPost, "/v1/admin/mirrors/"+id+"/token/rotate", adminHeaders("dana"), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("token rotate status=%d body=%s", rec.Code, rec.Body.String())
	}
	rotateResp = decodeJSONMap(t, rec)
	token3 := rotateResp["token"].(string)
	if token3 == "" || token3 == token2 || rotateResp["mirror"].(map[string]any)["revision"] != float64(7) {
		t.Fatalf("unexpected rotate endpoint response: %v", rotateResp)
	}
	requireError(t, ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token2, nil), http.StatusUnauthorized, "unauthorized")
	if rec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token3, nil); rec.Code != http.StatusOK {
		t.Fatalf("rotated token manifest status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/audit?mirror_id="+id+"&limit=1", nil)
	entry := decodeJSONMap(t, rec)["items"].([]any)[0].(map[string]any)
	if entry["action"] != "rotate_token" || entry["actor"] != "dana" {
		t.Fatalf("unexpected rotate audit entry: %v", entry)
	}
	requireError(t, ts.doAdmin(http.MethodPost, "/v1/admin/mirrors/mir_missing/token/rotate", nil), http.StatusNotFound, "mirror_not_found")

	// Combined rotate + field update.
	rec = ts.doAdmin(http.MethodPatch, "/v1/admin/mirrors/"+id, map[string]any{"rotate_token": true, "name": "Combo"})
	if rec.Code != http.StatusOK {
		t.Fatalf("combined patch status=%d body=%s", rec.Code, rec.Body.String())
	}
	combined := decodeJSONMap(t, rec)
	token4 := combined["token"].(string)
	if token4 == "" || token4 == token3 || combined["mirror"].(map[string]any)["name"] != "Combo" {
		t.Fatalf("unexpected combined patch response: %v", combined)
	}
	requireError(t, ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token3, nil), http.StatusUnauthorized, "unauthorized")
	if rec := ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token4, nil); rec.Code != http.StatusOK {
		t.Fatalf("token4 manifest status=%d", rec.Code)
	}
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/"+id, nil)
	if got := rec.Header().Get("ETag"); got != `"8"` {
		t.Fatalf("final ETag=%q", got)
	}
}

func TestAdminDeleteCascadeAndAudit(t *testing.T) {
	ts := newTestServer(t)
	mirror, token := ts.createMirrorViaAdmin(map[string]any{
		"name":            "Delete Me",
		"public_base_url": "https://delete.example/mirror",
	}, "creator")
	id := mirror["id"].(string)
	ctx := context.Background()
	ts.reportArtifacts(id, domain.ArtifactReport{ArtifactID: "a1", State: domain.StateAvailable, Version: "1", Filename: "a1"})

	rec := ts.do(http.MethodDelete, "/v1/admin/mirrors/"+id, adminHeaders("carol"), nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("delete body=%q", rec.Body.String())
	}
	requireError(t, ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/"+id, nil), http.StatusNotFound, "mirror_not_found")
	requireError(t, ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/"+id+"/artifacts", nil), http.StatusNotFound, "mirror_not_found")
	requireError(t, ts.doAgent(http.MethodGet, "/v1/mirror-agent/manifest", token, nil), http.StatusUnauthorized, "unauthorized")
	requireError(t, ts.doAdmin(http.MethodDelete, "/v1/admin/mirrors/"+id, nil), http.StatusNotFound, "mirror_not_found")
	rows, err := ts.store.ListMirrorArtifacts(ctx, id)
	if err != nil || len(rows) != 0 {
		t.Fatalf("artifacts not cascaded: rows=%v err=%v", rows, err)
	}
	counts, _ := ts.store.ListArtifactCounts(ctx)
	if _, ok := counts[id]; ok {
		t.Fatalf("artifact counts still present after delete")
	}

	rec = ts.doAdmin(http.MethodGet, "/v1/admin/audit?mirror_id="+id, nil)
	items := decodeJSONMap(t, rec)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected create + delete audit entries, got %d", len(items))
	}
	entry := items[0].(map[string]any)
	if entry["action"] != "delete_mirror" || entry["actor"] != "carol" {
		t.Fatalf("unexpected delete audit entry: %v", entry)
	}
	if _, hasAfter := entry["after"]; hasAfter {
		t.Fatalf("delete audit must not have after: %v", entry)
	}
	before := entry["before"].(map[string]any)
	if before["id"] != id {
		t.Fatalf("delete audit before=%v", before)
	}
}

func TestAdminArtifactsAndPurges(t *testing.T) {
	ts := newTestServer(t)
	m1, token1 := ts.createMirrorViaAdmin(map[string]any{"name": "Mirror One", "public_base_url": "https://m1.example"}, "")
	m2, token2 := ts.createMirrorViaAdmin(map[string]any{"name": "Mirror Two", "public_base_url": "https://m2.example"}, "")
	id1, id2 := m1["id"].(string), m2["id"].(string)

	rec := ts.doAgent(http.MethodPost, "/v1/mirror-agent/artifacts", token1, map[string]any{
		"artifacts": []any{
			map[string]any{"artifact_id": "a1", "state": "available", "version": "1.9.4", "filename": "a1.exe"},
			map[string]any{"artifact_id": "a2", "state": "pending", "version": "1.9.4", "filename": "a2.exe"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("report m1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/artifacts", token2, map[string]any{
		"artifacts": []any{map[string]any{"artifact_id": "b1", "state": "available", "version": "1.9.4", "filename": "b1.exe"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("report m2 status=%d body=%s", rec.Code, rec.Body.String())
	}
	ts.requestPurge(id1, "a1")
	ts.requestPurge(id2, "b1")

	// Mirror artifacts endpoint.
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/"+id1+"/artifacts", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin artifacts status=%d body=%s", rec.Code, rec.Body.String())
	}
	artResp := decodeJSONMap(t, rec)
	if artResp["mirror_id"] != id1 {
		t.Fatalf("mirror_id=%v", artResp["mirror_id"])
	}
	artifacts := artResp["artifacts"].([]any)
	if len(artifacts) != 2 {
		t.Fatalf("expected 2 artifacts, got %v", artifacts)
	}
	a1 := artifacts[0].(map[string]any)
	a2 := artifacts[1].(map[string]any)
	if a1["artifact_id"] != "a1" || a1["state"] != "available" || a1["version"] != "1.9.4" || a1["filename"] != "a1.exe" {
		t.Fatalf("unexpected a1: %v", a1)
	}
	if a1["purge_requested_at"] == nil || a1["purged_at"] != nil {
		t.Fatalf("a1 purge timestamps wrong: %v", a1)
	}
	if a2["artifact_id"] != "a2" || a2["purge_requested_at"] != nil || a2["purged_at"] != nil {
		t.Fatalf("unexpected a2: %v", a2)
	}
	if a1["reported_at"] == nil {
		t.Fatalf("reported_at missing: %v", a1)
	}
	requireError(t, ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/mir_missing/artifacts", nil), http.StatusNotFound, "mirror_not_found")

	// Pending purge listings (both aliases).
	for _, path := range []string{"/v1/admin/purges", "/v1/admin/revocations"} {
		rec = ts.doAdmin(http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		items := decodeJSONMap(t, rec)["items"].([]any)
		if len(items) != 2 {
			t.Fatalf("%s expected 2 pending purges, got %v", path, items)
		}
		seen := map[string]bool{}
		for _, raw := range items {
			item := raw.(map[string]any)
			key := item["mirror_id"].(string) + "/" + item["artifact_id"].(string)
			seen[key] = true
			if item["mirror_name"] == "" || item["version"] == "" || item["filename"] == "" ||
				item["state"] != "available" || item["purge_requested_at"] == nil || item["reported_at"] == nil {
				t.Fatalf("unexpected pending purge item: %v", item)
			}
		}
		if !seen[id1+"/a1"] || !seen[id2+"/b1"] {
			t.Fatalf("%s missing expected purges: %v", path, seen)
		}
		keys := make([]string, 0, len(seen))
		for k := range seen {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if items[0].(map[string]any)["mirror_id"].(string) > items[1].(map[string]any)["mirror_id"].(string) {
			t.Fatalf("%s not sorted by mirror_id", path)
		}
	}

	// Acknowledge a1: it leaves the pending purge list.
	rec = ts.doAgent(http.MethodPost, "/v1/mirror-agent/purge-ack", token1, map[string]any{
		"artifact_ids": []string{"a1"},
		"completed_at": apiFixedNow.Format(time.RFC3339),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("purge ack status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/purges", nil)
	items := decodeJSONMap(t, rec)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["artifact_id"] != "b1" {
		t.Fatalf("expected only b1 pending purge, got %v", items)
	}
	rec = ts.doAdmin(http.MethodGet, "/v1/admin/mirrors/"+id1, nil)
	h1 := decodeJSONMap(t, rec)["mirror"].(map[string]any)["artifact_counts"].(map[string]any)
	if h1["pending_purge"] != float64(0) || h1["purged"] != float64(1) || h1["total"] != float64(2) {
		t.Fatalf("unexpected m1 counts after ack: %v", h1)
	}
}

func equalStrings(raw any, want []string) bool {
	arr, ok := raw.([]any)
	if !ok {
		return false
	}
	if len(arr) != len(want) {
		return false
	}
	for i := range want {
		if arr[i] != want[i] {
			return false
		}
	}
	return true
}

func equalNumbers(raw any, want []float64) bool {
	arr, ok := raw.([]any)
	if !ok {
		return false
	}
	if len(arr) != len(want) {
		return false
	}
	for i := range want {
		if arr[i] != want[i] {
			return false
		}
	}
	return true
}
