// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
)

func approxEqual(t *testing.T, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("got %v, want %v (tolerance %v)", got, want, tol)
	}
}

func TestReportAuthAndNoStore(t *testing.T) {
	env := newTestEnv(t, nil)
	path := "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02"

	rec := env.request(http.MethodGet, path, "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}
	if e := errorEnvelope(t, rec); e.Error.Code != "unauthorized" {
		t.Errorf("error code = %q", e.Error.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control on 401 = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	rec = env.request(http.MethodGet, path, "", map[string]string{"Authorization": "Bearer wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}
	rec = env.request(http.MethodGet, path, "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Errorf("missing X-Request-ID")
	}

	unconfigured := newTestEnv(t, func(o *Options) { o.AdminToken = "" })
	for _, p := range []string{
		"/v1/admin/analytics/overview",
		"/v1/admin/analytics/breakdown?dimension=platform",
		"/v1/admin/analytics/failures",
		"/v1/admin/analytics/active",
		"/v1/admin/analytics/traffic",
	} {
		rec := unconfigured.request(http.MethodGet, p, "", map[string]string{"Authorization": "Bearer anything"})
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s unconfigured status = %d, want 503", p, rec.Code)
		}
		if e := errorEnvelope(t, rec); e.Error.Code != "admin_auth_unconfigured" {
			t.Errorf("%s error code = %q", p, e.Error.Code)
		}
	}
}

func TestReportInvalidParams(t *testing.T) {
	env := newTestEnv(t, nil)
	long := strings.Repeat("x", 65)
	cases := []struct {
		name string
		path string
	}{
		{"overview bad from", "/v1/admin/analytics/overview?from=yesterday&to=2027-01-02"},
		{"overview bad to", "/v1/admin/analytics/overview?from=2027-01-01&to=2027/01/02"},
		{"overview reversed", "/v1/admin/analytics/overview?from=2027-01-03&to=2027-01-01"},
		{"overview reversed timestamps", "/v1/admin/analytics/overview?from=2027-01-03T12:00:00Z&to=2027-01-03T06:00:00Z"},
		{"overview too wide", "/v1/admin/analytics/overview?from=2025-12-31&to=2027-01-01"},
		{"overview long route class", "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02&route_class=" + long},
		{"breakdown missing dimension", "/v1/admin/analytics/breakdown?from=2027-01-01&to=2027-01-02"},
		{"breakdown bad dimension", "/v1/admin/analytics/breakdown?dimension=ip&from=2027-01-01&to=2027-01-02"},
		{"breakdown bad window", "/v1/admin/analytics/breakdown?dimension=platform&from=bad"},
		{"failures bad window", "/v1/admin/analytics/failures?from=2027-02-01&to=2027-01-01"},
		{"active bad from", "/v1/admin/analytics/active?from=bad&to=2027-01-02"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodGet, tc.path, "", adminHeaders())
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
			e := errorEnvelope(t, rec)
			if e.Error.Code != "invalid_query" || e.Error.RequestID == "" {
				t.Errorf("error envelope = %+v", e.Error)
			}
		})
	}
}

func TestOverviewReport(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	rec := env.request(http.MethodGet, "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp overviewDTO
	decodeJSON(t, rec, &resp)
	if resp.From != "2027-01-01T00:00:00Z" || resp.To != "2027-01-03T00:00:00Z" {
		t.Errorf("window = %s..%s", resp.From, resp.To)
	}
	if len(resp.RouteClasses) != 4 {
		t.Fatalf("route_classes = %+v", resp.RouteClasses)
	}
	byClass := make(map[string]routeClassSummaryDTO)
	for _, rc := range resp.RouteClasses {
		byClass[rc.RouteClass] = rc
	}
	check := byClass["update_check"]
	if check.Requests != 5 || check.Failures != 2 || check.Bytes != 2500 {
		t.Errorf("update_check = %+v", check)
	}
	approxEqual(t, check.FailureRate, 0.4, 1e-9)
	if check.P50MS == nil || check.P95MS == nil {
		t.Fatalf("update_check latency missing: %+v", check)
	}
	approxEqual(t, *check.P50MS, 200, 1e-9)
	approxEqual(t, *check.P95MS, 380, 1e-9)

	resolve := byClass["download_resolve"]
	if resolve.Requests != 1 || resolve.Bytes != 200 || resolve.P50MS == nil || resolve.P95MS == nil {
		t.Errorf("download_resolve = %+v", resolve)
	}
	approxEqual(t, *resolve.P50MS, 50, 1e-9)
	approxEqual(t, *resolve.P95MS, 50, 1e-9)

	sec := byClass["security_fetch"]
	if sec.Requests != 1 || sec.Failures != 0 || sec.Bytes != 0 || sec.P50MS != nil || sec.P95MS != nil {
		t.Errorf("security_fetch = %+v", sec)
	}
	fetch := byClass["download_fetch"]
	if fetch.Requests != 1 || fetch.Bytes != 2000 || fetch.P50MS != nil {
		t.Errorf("download_fetch = %+v", fetch)
	}
	if resp.Checks == nil {
		t.Fatalf("checks block missing")
	}
	if resp.Checks.Total != 5 || resp.Checks.InconsistentRequests != 1 {
		t.Errorf("checks = %+v", resp.Checks)
	}
	approxEqual(t, resp.Checks.DistinctEgressIPsDailyAvg, 1.5, 1e-9)

	// Route class filter keeps only that class and its checks block.
	rec = env.request(http.MethodGet, "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02&route_class=update_check", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered status = %d", rec.Code)
	}
	var filtered overviewDTO
	decodeJSON(t, rec, &filtered)
	if len(filtered.RouteClasses) != 1 || filtered.RouteClasses[0].RouteClass != "update_check" || filtered.Checks == nil {
		t.Errorf("filtered overview = %+v", filtered)
	}
	if filtered.Checks.Total != 5 || filtered.Checks.InconsistentRequests != 1 {
		t.Errorf("filtered checks = %+v", filtered.Checks)
	}

	// A non-check filter omits the checks block.
	rec = env.request(http.MethodGet, "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02&route_class=download_fetch", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("non-check filter status = %d", rec.Code)
	}
	var nonCheck overviewDTO
	decodeJSON(t, rec, &nonCheck)
	if nonCheck.Checks != nil || strings.Contains(rec.Body.String(), `"checks"`) {
		t.Errorf("checks should be omitted for non-check filter: %s", rec.Body.String())
	}
	if len(nonCheck.RouteClasses) != 1 || nonCheck.RouteClasses[0].RouteClass != "download_fetch" {
		t.Errorf("non-check overview = %+v", nonCheck)
	}

	// Default window is the last 7 UTC days ending today.
	rec = env.request(http.MethodGet, "/v1/admin/analytics/overview", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("default window status = %d", rec.Code)
	}
	var defaults overviewDTO
	decodeJSON(t, rec, &defaults)
	if defaults.From != "2026-12-30T00:00:00Z" || defaults.To != "2027-01-06T00:00:00Z" {
		t.Errorf("default window = %s..%s", defaults.From, defaults.To)
	}
	if len(defaults.RouteClasses) != 4 {
		t.Errorf("default window route classes = %+v", defaults.RouteClasses)
	}

	// No data: route_classes and checks must still be present with zero values.
	rec = env.request(http.MethodGet, "/v1/admin/analytics/overview?from=2026-12-01&to=2026-12-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("empty window status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"route_classes":[]`) {
		t.Errorf("expected empty route_classes array: %s", rec.Body.String())
	}
	var empty overviewDTO
	decodeJSON(t, rec, &empty)
	if empty.Checks == nil || empty.Checks.Total != 0 || empty.Checks.InconsistentRequests != 0 || empty.Checks.DistinctEgressIPsDailyAvg != 0 {
		t.Errorf("empty checks = %+v", empty.Checks)
	}
}

func TestBreakdownReport(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	rec := env.request(http.MethodGet, "/v1/admin/analytics/breakdown?dimension=platform&from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp breakdownDTO
	decodeJSON(t, rec, &resp)
	if resp.Dimension != "platform" || len(resp.Items) != 3 {
		t.Fatalf("breakdown = %+v", resp)
	}
	if resp.Items[0].Value != "windows" || resp.Items[0].Requests != 6 {
		t.Errorf("top platform = %+v", resp.Items[0])
	}
	approxEqual(t, resp.Items[0].Share, 0.75, 1e-9)
	if resp.Items[1].Value != "" || resp.Items[1].Requests != 1 || resp.Items[2].Value != "linux" || resp.Items[2].Requests != 1 {
		t.Errorf("platform order = %+v", resp.Items)
	}
	approxEqual(t, resp.Items[1].Share, 0.125, 1e-9)
	approxEqual(t, resp.Items[2].Share, 0.125, 1e-9)

	rec = env.request(http.MethodGet, "/v1/admin/analytics/breakdown?dimension=channel&from=2027-01-01&to=2027-01-02&route_class=update_check", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("channel status = %d", rec.Code)
	}
	var channel breakdownDTO
	decodeJSON(t, rec, &channel)
	if len(channel.Items) != 2 || channel.Items[0].Value != "stable" || channel.Items[0].Requests != 4 || channel.Items[1].Value != "beta" || channel.Items[1].Requests != 1 {
		t.Errorf("channel breakdown = %+v", channel.Items)
	}
	approxEqual(t, channel.Items[0].Share, 0.8, 1e-9)

	rec = env.request(http.MethodGet, "/v1/admin/analytics/breakdown?dimension=source&from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("source status = %d", rec.Code)
	}
	var source breakdownDTO
	decodeJSON(t, rec, &source)
	if source.Items[0].Value != "auto" || source.Items[0].Requests != 5 {
		t.Errorf("source breakdown = %+v", source.Items)
	}
	approxEqual(t, source.Items[0].Share, 0.625, 1e-9)
	var shareSum float64
	for _, item := range source.Items {
		shareSum += item.Share
	}
	approxEqual(t, shareSum, 1, 1e-9)

	// No data yields an empty items array, not null.
	rec = env.request(http.MethodGet, "/v1/admin/analytics/breakdown?dimension=platform&from=2026-12-01&to=2026-12-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("empty breakdown status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("expected empty items array: %s", rec.Body.String())
	}
}

func TestBuildBreakdownItemsTop50AndOther(t *testing.T) {
	rows := make([]store.BreakdownRow, 0, 55)
	var total int64
	for i := 0; i < 50; i++ {
		req := int64(55 - i)
		rows = append(rows, store.BreakdownRow{Value: "v" + string(rune('A'+i)), Requests: req})
		total += req
	}
	for i := 0; i < 5; i++ {
		rows = append(rows, store.BreakdownRow{Value: "tail" + string(rune('a'+i)), Requests: 1})
		total++
	}
	items := buildBreakdownItems(rows)
	if len(items) != 51 {
		t.Fatalf("items = %d, want 51 (top 50 + other)", len(items))
	}
	last := items[len(items)-1]
	if last.Value != "other" || last.Requests != 5 {
		t.Errorf("last item = %+v, want other=5", last)
	}
	approxEqual(t, last.Share, 5/float64(total), 1e-12)
	if items[0].Value != "vA" || items[0].Requests != 55 {
		t.Errorf("first item = %+v", items[0])
	}
	var sum int64
	for _, item := range items {
		sum += item.Requests
	}
	if sum != total {
		t.Errorf("requests sum = %d, want %d", sum, total)
	}

	// An existing "other" bucket in the top 50 is merged rather than duplicated.
	rows2 := []store.BreakdownRow{{Value: "other", Requests: 100}}
	for i := 0; i < 50; i++ {
		rows2 = append(rows2, store.BreakdownRow{Value: "x" + string(rune('a'+i)), Requests: int64(50 - i)})
	}
	rows2 = append(rows2, store.BreakdownRow{Value: "z", Requests: 3})
	items2 := buildBreakdownItems(rows2)
	countOther := 0
	var otherReq int64
	for _, item := range items2 {
		if item.Value == "other" {
			countOther++
			otherReq = item.Requests
		}
	}
	if countOther != 1 || otherReq != 104 {
		t.Errorf("other bucket count=%d requests=%d, want 1 and 104", countOther, otherReq)
	}
}

func TestFailuresReport(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	rec := env.request(http.MethodGet, "/v1/admin/analytics/failures?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp failuresDTO
	decodeJSON(t, rec, &resp)
	if len(resp.Items) != 2 {
		t.Fatalf("failure items = %+v", resp.Items)
	}
	if resp.Items[0].RouteClass != "update_check" || resp.Items[0].Code != "E1" || resp.Items[0].Count != 1 {
		t.Errorf("first failure = %+v", resp.Items[0])
	}
	if resp.Items[1].RouteClass != "update_check" || resp.Items[1].Code != "error" || resp.Items[1].Count != 1 {
		t.Errorf("second failure = %+v", resp.Items[1])
	}

	rec = env.request(http.MethodGet, "/v1/admin/analytics/failures?from=2027-01-01&to=2027-01-02&route_class=download_fetch", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered status = %d", rec.Code)
	}
	var empty failuresDTO
	decodeJSON(t, rec, &empty)
	if len(empty.Items) != 0 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("filtered failures = %s", rec.Body.String())
	}
}

func TestTrafficReport(t *testing.T) {
	env := newTestEnv(t, nil)
	const path = "/v1/admin/analytics/traffic"
	if rec := env.request(http.MethodGet, path, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", rec.Code)
	}
	end := env.now
	env.now = end.Add(3 * time.Minute)
	events := reportEvents()[:3]
	events[0]["occurred_at"] = "2027-01-05T11:55:00Z"
	events[1]["occurred_at"] = "2027-01-05T11:59:59Z"
	events[2]["occurred_at"] = "2027-01-05T12:00:00Z" // still in progress
	env.ingest(t, events)
	rec := env.request(http.MethodGet, path, "", adminHeaders())
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("status = %d, headers = %v", rec.Code, rec.Header())
	}
	var resp trafficDTO
	decodeJSON(t, rec, &resp)
	if len(resp.Points) != 4032 {
		t.Fatalf("got %d points", len(resp.Points))
	}
	for i, point := range resp.Points {
		want := trafficPointDTO{Start: formatTimestamp(end.Add(time.Duration(i-4032) * 5 * time.Minute))}
		if i == 4031 {
			want.DistinctEgressIPs, want.Requests = 1, 2
		}
		if point != want {
			t.Fatalf("point %d = %+v, want %+v", i, point, want)
		}
	}
}

func TestActiveReport(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	rec := env.request(http.MethodGet, "/v1/admin/analytics/active?from=2027-01-01&to=2027-01-03", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp activeDTO
	decodeJSON(t, rec, &resp)
	if len(resp.Days) != 3 {
		t.Fatalf("days = %+v", resp.Days)
	}
	want := []activeDayDTO{
		{Date: "2027-01-01", DistinctEgressIPs: 2, CheckRequests: 2, DownloadRequests: 1, SecurityRequests: 1},
		{Date: "2027-01-02", DistinctEgressIPs: 3, CheckRequests: 3, DownloadRequests: 1, SecurityRequests: 0},
		{Date: "2027-01-03", DistinctEgressIPs: 0, CheckRequests: 0, DownloadRequests: 0, SecurityRequests: 0},
	}
	for i := range want {
		if resp.Days[i] != want[i] {
			t.Errorf("day[%d] = %+v, want %+v", i, resp.Days[i], want[i])
		}
	}
	if resp.Notes == "" || !strings.Contains(strings.ToLower(resp.Notes), "not users") {
		t.Errorf("notes missing or unclear: %q", resp.Notes)
	}

	rec = env.request(http.MethodGet, "/v1/admin/analytics/active?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("two-day status = %d", rec.Code)
	}
	var twoDays activeDTO
	decodeJSON(t, rec, &twoDays)
	if len(twoDays.Days) != 2 {
		t.Errorf("two-day active = %+v", twoDays.Days)
	}
}

func TestReportsAfterRawRetention(t *testing.T) {
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())

	// Delete every raw event (rollups and egress rows must remain).
	cutoff := time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)
	result, err := env.store.Prune(context.Background(), cutoff, env.now.Add(24*time.Hour), cutoff)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if result.EventsDeleted != 8 {
		t.Fatalf("events deleted = %d, want 8", result.EventsDeleted)
	}

	rec := env.request(http.MethodGet, "/v1/admin/analytics/overview?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"p50_ms"`) || strings.Contains(rec.Body.String(), `"p95_ms"`) {
		t.Errorf("latency must be omitted once raw events are gone: %s", rec.Body.String())
	}
	var overview overviewDTO
	decodeJSON(t, rec, &overview)
	var check routeClassSummaryDTO
	for _, rc := range overview.RouteClasses {
		if rc.RouteClass == "update_check" {
			check = rc
		}
	}
	if check.Requests != 5 || check.Failures != 2 || check.Bytes != 2500 || check.P50MS != nil || check.P95MS != nil {
		t.Errorf("update_check after prune = %+v", check)
	}
	if overview.Checks == nil || overview.Checks.Total != 5 || overview.Checks.InconsistentRequests != 1 {
		t.Errorf("checks after prune = %+v", overview.Checks)
	}
	approxEqual(t, overview.Checks.DistinctEgressIPsDailyAvg, 1.5, 1e-9)

	rec = env.request(http.MethodGet, "/v1/admin/analytics/active?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("active status = %d", rec.Code)
	}
	var active activeDTO
	decodeJSON(t, rec, &active)
	if len(active.Days) != 2 || active.Days[0].DistinctEgressIPs != 2 || active.Days[1].DistinctEgressIPs != 3 {
		t.Errorf("active after prune = %+v", active.Days)
	}

	rec = env.request(http.MethodGet, "/v1/admin/analytics/failures?from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("failures status = %d", rec.Code)
	}
	var failures failuresDTO
	decodeJSON(t, rec, &failures)
	if len(failures.Items) != 2 {
		t.Errorf("failures after prune = %+v", failures.Items)
	}

	rec = env.request(http.MethodGet, "/v1/admin/analytics/breakdown?dimension=platform&from=2027-01-01&to=2027-01-02", "", adminHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("breakdown status = %d", rec.Code)
	}
	var breakdown breakdownDTO
	decodeJSON(t, rec, &breakdown)
	if len(breakdown.Items) != 3 || breakdown.Items[0].Requests != 6 {
		t.Errorf("breakdown after prune = %+v", breakdown.Items)
	}

	rec = env.request(http.MethodGet, "/v1/admin/analytics/requests?from=2027-01-01&to=2027-01-02", "", rawHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("raw status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var raw rawEventsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if len(raw.Items) != 0 || raw.NextCursor != nil || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("raw after prune = %s", rec.Body.String())
	}
}
