// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

const rawPath = "/v1/admin/analytics/requests"

func TestRawAccessDisabledWhenTokenUnset(t *testing.T) {
	env := newTestEnv(t, func(o *Options) { o.RawToken = "" })
	for name, headers := range map[string]map[string]string{
		"admin token":   adminHeaders(),
		"no auth":       nil,
		"service token": {"X-Service-Token": testServiceToken},
	} {
		t.Run(name, func(t *testing.T) {
			rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", headers)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
			}
			if e := errorEnvelope(t, rec); e.Error.Code != "raw_access_disabled" {
				t.Errorf("error code = %q, want raw_access_disabled", e.Error.Code)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
	if len(env.store.AccessLogEntries()) != 0 {
		t.Errorf("disabled endpoint must not write audit rows")
	}
}

func TestRawAccessControl(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	cases := []struct {
		name       string
		headers    map[string]string
		wantStatus int
		wantCode   string
	}{
		{"missing auth", nil, http.StatusUnauthorized, "unauthorized"},
		{"wrong bearer", map[string]string{"Authorization": "Bearer wrong"}, http.StatusUnauthorized, "unauthorized"},
		{"service token", map[string]string{"X-Service-Token": testServiceToken}, http.StatusUnauthorized, "unauthorized"},
		{"admin token denied", adminHeaders(), http.StatusForbidden, "raw_access_denied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", tc.headers)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if e := errorEnvelope(t, rec); e.Error.Code != tc.wantCode {
				t.Errorf("error code = %q, want %q", e.Error.Code, tc.wantCode)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
	if len(env.store.AccessLogEntries()) != 0 {
		t.Errorf("denied/unauthorized raw requests must not write audit rows")
	}

	rec := env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", rawHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("raw token status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if len(env.store.AccessLogEntries()) != 1 {
		t.Errorf("audit rows = %d, want 1", len(env.store.AccessLogEntries()))
	}

	// Raw access works even when aggregate admin auth is not configured.
	noAdmin := newTestEnv(t, func(o *Options) { o.AdminToken = "" })
	rec = noAdmin.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", rawHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("raw without admin token status = %d", rec.Code)
	}

	// If both tokens are configured identically, presenting it is treated as
	// admin-token use and denied, keeping raw access distinct.
	same := newTestEnv(t, func(o *Options) { o.RawToken = testAdminToken })
	rec = same.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("identical tokens status = %d, want 403", rec.Code)
	}
	if e := errorEnvelope(t, rec); e.Error.Code != "raw_access_denied" {
		t.Errorf("error code = %q, want raw_access_denied", e.Error.Code)
	}
}

func TestRawQueryPaginationAuditAndFields(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	page1Headers := rawHeaders()
	page1Headers["X-Axl-Operator"] = "alice"
	page1Headers["X-Request-ID"] = "raw-req-1"
	firstURL := rawPath + "?from=2027-01-01&to=2027-01-02&limit=2"
	rec := env.request(http.MethodGet, firstURL, "", page1Headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("page1 status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("X-Request-ID") != "raw-req-1" {
		t.Errorf("X-Request-ID = %q", rec.Header().Get("X-Request-ID"))
	}
	var page1 rawEventsResponse
	decodeJSON(t, rec, &page1)
	if len(page1.Items) != 2 || page1.Items[0].RequestID != "r8" || page1.Items[1].RequestID != "r7" {
		t.Fatalf("page1 items = %+v", page1.Items)
	}
	if page1.NextCursor == nil || *page1.NextCursor == "" {
		t.Fatalf("page1 next_cursor missing")
	}
	if !strings.Contains(page1.Notes, "audited") || !strings.Contains(page1.Notes, "14 days") {
		t.Errorf("raw notes = %q", page1.Notes)
	}

	// Follow the cursor until exhausted; every page is ordered newest first.
	gotIDs := []string{page1.Items[0].RequestID, page1.Items[1].RequestID}
	next := page1.NextCursor
	pages := 1
	for next != nil {
		rec = env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02&limit=2&cursor="+*next, "", rawHeaders())
		if rec.Code != http.StatusOK {
			t.Fatalf("page status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var page rawEventsResponse
		decodeJSON(t, rec, &page)
		for _, item := range page.Items {
			gotIDs = append(gotIDs, item.RequestID)
		}
		if len(page.Items) == 0 {
			t.Fatalf("unexpected empty page with next_cursor=%v", page.NextCursor)
		}
		next = page.NextCursor
		pages++
		if pages > 10 {
			t.Fatalf("pagination did not terminate")
		}
	}
	wantIDs := []string{"r8", "r7", "r6", "r5", "r4", "r3", "r2", "r1"}
	if len(gotIDs) != len(wantIDs) {
		t.Fatalf("paged IDs = %v, want %v", gotIDs, wantIDs)
	}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("paged IDs = %v, want %v", gotIDs, wantIDs)
		}
	}
	if pages != 4 {
		t.Errorf("pages = %d, want 4", pages)
	}

	// Audit rows: one per successful query; failed queries are not recorded.
	logs := env.store.AccessLogEntries()
	if len(logs) != 4 {
		t.Fatalf("audit rows = %d, want 4", len(logs))
	}
	first := logs[0]
	if first.Actor != "alice" || first.RequestID != "raw-req-1" {
		t.Errorf("first audit = %+v", first)
	}
	if first.QueryParams["from"] != "2027-01-01" || first.QueryParams["to"] != "2027-01-02" || first.QueryParams["limit"] != "2" {
		t.Errorf("first audit params = %+v", first.QueryParams)
	}
	if !first.OccurredAt.Equal(env.now) {
		t.Errorf("audit occurred_at = %v, want %v", first.OccurredAt, env.now)
	}
	if logs[1].Actor != "admin" || logs[1].QueryParams["cursor"] == "" {
		t.Errorf("second audit = %+v", logs[1])
	}
	for _, entry := range logs[1:] {
		if entry.Actor != "admin" {
			t.Errorf("default actor = %q, want admin", entry.Actor)
		}
		if entry.RequestID == "" {
			t.Errorf("audit missing request_id")
		}
	}

	// Field content and raw install_id absence.
	long := strings.Repeat("x", 65)
	invalidRequests := []struct {
		name    string
		path    string
		headers map[string]string
		code    string
	}{
		{"limit zero", rawPath + "?limit=0", rawHeaders(), "invalid_query"},
		{"limit too high", rawPath + "?limit=201", rawHeaders(), "invalid_query"},
		{"limit not integer", rawPath + "?limit=abc", rawHeaders(), "invalid_query"},
		{"cursor invalid", rawPath + "?cursor=not-base64!", rawHeaders(), "invalid_query"},
		{"cursor bad payload", rawPath + "?cursor=" + base64.RawURLEncoding.EncodeToString([]byte(`{"t":"2027-01-01T00:00:00Z","id":0}`)), rawHeaders(), "invalid_query"},
		{"from invalid", rawPath + "?from=bad", rawHeaders(), "invalid_query"},
		{"route class too long", rawPath + "?route_class=" + long, rawHeaders(), "invalid_query"},
		{"operator too long", rawPath, map[string]string{
			"Authorization":  "Bearer " + testRawToken,
			"X-Axl-Operator": strings.Repeat("o", 129),
		}, "invalid_operator"},
	}
	for _, tc := range invalidRequests {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodGet, tc.path, "", tc.headers)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if e := errorEnvelope(t, rec); e.Error.Code != tc.code {
				t.Errorf("error code = %q, want %q", e.Error.Code, tc.code)
			}
		})
	}
	if got := len(env.store.AccessLogEntries()); got != 4 {
		t.Fatalf("invalid queries must not be audited: audit rows = %d, want 4", got)
	}

	// Default limit (50) returns all eight events in one page.
	rec = env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02", "", rawHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("default limit status = %d", rec.Code)
	}
	var all rawEventsResponse
	decodeJSON(t, rec, &all)
	if len(all.Items) != 8 || all.NextCursor != nil {
		t.Fatalf("default page items=%d next=%v", len(all.Items), all.NextCursor)
	}
	last := all.Items[len(all.Items)-1]
	if last.RequestID != "r1" || last.OccurredAt != "2027-01-01T10:00:00Z" {
		t.Errorf("oldest item = %+v", last)
	}
	if last.Service != "updates" || last.RouteClass != "update_check" || last.Outcome != "ok" {
		t.Errorf("oldest item core fields = %+v", last)
	}
	if last.Status == nil || *last.Status != 200 || last.LatencyMS == nil || *last.LatencyMS != 100 || last.Bytes != 1000 {
		t.Errorf("oldest item numeric fields = %+v", last)
	}
	if last.Source != "auto" || last.LauncherVersion != "1.9.4" || last.Channel != "stable" || last.Platform != "windows" || last.Arch != "x64" || last.PackageKind != "installer" {
		t.Errorf("oldest item dimension fields = %+v", last)
	}
	if last.UserAgent == "" || last.UserAgentClass != "launcher" || last.ClientIP != "1.1.1.1" {
		t.Errorf("oldest item agent fields = %+v", last)
	}
	if last.IPHashDaily == "" || last.InstallIDHash == "" {
		t.Errorf("oldest item hashes missing: %+v", last)
	}
	if last.Inconsistent || len(last.InconsistencyReasons) != 0 {
		t.Errorf("oldest item inconsistency = %+v", last)
	}
	if last.RequestID != "r1" || last.Upstream != "" || last.ErrorCode != "" {
		t.Errorf("oldest item trailing fields = %+v", last)
	}
	// r2 has an explicit inconsistency reason.
	var r2 rawEventDTO
	for _, item := range all.Items {
		if item.RequestID == "r2" {
			r2 = item
		}
	}
	if !r2.Inconsistent || len(r2.InconsistencyReasons) != 1 || r2.InconsistencyReasons[0] != "manual_flag" {
		t.Errorf("r2 raw item = %+v", r2)
	}
	if strings.Contains(rec.Body.String(), `"install_id"`) || strings.Contains(rec.Body.String(), "inst-1") {
		t.Errorf("raw response leaked install_id")
	}
	if !strings.Contains(rec.Body.String(), `"inconsistency_reasons":[]`) {
		t.Errorf("empty inconsistency_reasons must be an empty array, not null")
	}

	// Route class filter and single-day window.
	rec = env.request(http.MethodGet, rawPath+"?from=2027-01-01&to=2027-01-02&route_class=security_fetch", "", rawHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("route filter status = %d", rec.Code)
	}
	var filtered rawEventsResponse
	decodeJSON(t, rec, &filtered)
	if len(filtered.Items) != 1 || filtered.Items[0].RequestID != "r4" || filtered.NextCursor != nil {
		t.Errorf("route filtered raw = %+v", filtered.Items)
	}
	rec = env.request(http.MethodGet, rawPath+"?from=2027-01-02&to=2027-01-02", "", rawHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("single day status = %d", rec.Code)
	}
	var day2 rawEventsResponse
	decodeJSON(t, rec, &day2)
	if len(day2.Items) != 4 {
		t.Errorf("day2 raw items = %d, want 4", len(day2.Items))
	}
}
