// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedAnalyticsBatch struct {
	path          string
	authorization string
	contentType   string
	events        []AnalyticsEvent
	raw           []byte
}

type analyticsRecorder struct {
	server *httptest.Server
	notify chan struct{}

	mu      sync.Mutex
	status  int
	batches []capturedAnalyticsBatch
}

func newAnalyticsRecorder(t *testing.T) *analyticsRecorder {
	t.Helper()
	recorder := &analyticsRecorder{
		status: http.StatusAccepted,
		notify: make(chan struct{}, 64),
	}
	recorder.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var envelope analyticsEnvelope
		_ = json.Unmarshal(raw, &envelope)

		recorder.mu.Lock()
		recorder.batches = append(recorder.batches, capturedAnalyticsBatch{
			path:          r.URL.Path,
			authorization: r.Header.Get("Authorization"),
			contentType:   r.Header.Get("Content-Type"),
			events:        envelope.Events,
			raw:           raw,
		})
		status := recorder.status
		recorder.mu.Unlock()

		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"accepted":0,"rejected":0}`)
		select {
		case recorder.notify <- struct{}{}:
		default:
		}
	}))
	t.Cleanup(recorder.server.Close)
	return recorder
}

func (r *analyticsRecorder) setStatus(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = status
}

func (r *analyticsRecorder) snapshot() []capturedAnalyticsBatch {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]capturedAnalyticsBatch, len(r.batches))
	copy(out, r.batches)
	return out
}

func (r *analyticsRecorder) events() []AnalyticsEvent {
	var out []AnalyticsEvent
	for _, batch := range r.snapshot() {
		out = append(out, batch.events...)
	}
	return out
}

func newAnalyticsHarness(t *testing.T, analyticsURL string, mutate func(*Config), appOpts ...Option) *harness {
	t.Helper()
	return newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Analytics.InternalURL = analyticsURL
			cfg.Analytics.ServiceToken = "test-analytics-token"
			if mutate != nil {
				mutate(cfg)
			}
		},
		appOpts: appOpts,
	})
}

func TestAnalyticsUpdateCheckEvent(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	const upstreamBody = "updates-body-ok"
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, upstreamBody)
	})
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Updates = upstream.URL
	}, WithoutAnalyticsWorker())

	rec := h.request(http.MethodGet, "/v1/updates/check?token=secret-query&source=query-source", map[string]string{
		"X-Request-ID":       "req-update-1",
		"X-Axl-Install-Id":   "install-raw-123",
		"X-Axl-Source":       "launcher",
		"X-Axl-Version":      "2.3.4",
		"X-Axl-Channel":      "beta",
		"X-Axl-Platform":     "windows-x64",
		"X-Axl-Arch":         "x86_64",
		"X-Axl-Package-Kind": "in_app_updater",
		"X-Axl-Priority":     "true",
		"User-Agent":         "Axolotl/2.3.4",
		"Cookie":             "session=secret-cookie",
		"Authorization":      "Bearer upstream-secret",
		"X-Forwarded-For":    "203.0.113.9",
	}, nil, "203.0.113.10:4321")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != upstreamBody {
		t.Fatalf("body = %q", got)
	}

	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	stats := h.app.AnalyticsStats()
	if stats != (AnalyticsStats{Enqueued: 1, Sent: 1}) {
		t.Errorf("stats = %+v, want Enqueued=1 Sent=1", stats)
	}

	batches := recorder.snapshot()
	if len(batches) != 1 {
		t.Fatalf("analytics batches = %d, want 1", len(batches))
	}
	batch := batches[0]
	if batch.path != "/internal/events" {
		t.Errorf("analytics path = %q, want /internal/events", batch.path)
	}
	if batch.authorization != "Bearer test-analytics-token" {
		t.Errorf("analytics Authorization = %q", batch.authorization)
	}
	if !strings.Contains(batch.contentType, "application/json") {
		t.Errorf("analytics Content-Type = %q", batch.contentType)
	}
	if len(batch.events) != 1 {
		t.Fatalf("batch events = %d, want 1", len(batch.events))
	}
	ev := batch.events[0]
	if _, err := time.Parse(time.RFC3339Nano, ev.OccurredAt); err != nil {
		t.Errorf("occurred_at = %q is not RFC3339Nano: %v", ev.OccurredAt, err)
	}
	if ev.Service != "gateway" {
		t.Errorf("service = %q", ev.Service)
	}
	if ev.RouteClass != "update_check" {
		t.Errorf("route_class = %q, want update_check", ev.RouteClass)
	}
	if ev.Outcome != "ok" {
		t.Errorf("outcome = %q, want ok", ev.Outcome)
	}
	if ev.Status != http.StatusOK {
		t.Errorf("status = %d, want 200", ev.Status)
	}
	if ev.LatencyMS < 0 {
		t.Errorf("latency_ms = %v, want >= 0", ev.LatencyMS)
	}
	if ev.Bytes != int64(len(upstreamBody)) {
		t.Errorf("bytes = %d, want %d", ev.Bytes, len(upstreamBody))
	}
	if ev.Source != "launcher" {
		t.Errorf("source = %q", ev.Source)
	}
	if ev.LauncherVersion != "2.3.4" {
		t.Errorf("launcher_version = %q", ev.LauncherVersion)
	}
	if ev.Channel != "beta" {
		t.Errorf("channel = %q", ev.Channel)
	}
	if ev.Platform != "windows-x64" {
		t.Errorf("platform = %q", ev.Platform)
	}
	if ev.Arch != "x86_64" {
		t.Errorf("arch = %q", ev.Arch)
	}
	if ev.PackageKind != "in_app_updater" {
		t.Errorf("package_kind = %q", ev.PackageKind)
	}
	if !ev.Priority {
		t.Error("priority = false, want true")
	}
	if ev.UserAgent != "Axolotl/2.3.4" {
		t.Errorf("user_agent = %q", ev.UserAgent)
	}
	if ev.ClientIP != "203.0.113.10" {
		t.Errorf("client_ip = %q, want resolved peer 203.0.113.10", ev.ClientIP)
	}
	if ev.InstallID != "install-raw-123" {
		t.Errorf("install_id = %q, want raw install-raw-123", ev.InstallID)
	}
	if ev.RequestID != "req-update-1" {
		t.Errorf("request_id = %q", ev.RequestID)
	}
	if ev.Upstream != "updates" {
		t.Errorf("upstream = %q", ev.Upstream)
	}
	if ev.ErrorCode != "" {
		t.Errorf("error_code = %q, want empty", ev.ErrorCode)
	}
	raw := string(batch.raw)
	for _, forbidden := range []string{"secret-query", "secret-cookie", "upstream-secret", "Bearer test-analytics-token"} {
		if strings.Contains(raw, forbidden) {
			t.Errorf("analytics payload leaked %q: %s", forbidden, raw)
		}
	}
}

func TestAnalyticsMetadataFallbacksAndTruncation(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Updates = upstream.URL
	}, WithoutAnalyticsWorker())

	longSource := strings.Repeat("s", 100)
	longVersion := strings.Repeat("v", 100)
	longInstall := strings.Repeat("i", 200)
	rec := h.request(http.MethodGet, "/api/versions?source=qs&current_version=9.9.9&version=1.2.3&channel=stable&platform=linux", map[string]string{
		"X-Request-ID":       "meta-1",
		"X-Axolotl-Version":  "legacy-ver",
		"X-Axolotl-Channel":  "legacy-chan",
		"X-Axolotl-Platform": "legacy-plat",
		"X-Axl-Priority":     "1",
		"X-Axl-Install-Id":   "raw-install",
		"User-Agent":         strings.Repeat("u", 600),
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("meta-1 status = %d", rec.Code)
	}
	rec = h.request(http.MethodGet, "/api/health?version=1.2.3&channel=stable&platform=linux", map[string]string{
		"X-Request-ID":     "meta-2",
		"X-Axolotl-Client": "legacy-client",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("meta-2 status = %d", rec.Code)
	}
	rec = h.request(http.MethodGet, "/api/health?current_version=7.7.7", map[string]string{
		"X-Request-ID":     "meta-3",
		"X-Axl-Source":     longSource,
		"X-Axl-Version":    longVersion,
		"X-Axl-Install-Id": longInstall,
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("meta-3 status = %d", rec.Code)
	}

	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	byID := make(map[string]AnalyticsEvent)
	for _, ev := range recorder.events() {
		byID[ev.RequestID] = ev
	}

	ev := byID["meta-1"]
	if ev.Source != "qs" {
		t.Errorf("meta-1 source = %q, want query fallback qs", ev.Source)
	}
	if ev.LauncherVersion != "legacy-ver" {
		t.Errorf("meta-1 launcher_version = %q, want legacy header", ev.LauncherVersion)
	}
	if ev.Channel != "legacy-chan" || ev.Platform != "legacy-plat" {
		t.Errorf("meta-1 channel/platform = %q/%q", ev.Channel, ev.Platform)
	}
	if !ev.Priority {
		t.Error("meta-1 priority = false, want true for X-Axl-Priority: 1")
	}
	if ev.InstallID != "raw-install" {
		t.Errorf("meta-1 install_id = %q", ev.InstallID)
	}
	if len(ev.UserAgent) != maxUserAgentLen {
		t.Errorf("meta-1 user_agent length = %d, want %d", len(ev.UserAgent), maxUserAgentLen)
	}

	ev = byID["meta-2"]
	if ev.Source != "legacy-client" {
		t.Errorf("meta-2 source = %q, want legacy-client", ev.Source)
	}
	if ev.LauncherVersion != "1.2.3" {
		t.Errorf("meta-2 launcher_version = %q, want query version", ev.LauncherVersion)
	}
	if ev.Channel != "stable" || ev.Platform != "linux" {
		t.Errorf("meta-2 channel/platform = %q/%q", ev.Channel, ev.Platform)
	}
	if ev.Priority {
		t.Error("meta-2 priority = true, want false")
	}

	ev = byID["meta-3"]
	if len(ev.Source) != maxSourceLen {
		t.Errorf("meta-3 source length = %d, want %d", len(ev.Source), maxSourceLen)
	}
	if len(ev.LauncherVersion) != maxLauncherVersionLen {
		t.Errorf("meta-3 launcher_version length = %d, want %d", len(ev.LauncherVersion), maxLauncherVersionLen)
	}
	if len(ev.InstallID) != maxInstallIDLen {
		t.Errorf("meta-3 install_id length = %d, want %d", len(ev.InstallID), maxInstallIDLen)
	}
}

func TestAnalyticsRouteClassMapping(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Announcements = upstream.URL
		cfg.Upstreams.Updates = upstream.URL
		cfg.Upstreams.Assets = upstream.URL
		cfg.Upstreams.Mirrors = upstream.URL
		cfg.Upstreams.Security = upstream.URL
		cfg.Upstreams.News = upstream.URL
		cfg.Upstreams.Analytics = upstream.URL
	}, WithoutAnalyticsWorker())

	admin := map[string]string{"Authorization": "Bearer admin-token"}
	cases := []struct {
		method    string
		path      string
		headers   map[string]string
		wantRoute string
		wantUp    string
		wantCode  int
		wantOut   string
		wantErr   string
	}{
		{http.MethodGet, "/v1/updates/check", nil, "update_check", "updates", 200, "ok", ""},
		{http.MethodPost, "/v1/updates/recheck", nil, "update_check", "updates", 200, "ok", ""},
		{http.MethodGet, "/latest", nil, "update_check", "updates", 200, "ok", ""},
		{http.MethodGet, "/api/downloads/latest", nil, "download_resolve", "updates", 200, "ok", ""},
		{http.MethodGet, "/api/downloads/1.2.3", nil, "download_resolve", "updates", 200, "ok", ""},
		{http.MethodGet, "/api/health", nil, "other", "updates", 200, "ok", ""},
		{http.MethodGet, "/api/versions", nil, "other", "updates", 200, "ok", ""},
		{http.MethodGet, "/v1/updates/notices", nil, "other", "updates", 200, "ok", ""},
		{http.MethodGet, "/dist/1.0.0/app.zip", nil, "download_fetch", "assets", 200, "ok", ""},
		{http.MethodGet, "/dl/artifact-1", nil, "download_fetch", "mirrors", 200, "ok", ""},
		{http.MethodGet, "/v1/downloads/resolve", nil, "download_resolve", "mirrors", 200, "ok", ""},
		{http.MethodGet, "/v1/security/feed", nil, "security_fetch", "security", 200, "ok", ""},
		{http.MethodGet, "/v1/news/feed", nil, "news_fetch", "news", 200, "ok", ""},
		{http.MethodGet, "/api/public/announcements", nil, "announcement_fetch", "announcements", 200, "ok", ""},
		{http.MethodGet, "/v1/admin/announcements", admin, "admin", "announcements", 200, "ok", ""},
		{http.MethodGet, "/v1/admin/versions", admin, "admin", "updates", 200, "ok", ""},
		{http.MethodGet, "/v1/admin/security/advisories", admin, "admin", "security", 200, "ok", ""},
		{http.MethodGet, "/v1/admin/analytics/overview", admin, "admin", "analytics", 200, "ok", ""},
		{http.MethodPost, "/api/webhooks/github", nil, "webhook", "updates", 200, "ok", ""},
		{http.MethodPost, "/v1/mirror-agent/heartbeat", nil, "other", "mirrors", 200, "ok", ""},
		{http.MethodPost, "/v1/news/feed", nil, "other", "", 405, "invalid", "method_not_allowed"},
		{http.MethodGet, "/unknown/path", nil, "other", "", 404, "rejected", "not_found"},
	}

	for i, tc := range cases {
		headers := map[string]string{"X-Request-ID": "route-" + strconvItoa(i)}
		for k, v := range tc.headers {
			headers[k] = v
		}
		rec := h.request(tc.method, tc.path, headers, nil, "")
		if rec.Code != tc.wantCode {
			t.Fatalf("%s %s status = %d, want %d; body=%s", tc.method, tc.path, rec.Code, tc.wantCode, rec.Body.String())
		}
	}

	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	events := recorder.events()
	if len(events) != len(cases) {
		t.Fatalf("analytics events = %d, want %d", len(events), len(cases))
	}
	byID := make(map[string]AnalyticsEvent, len(events))
	for _, ev := range events {
		byID[ev.RequestID] = ev
	}
	for i, tc := range cases {
		id := "route-" + strconvItoa(i)
		ev, ok := byID[id]
		if !ok {
			t.Errorf("missing analytics event %s for %s %s", id, tc.method, tc.path)
			continue
		}
		if ev.RouteClass != tc.wantRoute {
			t.Errorf("%s %s route_class = %q, want %q", tc.method, tc.path, ev.RouteClass, tc.wantRoute)
		}
		if ev.Upstream != tc.wantUp {
			t.Errorf("%s %s upstream = %q, want %q", tc.method, tc.path, ev.Upstream, tc.wantUp)
		}
		if ev.Status != tc.wantCode {
			t.Errorf("%s %s status = %d, want %d", tc.method, tc.path, ev.Status, tc.wantCode)
		}
		if ev.Outcome != tc.wantOut {
			t.Errorf("%s %s outcome = %q, want %q", tc.method, tc.path, ev.Outcome, tc.wantOut)
		}
		if ev.ErrorCode != tc.wantErr {
			t.Errorf("%s %s error_code = %q, want %q", tc.method, tc.path, ev.ErrorCode, tc.wantErr)
		}
		if ev.Bytes <= 0 {
			t.Errorf("%s %s bytes = %d, want > 0", tc.method, tc.path, ev.Bytes)
		}
	}
}

func strconvItoa(i int) string {
	if i == 0 {
		return "0"
	}
	var digits [20]byte
	pos := len(digits)
	for i > 0 {
		pos--
		digits[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(digits[pos:])
}

func TestAnalyticsOutcomesAndErrorCodes(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/updates/notices":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "upstream-not-found")
		case "/api/health":
			w.WriteHeader(http.StatusNotModified)
		default:
			_, _ = io.WriteString(w, "ok")
		}
	})
	limits := DefaultRateLimits()
	limits.UpdatesCheck = RateLimit{RPS: 0.001, Burst: 1}
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Updates = upstream.URL
		cfg.Upstreams.Security = upstream.URL
	}, WithoutAnalyticsWorker(), WithRateLimits(limits))

	// 200 ok event (consumes update-check quota for this install).
	rec := h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Request-ID":     "out-200",
		"X-Axl-Install-Id": "out-install",
	}, nil, "198.51.100.20:1000")
	if rec.Code != http.StatusOK {
		t.Fatalf("check #1 status = %d", rec.Code)
	}
	// 429 rate_limited event.
	rec = h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Request-ID":     "out-429",
		"X-Axl-Install-Id": "out-install",
	}, nil, "198.51.100.20:1000")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("check #2 status = %d, want 429", rec.Code)
	}
	// Upstream 404: error_code must be empty because the upstream produced it.
	rec = h.request(http.MethodGet, "/v1/updates/notices", map[string]string{
		"X-Request-ID": "out-upstream-404",
	}, nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("upstream 404 status = %d", rec.Code)
	}
	// Upstream 304: not_modified.
	rec = h.request(http.MethodGet, "/api/health", map[string]string{
		"X-Request-ID": "out-304",
	}, nil, "")
	if rec.Code != http.StatusNotModified {
		t.Fatalf("upstream 304 status = %d", rec.Code)
	}
	// Gateway 404.
	rec = h.request(http.MethodGet, "/does-not-exist", map[string]string{
		"X-Request-ID": "out-404",
	}, nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("gateway 404 status = %d", rec.Code)
	}
	// Gateway 405.
	rec = h.request(http.MethodPost, "/v1/security/feed", map[string]string{
		"X-Request-ID": "out-405",
	}, nil, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("gateway 405 status = %d", rec.Code)
	}

	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	byID := make(map[string]AnalyticsEvent)
	for _, ev := range recorder.events() {
		byID[ev.RequestID] = ev
	}
	assertEvent := func(id string, status int, outcome, errorCode, routeClass, upstreamName string, wantBytes bool) {
		t.Helper()
		ev, ok := byID[id]
		if !ok {
			t.Fatalf("missing event %s", id)
		}
		if ev.Status != status {
			t.Errorf("%s status = %d, want %d", id, ev.Status, status)
		}
		if ev.Outcome != outcome {
			t.Errorf("%s outcome = %q, want %q", id, ev.Outcome, outcome)
		}
		if ev.ErrorCode != errorCode {
			t.Errorf("%s error_code = %q, want %q", id, ev.ErrorCode, errorCode)
		}
		if ev.RouteClass != routeClass {
			t.Errorf("%s route_class = %q, want %q", id, ev.RouteClass, routeClass)
		}
		if ev.Upstream != upstreamName {
			t.Errorf("%s upstream = %q, want %q", id, ev.Upstream, upstreamName)
		}
		if wantBytes && ev.Bytes <= 0 {
			t.Errorf("%s bytes = %d, want > 0", id, ev.Bytes)
		}
	}
	assertEvent("out-200", 200, "ok", "", "update_check", "updates", true)
	assertEvent("out-429", 429, "rate_limited", "rate_limited", "update_check", "updates", true)
	assertEvent("out-upstream-404", 404, "rejected", "", "other", "updates", true)
	assertEvent("out-304", 304, "not_modified", "", "other", "updates", false)
	assertEvent("out-404", 404, "rejected", "not_found", "other", "", true)
	assertEvent("out-405", 405, "invalid", "method_not_allowed", "other", "", true)
}

func TestAnalyticsCloudflareAndUpstreamErrors(t *testing.T) {
	t.Parallel()

	t.Run("cloudflare_only rejected", func(t *testing.T) {
		t.Parallel()
		recorder := newAnalyticsRecorder(t)
		assets := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "asset")
		})
		h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
			cfg.CloudflareOnly = true
			cfg.Upstreams.Assets = assets.URL
		}, WithoutAnalyticsWorker())
		rec := h.request(http.MethodGet, "/dist/1.0.0/a.zip", map[string]string{"X-Request-ID": "cf-event"}, nil, "192.0.2.10:5555")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if err := h.app.FlushAnalytics(context.Background()); err != nil {
			t.Fatalf("FlushAnalytics: %v", err)
		}
		events := recorder.events()
		if len(events) != 1 {
			t.Fatalf("events = %d, want 1", len(events))
		}
		ev := events[0]
		if ev.RouteClass != "download_fetch" || ev.Upstream != "assets" {
			t.Errorf("route/upstream = %q/%q", ev.RouteClass, ev.Upstream)
		}
		if ev.Outcome != "rejected" || ev.ErrorCode != "cloudflare_only" || ev.Status != 403 {
			t.Errorf("outcome/error/status = %q/%q/%d", ev.Outcome, ev.ErrorCode, ev.Status)
		}
		if ev.Bytes <= 0 {
			t.Errorf("bytes = %d, want > 0", ev.Bytes)
		}
	})

	t.Run("upstream unavailable 502", func(t *testing.T) {
		t.Parallel()
		recorder := newAnalyticsRecorder(t)
		closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closed.URL
		closed.Close()
		h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
			cfg.Upstreams.Updates = closedURL
		}, WithoutAnalyticsWorker())
		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "err-502"}, nil, "")
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if err := h.app.FlushAnalytics(context.Background()); err != nil {
			t.Fatalf("FlushAnalytics: %v", err)
		}
		events := recorder.events()
		if len(events) != 1 {
			t.Fatalf("events = %d, want 1", len(events))
		}
		ev := events[0]
		if ev.Outcome != "error" || ev.ErrorCode != "upstream_unavailable" || ev.Status != 502 {
			t.Errorf("outcome/error/status = %q/%q/%d", ev.Outcome, ev.ErrorCode, ev.Status)
		}
		if ev.RouteClass != "update_check" || ev.Upstream != "updates" {
			t.Errorf("route/upstream = %q/%q", ev.RouteClass, ev.Upstream)
		}
		if ev.Bytes <= 0 {
			t.Errorf("bytes = %d, want > 0", ev.Bytes)
		}
	})

	t.Run("upstream timeout 504", func(t *testing.T) {
		t.Parallel()
		recorder := newAnalyticsRecorder(t)
		release := make(chan struct{})
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })

		proxyCfg := DefaultProxyConfig()
		proxyCfg.ResponseHeaderTimeout = 25 * time.Millisecond
		h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
			cfg.Upstreams.Updates = upstream.URL
		}, WithoutAnalyticsWorker(), WithProxyConfig(proxyCfg))
		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "err-504"}, nil, "")
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want 504; body=%s", rec.Code, rec.Body.String())
		}
		if err := h.app.FlushAnalytics(context.Background()); err != nil {
			t.Fatalf("FlushAnalytics: %v", err)
		}
		events := recorder.events()
		if len(events) != 1 {
			t.Fatalf("events = %d, want 1", len(events))
		}
		ev := events[0]
		if ev.Outcome != "error" || ev.ErrorCode != "upstream_timeout" || ev.Status != 504 {
			t.Errorf("outcome/error/status = %q/%q/%d", ev.Outcome, ev.ErrorCode, ev.Status)
		}
		if ev.RouteClass != "update_check" || ev.Upstream != "updates" {
			t.Errorf("route/upstream = %q/%q", ev.RouteClass, ev.Upstream)
		}
	})
}

func TestAnalyticsServerFailuresDoNotAffectProxy(t *testing.T) {
	t.Parallel()

	t.Run("analytics returns 500", func(t *testing.T) {
		t.Parallel()
		recorder := newAnalyticsRecorder(t)
		recorder.setStatus(http.StatusInternalServerError)
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "proxy-ok")
		})
		h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
			cfg.Upstreams.Updates = upstream.URL
		}, WithoutAnalyticsWorker())

		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "fail-500"}, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("proxy status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		if rec.Body.String() != "proxy-ok" {
			t.Errorf("proxy body = %q", rec.Body.String())
		}
		if stats := h.app.AnalyticsStats(); stats.Enqueued != 1 || stats.Sent != 0 || stats.Failed != 0 {
			t.Errorf("stats before flush = %+v", stats)
		}
		if err := h.app.FlushAnalytics(context.Background()); err == nil {
			t.Error("FlushAnalytics returned nil for analytics 500")
		}
		stats := h.app.AnalyticsStats()
		if stats.Enqueued != 1 || stats.Sent != 0 || stats.Failed != 1 {
			t.Errorf("stats after flush = %+v, want Enqueued=1 Failed=1", stats)
		}
	})

	t.Run("analytics unreachable", func(t *testing.T) {
		t.Parallel()
		closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closed.URL
		closed.Close()
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "proxy-ok")
		})
		h := newAnalyticsHarness(t, closedURL, func(cfg *Config) {
			cfg.Upstreams.Updates = upstream.URL
		}, WithoutAnalyticsWorker())

		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "fail-down"}, nil, "")
		if rec.Code != http.StatusOK || rec.Body.String() != "proxy-ok" {
			t.Fatalf("proxy response = %d %q", rec.Code, rec.Body.String())
		}
		if err := h.app.FlushAnalytics(context.Background()); err == nil {
			t.Error("FlushAnalytics returned nil for unreachable analytics")
		}
		if stats := h.app.AnalyticsStats(); stats.Enqueued != 1 || stats.Failed != 1 || stats.Sent != 0 {
			t.Errorf("stats = %+v, want Enqueued=1 Failed=1", stats)
		}
	})
}

func TestAnalyticsQueueFullDropsWithoutBlocking(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce, releaseOnce sync.Once
	var mu sync.Mutex
	var received []AnalyticsEvent

	analyticsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var envelope analyticsEnvelope
		_ = json.Unmarshal(raw, &envelope)
		startedOnce.Do(func() {
			close(started)
			<-release
		})
		mu.Lock()
		received = append(received, envelope.Events...)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(analyticsServer.Close)

	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	h := newAnalyticsHarness(t, analyticsServer.URL, func(cfg *Config) {
		cfg.Upstreams.Updates = upstream.URL
		cfg.Analytics.QueueSize = 2
		cfg.Analytics.BatchSize = 1
		cfg.Analytics.FlushInterval = time.Hour
		cfg.Analytics.Timeout = 5 * time.Second
	})
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	send := func(id string) *httptest.ResponseRecorder {
		t.Helper()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			done <- h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": id}, nil, "")
		}()
		select {
		case rec := <-done:
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d, want 200", id, rec.Code)
			}
			return rec
		case <-time.After(time.Second):
			t.Fatalf("%s request blocked on analytics", id)
			return nil
		}
	}

	send("q-1")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("analytics worker never started sending first batch")
	}

	// The first event is held by the blocked worker; the queue holds two more.
	send("q-2")
	send("q-3")
	send("q-4") // dropped: queue is full

	stats := h.app.AnalyticsStats()
	if stats.Enqueued != 3 || stats.Dropped != 1 || stats.Sent != 0 || stats.Failed != 0 {
		t.Fatalf("stats while blocked = %+v, want Enqueued=3 Dropped=1 Sent=0 Failed=0", stats)
	}

	releaseOnce.Do(func() { close(release) })
	flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.app.FlushAnalytics(flushCtx); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	stats = h.app.AnalyticsStats()
	if stats.Enqueued != 3 || stats.Dropped != 1 || stats.Sent != 3 || stats.Failed != 0 {
		t.Fatalf("stats after flush = %+v, want Enqueued=3 Dropped=1 Sent=3 Failed=0", stats)
	}

	mu.Lock()
	ids := make(map[string]bool, len(received))
	for _, ev := range received {
		ids[ev.RequestID] = true
	}
	count := len(received)
	mu.Unlock()
	if count != 3 {
		t.Fatalf("received events = %d, want 3", count)
	}
	for _, id := range []string{"q-1", "q-2", "q-3"} {
		if !ids[id] {
			t.Errorf("analytics server missing event %s", id)
		}
	}
	if ids["q-4"] {
		t.Error("dropped event q-4 was delivered")
	}
}

func TestAnalyticsFlushOnClose(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "feed")
	})
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Security = security.URL
		cfg.Analytics.BatchSize = 100
		cfg.Analytics.FlushInterval = time.Hour
	})

	for _, id := range []string{"close-1", "close-2", "close-3"} {
		rec := h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": id}, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", id, rec.Code)
		}
	}
	if err := h.app.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	events := recorder.events()
	if len(events) != 3 {
		t.Fatalf("events after Close = %d, want 3", len(events))
	}
	stats := h.app.AnalyticsStats()
	if stats.Enqueued != 3 || stats.Sent != 3 || stats.Dropped != 0 || stats.Failed != 0 {
		t.Errorf("stats after Close = %+v, want Enqueued=3 Sent=3", stats)
	}
	seen := make(map[string]bool)
	for _, ev := range events {
		seen[ev.RequestID] = true
	}
	for _, id := range []string{"close-1", "close-2", "close-3"} {
		if !seen[id] {
			t.Errorf("event %s not flushed on Close", id)
		}
	}
}

func TestAnalyticsWorkerBatching(t *testing.T) {
	t.Parallel()

	t.Run("batch by size", func(t *testing.T) {
		t.Parallel()
		recorder := newAnalyticsRecorder(t)
		security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "ok")
		})
		h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
			cfg.Upstreams.Security = security.URL
			cfg.Analytics.QueueSize = 16
			cfg.Analytics.BatchSize = 2
			cfg.Analytics.FlushInterval = time.Hour
		})
		for _, id := range []string{"batch-1", "batch-2"} {
			rec := h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": id}, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d", id, rec.Code)
			}
		}
		select {
		case <-recorder.notify:
		case <-time.After(time.Second):
			t.Fatal("batch size did not trigger analytics send")
		}
		waitForCondition(t, func() bool { return len(recorder.events()) == 2 })
		batches := recorder.snapshot()
		if len(batches) == 0 || len(batches[0].events) != 2 {
			t.Fatalf("batches = %+v, want first batch of 2 events", batches)
		}
	})

	t.Run("flush interval", func(t *testing.T) {
		t.Parallel()
		recorder := newAnalyticsRecorder(t)
		security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "ok")
		})
		h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
			cfg.Upstreams.Security = security.URL
			cfg.Analytics.QueueSize = 16
			cfg.Analytics.BatchSize = 100
			cfg.Analytics.FlushInterval = 15 * time.Millisecond
		})
		rec := h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": "tick-1"}, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		select {
		case <-recorder.notify:
		case <-time.After(time.Second):
			t.Fatal("flush interval did not trigger analytics send")
		}
		events := recorder.events()
		if len(events) != 1 || events[0].RequestID != "tick-1" {
			t.Fatalf("events = %+v", events)
		}
	})
}

func waitForCondition(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before timeout")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAnalyticsDisabledWhenTokenEmpty(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "feed")
	})
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Security = security.URL
			cfg.Analytics.InternalURL = recorder.server.URL
			cfg.Analytics.ServiceToken = ""
			cfg.ServiceKit.ServiceToken = ""
		},
		appOpts: []Option{WithLogger(logger)},
	})

	rec := h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": "disabled-1"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	if stats := h.app.AnalyticsStats(); stats != (AnalyticsStats{}) {
		t.Errorf("stats = %+v, want zero when disabled", stats)
	}
	if batches := recorder.snapshot(); len(batches) != 0 {
		t.Errorf("analytics server received %d batches when disabled", len(batches))
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "analytics emitter disabled") || !strings.Contains(logs, "INTERNAL_SERVICE_TOKEN is empty") {
		t.Errorf("missing disabled-emitter warning in logs: %s", logs)
	}
}

func TestAnalyticsServiceTokenFallbackFromServicekit(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Updates = upstream.URL
			cfg.Analytics.InternalURL = recorder.server.URL
			cfg.Analytics.ServiceToken = ""
			cfg.ServiceKit.ServiceToken = "servicekit-token"
		},
		appOpts: []Option{WithoutAnalyticsWorker()},
	})
	rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "token-fallback"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	batches := recorder.snapshot()
	if len(batches) != 1 {
		t.Fatalf("batches = %d, want 1", len(batches))
	}
	if batches[0].authorization != "Bearer servicekit-token" {
		t.Errorf("Authorization = %q, want Bearer servicekit-token", batches[0].authorization)
	}
}

func TestAnalyticsNoWorkerDoesNotFlushImplicitly(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Security = security.URL
		cfg.Analytics.FlushInterval = 10 * time.Millisecond
	}, WithoutAnalyticsWorker())
	rec := h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": "manual-1"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	time.Sleep(25 * time.Millisecond)
	if batches := recorder.snapshot(); len(batches) != 0 {
		t.Fatalf("WithoutAnalyticsWorker sent batches implicitly: %d", len(batches))
	}
	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	if batches := recorder.snapshot(); len(batches) != 1 {
		t.Fatalf("batches after FlushAnalytics = %d, want 1", len(batches))
	}
}

func TestAnalyticsStreamingBytes(t *testing.T) {
	t.Parallel()

	recorder := newAnalyticsRecorder(t)
	assets := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "chunk-1-")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		_, _ = io.WriteString(w, "chunk-2")
	})
	h := newAnalyticsHarness(t, recorder.server.URL, func(cfg *Config) {
		cfg.Upstreams.Assets = assets.URL
	}, WithoutAnalyticsWorker())
	rec := h.request(http.MethodGet, "/dist/1.0.0/file.bin", map[string]string{"X-Request-ID": "stream-ev"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.String() != "chunk-1-chunk-2" {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if err := h.app.FlushAnalytics(context.Background()); err != nil {
		t.Fatalf("FlushAnalytics: %v", err)
	}
	events := recorder.events()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if events[0].Bytes != int64(len("chunk-1-chunk-2")) {
		t.Errorf("bytes = %d, want %d", events[0].Bytes, len("chunk-1-chunk-2"))
	}
	if events[0].RouteClass != "download_fetch" || events[0].Upstream != "assets" {
		t.Errorf("route/upstream = %q/%q", events[0].RouteClass, events[0].Upstream)
	}
}

func TestAnalyticsTruncateUTF8(t *testing.T) {
	t.Parallel()
	if got := truncateUTF8("abc", 5); got != "abc" {
		t.Errorf("short truncate = %q", got)
	}
	if got := truncateUTF8("abcdef", 3); got != "abc" {
		t.Errorf("truncate = %q", got)
	}
	// "é" is two bytes; truncating to 3 bytes must keep only one rune.
	if got := truncateUTF8("ééé", 3); got != "é" {
		t.Errorf("UTF-8 boundary truncate = %q", got)
	}
}

func TestAnalyticsOutcomeRules(t *testing.T) {
	t.Parallel()
	cases := map[int]string{
		200: "ok",
		204: "ok",
		302: "ok",
		304: "not_modified",
		400: "invalid",
		405: "invalid",
		409: "invalid",
		416: "invalid",
		422: "invalid",
		401: "rejected",
		403: "rejected",
		404: "rejected",
		429: "rate_limited",
		500: "error",
		502: "error",
		504: "error",
	}
	for status, want := range cases {
		if got := analyticsOutcome(status); got != want {
			t.Errorf("analyticsOutcome(%d) = %q, want %q", status, got, want)
		}
	}
}
