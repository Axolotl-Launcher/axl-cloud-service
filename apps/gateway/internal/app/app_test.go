// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

type harness struct {
	cfg     Config
	app     *App
	srv     *servicekit.Server
	handler http.Handler
}

type harnessOptions struct {
	mutate  func(*Config)
	appOpts []Option
	srvOpts []servicekit.Option
}

func newHarness(t *testing.T, opts harnessOptions) *harness {
	t.Helper()

	cfg := DefaultConfig()
	if opts.mutate != nil {
		opts.mutate(&cfg)
	}

	srvOpts := []servicekit.Option{
		servicekit.WithRouteClassResolver(RouteClassResolver),
		servicekit.WithTimeoutMiddleware(false),
		servicekit.WithLogWriter(io.Discard),
	}
	srvOpts = append(srvOpts, opts.srvOpts...)
	srv, err := servicekit.New(cfg.ServiceKit, srvOpts...)
	if err != nil {
		t.Fatalf("servicekit.New: %v", err)
	}

	appOpts := []Option{
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	}
	appOpts = append(appOpts, opts.appOpts...)
	application, err := New(cfg, appOpts...)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	if err := application.Mount(srv.Echo); err != nil {
		t.Fatalf("app.Mount: %v", err)
	}
	t.Cleanup(func() { _ = application.Close() })

	return &harness{
		cfg:     cfg,
		app:     application,
		srv:     srv,
		handler: srv.Handler(),
	}
}

func (h *harness) request(method, target string, headers map[string]string, body io.Reader, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

type errorEnvelope struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	} `json:"error"`
}

func decodeErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) errorEnvelope {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type = %q, want JSON", ct)
	}
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope %q: %v", rec.Body.String(), err)
	}
	if env.Error.Code == "" {
		t.Errorf("error envelope code is empty: %s", rec.Body.String())
	}
	if env.Error.Message == "" {
		t.Errorf("error envelope message is empty: %s", rec.Body.String())
	}
	return env
}

func newUpstream(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func TestProxyForwardingPassthroughAndHeaders(t *testing.T) {
	t.Parallel()

	type recorded struct {
		method     string
		path       string
		escaped    string
		rawQuery   string
		host       string
		header     http.Header
		requestURI string
	}
	recordedCh := make(chan recorded, 1)
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		recordedCh <- recorded{
			method:     r.Method,
			path:       r.URL.Path,
			escaped:    r.URL.EscapedPath(),
			rawQuery:   r.URL.RawQuery,
			host:       r.Host,
			header:     r.Header.Clone(),
			requestURI: r.RequestURI,
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream", "news")
		w.Header().Set("X-Request-ID", "upstream-request-id")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"proxied":true}`)
	})

	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.News = upstream.URL
		},
	})

	rec := h.request(http.MethodGet, "/v1/news/articles/a%2Fb?b=2&a=1&x=1;2", map[string]string{
		"X-Axl-Install-Id":       "install-abc",
		"X-Axl-Platform":         "windows-x64",
		"X-Axl-Device-Class":     "desktop",
		"X-Axl-Launcher-Version": "2.0.0",
		"Accept-Language":        "zh-CN",
		"X-Client-Trace":         "trace-1",
		"X-Request-ID":           "req-fixed-1",
		"X-Forwarded-For":        "203.0.113.9",
		"X-Forwarded-Host":       "spoofed.example",
		"X-Forwarded-Proto":      "https",
		"Forwarded":              "for=203.0.113.9;proto=https",
		"Connection":             "X-Remove-Me",
		"X-Remove-Me":            "sensitive",
	}, nil, "192.0.2.1:1234")

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != `{"proxied":true}` {
		t.Errorf("body = %q", got)
	}
	if got := rec.Header().Get("X-Upstream"); got != "news" {
		t.Errorf("response X-Upstream = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("response Content-Type = %q", got)
	}
	// Gateway request ID must win over the upstream value and appear once.
	if values := rec.Result().Header.Values("X-Request-ID"); len(values) != 1 || values[0] != "req-fixed-1" {
		t.Errorf("response X-Request-ID = %v, want [req-fixed-1]", values)
	}

	got := <-recordedCh
	if got.method != http.MethodGet {
		t.Errorf("upstream method = %q", got.method)
	}
	if got.path != "/v1/news/articles/a/b" {
		t.Errorf("upstream path = %q", got.path)
	}
	if got.escaped != "/v1/news/articles/a%2Fb" {
		t.Errorf("upstream escaped path = %q", got.escaped)
	}
	if got.rawQuery != "b=2&a=1&x=1;2" {
		t.Errorf("upstream raw query = %q", got.rawQuery)
	}
	upstreamHost := strings.TrimPrefix(upstream.URL, "http://")
	if got.host != upstreamHost {
		t.Errorf("upstream Host = %q, want %q", got.host, upstreamHost)
	}
	if got.requestURI != "/v1/news/articles/a%2Fb?b=2&a=1&x=1;2" {
		t.Errorf("upstream RequestURI = %q", got.requestURI)
	}

	wantHeaders := map[string]string{
		"X-Axl-Install-Id":       "install-abc",
		"X-Axl-Platform":         "windows-x64",
		"X-Axl-Device-Class":     "desktop",
		"X-Axl-Launcher-Version": "2.0.0",
		"Accept-Language":        "zh-CN",
		"X-Client-Trace":         "trace-1",
		"X-Request-Id":           "req-fixed-1",
		"X-Forwarded-For":        "192.0.2.1",
		"X-Forwarded-Host":       "example.com",
		"X-Forwarded-Proto":      "http",
	}
	for key, want := range wantHeaders {
		if got := got.header.Get(key); got != want {
			t.Errorf("upstream header %s = %q, want %q", key, got, want)
		}
	}
	if got := got.header.Get("Forwarded"); got != "" {
		t.Errorf("upstream Forwarded = %q, want stripped", got)
	}
	if got := got.header.Get("X-Remove-Me"); got != "" {
		t.Errorf("upstream X-Remove-Me = %q, want stripped hop-by-hop header", got)
	}
	if got := got.header.Get("Connection"); got != "" {
		t.Errorf("upstream Connection = %q, want stripped", got)
	}
}

func TestProxyRedirectPassthroughAndPostBody(t *testing.T) {
	t.Parallel()

	t.Run("redirect is not followed", func(t *testing.T) {
		t.Parallel()
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://cdn.example/dist/file")
			w.WriteHeader(http.StatusFound)
		})
		h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Updates = upstream.URL
		}})
		rec := h.request(http.MethodGet, "/latest", nil, nil, "")
		if rec.Code != http.StatusFound {
			t.Fatalf("status = %d, want 302", rec.Code)
		}
		if got := rec.Header().Get("Location"); got != "https://cdn.example/dist/file" {
			t.Errorf("Location = %q", got)
		}
	})

	t.Run("post body and headers forwarded", func(t *testing.T) {
		t.Parallel()
		type recorded struct {
			method string
			body   string
			sig    string
			ctype  string
			path   string
		}
		recordedCh := make(chan recorded, 1)
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			recordedCh <- recorded{
				method: r.Method,
				body:   string(body),
				sig:    r.Header.Get("X-Hub-Signature-256"),
				ctype:  r.Header.Get("Content-Type"),
				path:   r.URL.Path,
			}
			w.WriteHeader(http.StatusNoContent)
		})
		h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Updates = upstream.URL
		}})
		payload := `{"ref":"refs/heads/main"}`
		rec := h.request(http.MethodPost, "/api/webhooks/github",
			map[string]string{
				"Content-Type":        "application/json",
				"X-Hub-Signature-256": "sha256=deadbeef",
			},
			strings.NewReader(payload), "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204; body=%s", rec.Code, rec.Body.String())
		}
		got := <-recordedCh
		if got.method != http.MethodPost || got.path != "/api/webhooks/github" {
			t.Errorf("upstream saw %s %s", got.method, got.path)
		}
		if got.body != payload {
			t.Errorf("upstream body = %q", got.body)
		}
		if got.sig != "sha256=deadbeef" {
			t.Errorf("upstream signature = %q", got.sig)
		}
		if got.ctype != "application/json" {
			t.Errorf("upstream content type = %q", got.ctype)
		}
	})
}

func TestRouteDispatchPerClass(t *testing.T) {
	t.Parallel()

	upstreamNames := []string{"announcements", "updates", "assets", "mirrors", "security", "news", "analytics"}
	servers := make(map[string]*httptest.Server, len(upstreamNames))
	for _, name := range upstreamNames {
		name := name
		servers[name] = newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Upstream-Seen", name)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, name+" "+r.Method+" "+r.URL.Path)
		})
	}

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Announcements = servers["announcements"].URL
		cfg.Upstreams.Updates = servers["updates"].URL
		cfg.Upstreams.Assets = servers["assets"].URL
		cfg.Upstreams.Mirrors = servers["mirrors"].URL
		cfg.Upstreams.Security = servers["security"].URL
		cfg.Upstreams.News = servers["news"].URL
		cfg.Upstreams.Analytics = servers["analytics"].URL
	}})

	adminHeaders := map[string]string{"Authorization": "Bearer admin-test-token"}
	cases := []struct {
		method  string
		path    string
		headers map[string]string
		want    string
	}{
		{http.MethodGet, "/api/public/announcements", nil, "announcements"},
		{http.MethodGet, "/v1/announcements", nil, "announcements"},
		{http.MethodPost, "/v1/admin/announcements", adminHeaders, "announcements"},
		{http.MethodPatch, "/v1/admin/announcements/a1", adminHeaders, "announcements"},
		{http.MethodPost, "/v1/admin/announcements/a1/publish", adminHeaders, "announcements"},
		{http.MethodPost, "/v1/admin/announcements/a1/withdraw", adminHeaders, "announcements"},
		{http.MethodGet, "/api/health", nil, "updates"},
		{http.MethodGet, "/latest", nil, "updates"},
		{http.MethodGet, "/api/versions", nil, "updates"},
		{http.MethodGet, "/api/versions/1.0.0", nil, "updates"},
		{http.MethodGet, "/api/downloads/latest", nil, "updates"},
		{http.MethodGet, "/api/downloads/1.0.0", nil, "updates"},
		{http.MethodOptions, "/api/downloads/1.0.0", nil, "updates"},
		{http.MethodGet, "/v1/updates/check", nil, "updates"},
		{http.MethodGet, "/v1/updates/notices", nil, "updates"},
		{http.MethodPost, "/v1/updates/recheck", nil, "updates"},
		{http.MethodGet, "/api/admin/foo", adminHeaders, "updates"},
		{http.MethodGet, "/v1/admin/versions", adminHeaders, "updates"},
		{http.MethodGet, "/v1/admin/min-supported/release/windows", adminHeaders, "updates"},
		{http.MethodPost, "/api/webhook/release", nil, "updates"},
		{http.MethodPost, "/api/webhooks/github", nil, "updates"},
		{http.MethodGet, "/dist/1.0.0/a.zip", nil, "assets"},
		{http.MethodHead, "/dist/1.0.0/a.zip", nil, "assets"},
		{http.MethodGet, "/dl/artifact-1", nil, "mirrors"},
		{http.MethodGet, "/v1/downloads/resolve", nil, "mirrors"},
		{http.MethodPost, "/v1/mirror-agent/heartbeat", nil, "mirrors"},
		{http.MethodGet, "/v1/security/feed", nil, "security"},
		{http.MethodGet, "/v1/admin/security/advisories", adminHeaders, "security"},
		{http.MethodGet, "/v1/news/feed", nil, "news"},
		{http.MethodGet, "/v1/news/articles/1", nil, "news"},
		{http.MethodGet, "/v1/admin/analytics/overview", adminHeaders, "analytics"},
	}

	for _, tc := range cases {
		rec := h.request(tc.method, tc.path, tc.headers, nil, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s %s status = %d, want 200; body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
			continue
		}
		if got := rec.Header().Get("X-Upstream-Seen"); got != tc.want {
			t.Errorf("%s %s routed to %q, want %q", tc.method, tc.path, got, tc.want)
		}
		if tc.method != http.MethodHead {
			wantBody := tc.want + " " + tc.method + " " + tc.path
			if got := rec.Body.String(); got != wantBody {
				t.Errorf("%s %s body = %q, want %q", tc.method, tc.path, got, wantBody)
			}
		}
	}
}

func TestCORSAndPreflight(t *testing.T) {
	t.Parallel()

	var announcementCalls, securityCalls, newsCalls, assetCalls atomic.Int32
	makeHandler := func(counter *atomic.Int32, extraHeader bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			if extraHeader {
				w.Header().Set("Access-Control-Allow-Origin", "https://upstream.example")
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "ok "+r.Method+" "+r.URL.Path)
		}
	}
	announcements := newUpstream(t, makeHandler(&announcementCalls, true))
	security := newUpstream(t, makeHandler(&securityCalls, true))
	news := newUpstream(t, makeHandler(&newsCalls, true))
	assets := newUpstream(t, makeHandler(&assetCalls, false))

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Announcements = announcements.URL
		cfg.Upstreams.Security = security.URL
		cfg.Upstreams.News = news.URL
		cfg.Upstreams.Assets = assets.URL
	}})

	corsPaths := []string{"/v1/announcements", "/api/public/announcements", "/v1/security/feed", "/v1/news/feed"}
	for _, path := range corsPaths {
		rec := h.request(http.MethodGet, path, nil, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, rec.Code)
		}
		values := rec.Header().Values("Access-Control-Allow-Origin")
		if len(values) != 1 || values[0] != "*" {
			t.Errorf("GET %s Access-Control-Allow-Origin = %v, want [*]", path, values)
		}
	}

	preflightPaths := []string{"/v1/announcements", "/v1/security/feed", "/v1/news/feed"}
	beforeAnnouncements := announcementCalls.Load()
	beforeSecurity := securityCalls.Load()
	beforeNews := newsCalls.Load()
	for _, path := range preflightPaths {
		rec := h.request(http.MethodOptions, path, map[string]string{
			"Origin":                         "https://app.example",
			"Access-Control-Request-Method":  "GET",
			"Access-Control-Request-Headers": "X-Axl-Install-Id, Content-Type",
			"X-Request-ID":                   "preflight-1",
		}, nil, "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("preflight %s status = %d, want 204; body=%s", path, rec.Code, rec.Body.String())
		}
		if rec.Body.Len() != 0 {
			t.Errorf("preflight %s body = %q, want empty", path, rec.Body.String())
		}
		checks := map[string]string{
			"Access-Control-Allow-Origin":  "*",
			"Access-Control-Allow-Methods": "GET, HEAD, OPTIONS",
			"Access-Control-Allow-Headers": "X-Axl-Install-Id, Content-Type",
			"Access-Control-Max-Age":       "86400",
			"X-Request-ID":                 "preflight-1",
		}
		for header, want := range checks {
			if got := rec.Header().Get(header); got != want {
				t.Errorf("preflight %s header %s = %q, want %q", path, header, got, want)
			}
		}
	}
	if announcementCalls.Load() != beforeAnnouncements ||
		securityCalls.Load() != beforeSecurity ||
		newsCalls.Load() != beforeNews {
		t.Error("preflight requests reached an upstream")
	}

	// Missing Access-Control-Request-Headers uses the default allow list.
	rec := h.request(http.MethodOptions, "/v1/news/feed", map[string]string{
		"Access-Control-Request-Method": "GET",
	}, nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("default preflight status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != defaultPreflightAllowHeaders {
		t.Errorf("default Allow-Headers = %q, want %q", got, defaultPreflightAllowHeaders)
	}

	// Unsafe (non-printable ASCII) requested headers fall back to the default.
	rec = h.request(http.MethodOptions, "/v1/news/feed", map[string]string{
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "bad\x7fvalue",
	}, nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unsafe preflight status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != defaultPreflightAllowHeaders {
		t.Errorf("unsafe Allow-Headers = %q, want default %q", got, defaultPreflightAllowHeaders)
	}

	// Non-preflight OPTIONS on a CORS class is proxied through.
	newsBefore := newsCalls.Load()
	rec = h.request(http.MethodOptions, "/v1/news/feed", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("non-preflight OPTIONS status = %d, want 200", rec.Code)
	}
	if newsCalls.Load() != newsBefore+1 {
		t.Error("non-preflight OPTIONS did not reach upstream")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("proxied OPTIONS ACAO = %q, want *", got)
	}

	// OPTIONS on assets.download is passed through, not answered as preflight.
	assetBefore := assetCalls.Load()
	rec = h.request(http.MethodOptions, "/dist/1.0.0/a.zip", map[string]string{
		"Access-Control-Request-Method": "GET",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("assets OPTIONS status = %d, want proxied 200", rec.Code)
	}
	if assetCalls.Load() != assetBefore+1 {
		t.Error("assets OPTIONS did not reach upstream")
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "" {
		t.Errorf("assets OPTIONS unexpectedly got Access-Control-Allow-Methods %q", got)
	}
	if !strings.Contains(rec.Body.String(), "OPTIONS /dist/1.0.0/a.zip") {
		t.Errorf("assets OPTIONS upstream body = %q", rec.Body.String())
	}
}

func TestAdminHeaderPresenceGate(t *testing.T) {
	t.Parallel()

	paths := []string{
		"/v1/admin/announcements",
		"/v1/admin/versions",
		"/v1/admin/analytics/overview",
		"/v1/admin/security/advisories",
	}

	for _, path := range paths {
		path := path
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			var seenAuth atomic.Value
			upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				seenAuth.Store(r.Header.Get("Authorization"))
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "admin-ok")
			})
			h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.Upstreams.Announcements = upstream.URL
				cfg.Upstreams.Updates = upstream.URL
				cfg.Upstreams.Analytics = upstream.URL
				cfg.Upstreams.Security = upstream.URL
			}})

			// Missing Authorization -> 401 envelope, upstream never called.
			rec := h.request(http.MethodGet, path, map[string]string{"X-Request-ID": "admin-missing"}, nil, "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("missing auth status = %d, want 401; body=%s", rec.Code, rec.Body.String())
			}
			env := decodeErrorEnvelope(t, rec)
			if env.Error.Code != "unauthorized" {
				t.Errorf("code = %q, want unauthorized", env.Error.Code)
			}
			if env.Error.RequestID != "admin-missing" || rec.Header().Get("X-Request-ID") != "admin-missing" {
				t.Errorf("request id mismatch: envelope=%q header=%q", env.Error.RequestID, rec.Header().Get("X-Request-ID"))
			}
			if rec.Header().Get("WWW-Authenticate") == "" {
				t.Error("missing WWW-Authenticate header")
			}
			if calls.Load() != 0 {
				t.Fatalf("upstream called %d times without Authorization", calls.Load())
			}

			// Malformed Authorization variants -> 401.
			for _, header := range []string{"Basic abc", "Bearer", "Bearer ", "Token abc"} {
				rec = h.request(http.MethodGet, path, map[string]string{"Authorization": header}, nil, "")
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("Authorization %q status = %d, want 401", header, rec.Code)
				}
			}
			if calls.Load() != 0 {
				t.Fatalf("upstream called %d times for malformed Authorization", calls.Load())
			}

			// Bearer header present -> passes through; upstream verifies the token.
			const token = "Bearer opaque-token-value"
			rec = h.request(http.MethodGet, path, map[string]string{
				"Authorization": token,
				"X-Request-ID":  "admin-ok-1",
			}, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("with auth status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			if got := rec.Body.String(); got != "admin-ok" {
				t.Errorf("body = %q", got)
			}
			if calls.Load() != 1 {
				t.Errorf("upstream calls = %d, want 1", calls.Load())
			}
			if got, _ := seenAuth.Load().(string); got != token {
				t.Errorf("upstream Authorization = %q, want %q", got, token)
			}
			if rec.Header().Get("X-Request-ID") != "admin-ok-1" {
				t.Errorf("X-Request-ID = %q", rec.Header().Get("X-Request-ID"))
			}
		})
	}
}

func TestCloudflareGate(t *testing.T) {
	t.Parallel()

	var assetCalls, securityCalls atomic.Int32
	assets := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		assetCalls.Add(1)
		_, _ = io.WriteString(w, "asset")
	})
	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		securityCalls.Add(1)
		_, _ = io.WriteString(w, "feed")
	})

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = true
		cfg.Upstreams.Assets = assets.URL
		cfg.Upstreams.Security = security.URL
	}})

	// Non-CF direct peer is denied.
	rec := h.request(http.MethodGet, "/dist/1.0.0/a.zip", map[string]string{"X-Request-ID": "cf-deny"}, nil, "192.0.2.10:5555")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-CF status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "cloudflare_only" {
		t.Errorf("code = %q, want cloudflare_only", env.Error.Code)
	}
	if env.Error.RequestID != "cf-deny" || rec.Header().Get("X-Request-ID") != "cf-deny" {
		t.Errorf("request id = %q / %q", env.Error.RequestID, rec.Header().Get("X-Request-ID"))
	}
	if assetCalls.Load() != 0 {
		t.Fatalf("assets upstream called %d times on denied request", assetCalls.Load())
	}

	// Spoofed X-Forwarded-For from an untrusted peer is ignored.
	rec = h.request(http.MethodGet, "/dist/1.0.0/a.zip", map[string]string{
		"X-Forwarded-For": "104.16.0.10",
	}, nil, "192.0.2.10:5555")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("untrusted spoofed XFF status = %d, want 403", rec.Code)
	}
	if assetCalls.Load() != 0 {
		t.Fatalf("assets upstream called on untrusted spoofed XFF")
	}

	// Direct Cloudflare peer is allowed.
	rec = h.request(http.MethodGet, "/dist/1.0.0/a.zip", nil, nil, "104.16.0.10:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("CF peer status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != "asset" {
		t.Errorf("body = %q", got)
	}
	if assetCalls.Load() != 1 {
		t.Fatalf("asset calls = %d, want 1", assetCalls.Load())
	}

	// A trusted proxy's X-Forwarded-For resolves to the Cloudflare client IP.
	rec = h.request(http.MethodGet, "/dist/1.0.0/a.zip", map[string]string{
		"X-Forwarded-For": "104.16.0.10",
	}, nil, "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("trusted proxy CF status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if assetCalls.Load() != 2 {
		t.Fatalf("asset calls = %d, want 2", assetCalls.Load())
	}

	// A trusted proxy forwarding a non-CF client IP is denied.
	rec = h.request(http.MethodGet, "/dist/1.0.0/a.zip", map[string]string{
		"X-Forwarded-For": "203.0.113.5",
	}, nil, "127.0.0.1:5555")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("trusted proxy non-CF status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if assetCalls.Load() != 2 {
		t.Fatalf("asset calls = %d, want 2", assetCalls.Load())
	}

	// The gate applies only to assets.download; other classes remain public.
	rec = h.request(http.MethodGet, "/v1/security/feed", nil, nil, "192.0.2.10:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("security feed with CF gate enabled status = %d, want 200", rec.Code)
	}
	if securityCalls.Load() != 1 {
		t.Fatalf("security calls = %d, want 1", securityCalls.Load())
	}

	// Disabled gate allows non-CF clients.
	hDisabled := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Assets = assets.URL
	}})
	rec = hDisabled.request(http.MethodGet, "/dist/1.0.0/a.zip", nil, nil, "192.0.2.10:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled gate status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if assetCalls.Load() != 3 {
		t.Fatalf("asset calls = %d, want 3", assetCalls.Load())
	}

	// Clearing trusted proxies makes a loopback peer's X-Forwarded-For
	// untrusted, so the resolved IP stays loopback and is denied.
	hNoTrust := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = true
		cfg.ServiceKit.TrustedProxyCIDRs = ""
		cfg.Upstreams.Assets = assets.URL
	}})
	rec = hNoTrust.request(http.MethodGet, "/dist/1.0.0/a.zip", map[string]string{
		"X-Forwarded-For": "104.16.0.10",
	}, nil, "127.0.0.1:5555")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no-trust proxy status = %d, want 403", rec.Code)
	}
}

func TestRateLimitIsolationAndKeys(t *testing.T) {
	t.Parallel()

	var updatesCalls, securityCalls, mirrorCalls atomic.Int32
	updates := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		updatesCalls.Add(1)
		_, _ = io.WriteString(w, "updates-ok")
	})
	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		securityCalls.Add(1)
		_, _ = io.WriteString(w, "security-ok")
	})
	mirrors := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		mirrorCalls.Add(1)
		_, _ = io.WriteString(w, "mirror-ok")
	})

	limits := DefaultRateLimits()
	limits.UpdatesCheck = RateLimit{RPS: 0.001, Burst: 1}
	limits.UpdatesPublic = RateLimit{RPS: 0.001, Burst: 2}
	limits.SecurityPublic = RateLimit{RPS: 0.001, Burst: 5}
	limits.DownloadsPublic = RateLimit{RPS: 0.001, Burst: 5}

	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Updates = updates.URL
			cfg.Upstreams.Security = security.URL
			cfg.Upstreams.Mirrors = mirrors.URL
		},
		appOpts: []Option{WithRateLimits(limits)},
	})

	const ipA = "192.0.2.50:1000"

	// First check for install-a is allowed and reports remaining quota.
	rec := h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Axl-Install-Id": "install-a",
		"X-Request-ID":     "rl-1",
	}, nil, ipA)
	if rec.Code != http.StatusOK {
		t.Fatalf("check #1 status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-RateLimit-Remaining"); got != "0" {
		t.Errorf("X-RateLimit-Remaining = %q, want 0", got)
	}
	if got := rec.Header().Get("X-Request-ID"); got != "rl-1" {
		t.Errorf("X-Request-ID = %q, want rl-1", got)
	}

	// Second check for the same install ID is denied with 429 + Retry-After.
	rec = h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Axl-Install-Id": "install-a",
		"X-Request-ID":     "rl-1",
	}, nil, ipA)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("check #2 status = %d, want 429; body=%s", rec.Code, rec.Body.String())
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "rate_limited" {
		t.Errorf("code = %q, want rate_limited", env.Error.Code)
	}
	if env.Error.RequestID != "rl-1" {
		t.Errorf("envelope request_id = %q", env.Error.RequestID)
	}
	retryAfter := rec.Header().Get("Retry-After")
	if seconds, err := strconv.Atoi(retryAfter); err != nil || seconds < 1 {
		t.Errorf("Retry-After = %q, want integer seconds >= 1", retryAfter)
	}

	// A different install ID behind the same IP has an independent bucket.
	rec = h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Axl-Install-Id": "install-b",
	}, nil, ipA)
	if rec.Code != http.StatusOK {
		t.Fatalf("install-b check status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// The same install ID from a different IP shares the install bucket.
	rec = h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Axl-Install-Id": "install-a",
	}, nil, "192.0.2.99:2000")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("install-a from other IP status = %d, want 429", rec.Code)
	}

	// Without X-Axl-Install-Id the check quota falls back to the real IP.
	rec = h.request(http.MethodGet, "/v1/updates/check", nil, nil, "192.0.2.51:1000")
	if rec.Code != http.StatusOK {
		t.Fatalf("IP-keyed check #1 status = %d, want 200", rec.Code)
	}
	rec = h.request(http.MethodGet, "/v1/updates/check", nil, nil, "192.0.2.51:1000")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("IP-keyed check #2 status = %d, want 429", rec.Code)
	}
	rec = h.request(http.MethodGet, "/v1/updates/check", nil, nil, "192.0.2.52:1000")
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP check status = %d, want 200", rec.Code)
	}

	// Check exhaustion never blocks other classes.
	rec = h.request(http.MethodGet, "/v1/security/feed", nil, nil, ipA)
	if rec.Code != http.StatusOK {
		t.Fatalf("security feed after check exhaustion status = %d, want 200", rec.Code)
	}
	rec = h.request(http.MethodGet, "/dl/artifact-1", nil, nil, ipA)
	if rec.Code != http.StatusOK {
		t.Fatalf("download after check exhaustion status = %d, want 200", rec.Code)
	}

	// Recheck shares the dedicated update-check quota, keyed by install ID.
	rec = h.request(http.MethodPost, "/v1/updates/recheck", map[string]string{
		"X-Axl-Install-Id": "install-a",
	}, nil, ipA)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("recheck install-a status = %d, want 429", rec.Code)
	}
	rec = h.request(http.MethodPost, "/v1/updates/recheck", map[string]string{
		"X-Axl-Install-Id": "install-recheck",
	}, nil, ipA)
	if rec.Code != http.StatusOK {
		t.Fatalf("recheck install-recheck status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// /latest uses the updates.public quota, independent of update checks.
	const ipB = "192.0.2.60:1000"
	for i := 0; i < 2; i++ {
		rec = h.request(http.MethodGet, "/latest", nil, nil, ipB)
		if rec.Code != http.StatusOK {
			t.Fatalf("/latest #%d status = %d, want 200", i+1, rec.Code)
		}
	}
	rec = h.request(http.MethodGet, "/latest", nil, nil, ipB)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("/latest #3 status = %d, want 429", rec.Code)
	}
	// Notices belong to updates.public, so the exhausted IP bucket is denied.
	rec = h.request(http.MethodGet, "/v1/updates/notices", nil, nil, ipB)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("notices after updates.public exhaustion status = %d, want 429", rec.Code)
	}
	// Exhausting updates.public does not block the dedicated check quota.
	rec = h.request(http.MethodGet, "/v1/updates/check", map[string]string{
		"X-Axl-Install-Id": "install-latest-independent",
	}, nil, ipB)
	if rec.Code != http.StatusOK {
		t.Fatalf("check after updates.public exhaustion status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	if securityCalls.Load() != 1 || mirrorCalls.Load() != 1 {
		t.Errorf("security calls=%d mirror calls=%d, want 1 each", securityCalls.Load(), mirrorCalls.Load())
	}
	if updatesCalls.Load() == 0 {
		t.Error("updates upstream was never called")
	}
}

func TestRateLimitDisabled(t *testing.T) {
	t.Parallel()

	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	limits := DefaultRateLimits()
	limits.UpdatesCheck = RateLimit{RPS: 0.001, Burst: 1}
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.RateLimitDisabled = true
			cfg.Upstreams.Updates = upstream.URL
		},
		appOpts: []Option{WithRateLimits(limits)},
	})
	for i := 0; i < 3; i++ {
		rec := h.request(http.MethodGet, "/v1/updates/check", map[string]string{
			"X-Axl-Install-Id": "install-disabled",
		}, nil, "192.0.2.70:1000")
		if rec.Code != http.StatusOK {
			t.Fatalf("request #%d status = %d, want 200 when rate limiting is disabled", i+1, rec.Code)
		}
		if got := rec.Header().Get("X-RateLimit-Remaining"); got != "" {
			t.Errorf("request #%d X-RateLimit-Remaining = %q, want absent", i+1, got)
		}
	}
}

func TestUpstreamUnconfigured(t *testing.T) {
	t.Parallel()

	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "should not be called")
	})
	analytics := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "should not be called")
	})
	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Security = ""  // explicitly disabled
		cfg.Upstreams.Analytics = "" // explicitly disabled
		cfg.Upstreams.News = security.URL
		cfg.Upstreams.Updates = analytics.URL
	}})

	rec := h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": "unconf-1"}, nil, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled upstream status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "upstream_unconfigured" {
		t.Errorf("code = %q, want upstream_unconfigured", env.Error.Code)
	}
	if env.Error.RequestID != "unconf-1" {
		t.Errorf("request_id = %q", env.Error.RequestID)
	}

	// Admin class with valid header still returns 503 when the upstream is disabled.
	rec = h.request(http.MethodGet, "/v1/admin/analytics/overview", map[string]string{
		"Authorization": "Bearer token",
	}, nil, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled analytics admin status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	env = decodeErrorEnvelope(t, rec)
	if env.Error.Code != "upstream_unconfigured" {
		t.Errorf("code = %q, want upstream_unconfigured", env.Error.Code)
	}

	// Admin class without a bearer header still fails auth first.
	rec = h.request(http.MethodGet, "/v1/admin/analytics/overview", nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled analytics admin without auth status = %d, want 401", rec.Code)
	}
}

func TestUpstreamDown502AndLogging(t *testing.T) {
	t.Parallel()

	t.Run("connection failure maps to 502 and logs details", func(t *testing.T) {
		t.Parallel()
		closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closed.URL
		closed.Close()

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		h := newHarness(t, harnessOptions{
			mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.Upstreams.Updates = closedURL
			},
			appOpts: []Option{WithLogger(logger)},
		})

		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "rid-502"}, nil, "")
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
		}
		env := decodeErrorEnvelope(t, rec)
		if env.Error.Code != "upstream_unavailable" {
			t.Errorf("code = %q, want upstream_unavailable", env.Error.Code)
		}
		if env.Error.RequestID != "rid-502" || rec.Header().Get("X-Request-ID") != "rid-502" {
			t.Errorf("request id = %q / %q", env.Error.RequestID, rec.Header().Get("X-Request-ID"))
		}
		body := rec.Body.String()
		if strings.Contains(body, closedURL) || strings.Contains(strings.ToLower(body), "dial") || strings.Contains(strings.ToLower(body), "refused") {
			t.Errorf("502 body leaked upstream details: %s", body)
		}

		logs := logBuf.String()
		for _, needle := range []string{
			`"msg":"gateway: upstream proxy error"`,
			`"request_id":"rid-502"`,
			`"route_class":"updates.public"`,
			`"upstream":"updates"`,
			`"error":`,
		} {
			if !strings.Contains(logs, needle) {
				t.Errorf("proxy error log missing %s: %s", needle, logs)
			}
		}
	})

	t.Run("no automatic retry", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			conn, _, err := hijacker.Hijack()
			if err == nil {
				_ = conn.Close()
			}
		})
		h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Updates = upstream.URL
		}})
		rec := h.request(http.MethodGet, "/latest", nil, nil, "")
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
		}
		if calls.Load() != 1 {
			t.Errorf("upstream calls = %d, want 1 (no retry)", calls.Load())
		}
	})
}

func TestUpstreamTimeout504(t *testing.T) {
	t.Parallel()

	t.Run("response header timeout", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })

		proxyCfg := DefaultProxyConfig()
		proxyCfg.ResponseHeaderTimeout = 30 * time.Millisecond
		proxyCfg.AssetsResponseHeaderTimeout = 30 * time.Millisecond
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
		h := newHarness(t, harnessOptions{
			mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.Upstreams.Updates = upstream.URL
			},
			appOpts: []Option{WithProxyConfig(proxyCfg), WithLogger(logger)},
		})

		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "rid-timeout"}, nil, "")
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want 504; body=%s", rec.Code, rec.Body.String())
		}
		env := decodeErrorEnvelope(t, rec)
		if env.Error.Code != "upstream_timeout" {
			t.Errorf("code = %q, want upstream_timeout", env.Error.Code)
		}
		if env.Error.RequestID != "rid-timeout" {
			t.Errorf("request_id = %q, want rid-timeout", env.Error.RequestID)
		}
		if strings.Contains(rec.Body.String(), upstream.URL) {
			t.Errorf("504 body leaked upstream URL: %s", rec.Body.String())
		}
		if !strings.Contains(logBuf.String(), `"request_id":"rid-timeout"`) {
			t.Errorf("timeout log missing request id: %s", logBuf.String())
		}
	})

	t.Run("request context deadline", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })

		h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.RequestTimeout = 30 * time.Millisecond
			cfg.Upstreams.Updates = upstream.URL
		}})

		rec := h.request(http.MethodGet, "/latest", map[string]string{"X-Request-ID": "rid-deadline"}, nil, "")
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want 504; body=%s", rec.Code, rec.Body.String())
		}
		env := decodeErrorEnvelope(t, rec)
		if env.Error.Code != "upstream_timeout" {
			t.Errorf("code = %q, want upstream_timeout", env.Error.Code)
		}
		if env.Error.RequestID != "rid-deadline" {
			t.Errorf("request_id = %q, want rid-deadline", env.Error.RequestID)
		}
	})
}

func TestPerClassRequestTimeout(t *testing.T) {
	t.Parallel()

	t.Run("non-streaming response delayed past timeout returns 504", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(150 * time.Millisecond):
			case <-release:
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "late-metadata")
		})
		t.Cleanup(func() { close(release) })

		proxyCfg := DefaultProxyConfig()
		proxyCfg.ResponseHeaderTimeout = 2 * time.Second
		proxyCfg.AssetsResponseHeaderTimeout = 2 * time.Second
		h := newHarness(t, harnessOptions{
			mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.RequestTimeout = 50 * time.Millisecond
				cfg.Upstreams.Security = upstream.URL
				cfg.Upstreams.Updates = upstream.URL
			},
			appOpts: []Option{WithProxyConfig(proxyCfg)},
		})

		for _, target := range []string{"/v1/security/feed", "/latest"} {
			rec := h.request(http.MethodGet, target, map[string]string{"X-Request-ID": "rid-per-class"}, nil, "")
			if rec.Code != http.StatusGatewayTimeout {
				t.Fatalf("GET %s status = %d, want 504; body=%s", target, rec.Code, rec.Body.String())
			}
			env := decodeErrorEnvelope(t, rec)
			if env.Error.Code != "upstream_timeout" {
				t.Errorf("GET %s code = %q, want upstream_timeout", target, env.Error.Code)
			}
			if env.Error.RequestID != "rid-per-class" {
				t.Errorf("GET %s request_id = %q, want rid-per-class", target, env.Error.RequestID)
			}
		}
	})

	t.Run("streaming classes outlive the general timeout", func(t *testing.T) {
		t.Parallel()
		const body = "chunk1-chunk2"
		handler := func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(150 * time.Millisecond)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "chunk1-")
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			time.Sleep(10 * time.Millisecond)
			_, _ = io.WriteString(w, "chunk2")
		}
		assets := newUpstream(t, handler)
		mirrors := newUpstream(t, handler)

		proxyCfg := DefaultProxyConfig()
		proxyCfg.ResponseHeaderTimeout = 2 * time.Second
		proxyCfg.AssetsResponseHeaderTimeout = 2 * time.Second
		h := newHarness(t, harnessOptions{
			mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.RequestTimeout = 50 * time.Millisecond
				cfg.Upstreams.Assets = assets.URL
				cfg.Upstreams.Mirrors = mirrors.URL
			},
			appOpts: []Option{WithProxyConfig(proxyCfg)},
		})

		cases := []string{"/dist/1.0.0/a.zip", "/dl/artifact-1"}
		for _, target := range cases {
			rec := h.request(http.MethodGet, target, map[string]string{"X-Request-ID": "rid-stream"}, nil, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200; body=%s", target, rec.Code, rec.Body.String())
			}
			if got := rec.Body.String(); got != body {
				t.Errorf("GET %s body = %q, want %q", target, got, body)
			}
			if got := rec.Header().Get("X-Request-ID"); got != "rid-stream" {
				t.Errorf("GET %s X-Request-ID = %q", target, got)
			}
		}
	})
}

func TestProxyFailureClassification(t *testing.T) {
	t.Parallel()

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()

	cases := []struct {
		name      string
		ctx       context.Context
		err       error
		want      string
		isTimeout bool
	}{
		{name: "context deadline", ctx: context.Background(), err: context.DeadlineExceeded, want: "context_deadline", isTimeout: true},
		{name: "request context deadline", ctx: deadlineCtx, err: errors.New("transport failed"), want: "context_deadline", isTimeout: true},
		{name: "context canceled", ctx: context.Background(), err: context.Canceled, want: "canceled"},
		{name: "request context canceled", ctx: cancelCtx, err: errors.New("transport failed"), want: "canceled"},
		{name: "transport timeout", ctx: context.Background(), err: timeoutError{}, want: "transport_timeout", isTimeout: true},
		{name: "transport error", ctx: context.Background(), err: errors.New("connection refused"), want: "transport_error"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/latest", nil).WithContext(tc.ctx)
			if got := classifyProxyFailure(req, tc.err); got != tc.want {
				t.Errorf("classifyProxyFailure = %q, want %q", got, tc.want)
			}
			if got := isUpstreamTimeout(req, tc.err); got != tc.isTimeout {
				t.Errorf("isUpstreamTimeout = %v, want %v", got, tc.isTimeout)
			}
		})
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestInternalAndUnknownReturn404(t *testing.T) {
	t.Parallel()

	var updatesCalls, newsCalls atomic.Int32
	updates := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		updatesCalls.Add(1)
		_, _ = io.WriteString(w, "updates")
	})
	news := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		newsCalls.Add(1)
		_, _ = io.WriteString(w, "news")
	})
	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Updates = updates.URL
		cfg.Upstreams.News = news.URL
	}})

	paths := []string{
		"/internal/health",
		"/internal/metrics",
		"/internal/anything/nested",
		"/unknown",
		"/v1/admin/security",
		"/api/public/announcements/extra",
	}
	for _, path := range paths {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := h.request(method, path, map[string]string{"X-Request-ID": "nf-1"}, nil, "")
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s status = %d, want 404; body=%s", method, path, rec.Code, rec.Body.String())
				continue
			}
			env := decodeErrorEnvelope(t, rec)
			if env.Error.Code != "not_found" {
				t.Errorf("%s %s code = %q, want not_found", method, path, env.Error.Code)
			}
			if env.Error.RequestID != "nf-1" || rec.Header().Get("X-Request-ID") != "nf-1" {
				t.Errorf("%s %s request id = %q / %q", method, path, env.Error.RequestID, rec.Header().Get("X-Request-ID"))
			}
		}
	}
	if updatesCalls.Load() != 0 || newsCalls.Load() != 0 {
		t.Errorf("unknown/internal paths reached upstreams: updates=%d news=%d", updatesCalls.Load(), newsCalls.Load())
	}

	// Method not allowed integration: 405 envelope + sorted Allow header.
	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/v1/news/feed", "GET, HEAD, OPTIONS"},
		{http.MethodDelete, "/latest", "GET, HEAD"},
		{http.MethodGet, "/api/webhooks/github", "POST"},
		{http.MethodPost, "/dist/1.0.0/a.zip", "GET, HEAD, OPTIONS"},
	}
	for _, tc := range cases {
		rec := h.request(tc.method, tc.path, map[string]string{"X-Request-ID": "mna-1"}, nil, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s status = %d, want 405; body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
			continue
		}
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Errorf("%s %s Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
		env := decodeErrorEnvelope(t, rec)
		if env.Error.Code != "method_not_allowed" {
			t.Errorf("%s %s code = %q", tc.method, tc.path, env.Error.Code)
		}
		if env.Error.RequestID != "mna-1" {
			t.Errorf("%s %s request id = %q", tc.method, tc.path, env.Error.RequestID)
		}
	}
	if updatesCalls.Load() != 0 || newsCalls.Load() != 0 {
		t.Error("405 requests reached upstreams")
	}
}

func TestHealthAndRequestID(t *testing.T) {
	t.Parallel()

	type seenRequestID struct {
		header string
	}
	var upstreamCalls atomic.Int32
	upstreamCh := make(chan seenRequestID, 8)
	security := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		upstreamCh <- seenRequestID{header: r.Header.Get(servicekit.HeaderRequestID)}
		w.Header().Set(servicekit.HeaderRequestID, "upstream-generated-id")
		_, _ = io.WriteString(w, "feed")
	})

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.ServiceKit.Version = "1.2.3"
		cfg.Upstreams.Security = security.URL
	}})

	// /healthz and /readyz are served by servicekit before the gateway wildcard.
	rec := h.request(http.MethodGet, "/healthz", map[string]string{"X-Request-ID": "health-req-1"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Request-ID"); got != "health-req-1" {
		t.Errorf("/healthz X-Request-ID = %q", got)
	}
	var health servicekit.HealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health.Status != "ok" || health.Service != "axl-gateway" || health.Version != "1.2.3" {
		t.Errorf("health = %+v", health)
	}

	rec = h.request(http.MethodGet, "/readyz", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/readyz status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("/readyz did not get a generated X-Request-ID")
	}
	var ready servicekit.ReadinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ready); err != nil {
		t.Fatalf("decode ready: %v", err)
	}
	if ready.Status != "ok" || ready.Service != "axl-gateway" {
		t.Errorf("ready = %+v", ready)
	}
	if upstreamCalls.Load() != 0 {
		t.Errorf("health endpoints hit upstream %d times", upstreamCalls.Load())
	}

	// Existing X-Request-ID is echoed to upstream and client; generated IDs match too.
	rec = h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": "echo-123"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("proxied status = %d", rec.Code)
	}
	if values := rec.Header().Values("X-Request-ID"); len(values) != 1 || values[0] != "echo-123" {
		t.Errorf("response X-Request-ID = %v, want [echo-123]", values)
	}
	if got := (<-upstreamCh).header; got != "echo-123" {
		t.Errorf("upstream X-Request-ID = %q, want echo-123", got)
	}

	rec = h.request(http.MethodGet, "/v1/security/feed", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("proxied generated status = %d", rec.Code)
	}
	generated := rec.Header().Get("X-Request-ID")
	if generated == "" {
		t.Fatal("generated X-Request-ID is empty")
	}
	if values := rec.Header().Values("X-Request-ID"); len(values) != 1 {
		t.Errorf("response X-Request-ID values = %v, want single value", values)
	}
	if got := (<-upstreamCh).header; got != generated {
		t.Errorf("upstream X-Request-ID = %q, want gateway generated %q", got, generated)
	}

	// Unsafe/oversized incoming ID is replaced with a generated one.
	invalid := strings.Repeat("a", 129)
	rec = h.request(http.MethodGet, "/v1/security/feed", map[string]string{"X-Request-ID": invalid}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("proxied invalid-id status = %d", rec.Code)
	}
	if got := rec.Header().Get("X-Request-ID"); got == "" || got == invalid {
		t.Errorf("invalid X-Request-ID was not replaced: %q", got)
	}
	_ = <-upstreamCh

	// Error envelopes carry the same request ID as the response header.
	rec = h.request(http.MethodGet, "/unknown", map[string]string{"X-Request-ID": "err-req-1"}, nil, "")
	if rec.Header().Get("X-Request-ID") != "err-req-1" {
		t.Errorf("404 X-Request-ID header = %q", rec.Header().Get("X-Request-ID"))
	}
	if env := decodeErrorEnvelope(t, rec); env.Error.RequestID != "err-req-1" {
		t.Errorf("404 envelope request_id = %q", env.Error.RequestID)
	}
}

func TestAccessLogRouteClass(t *testing.T) {
	t.Parallel()

	news := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "news")
	})
	var logBuf bytes.Buffer
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.News = news.URL
		},
		srvOpts: []servicekit.Option{servicekit.WithLogWriter(&logBuf)},
	})
	rec := h.request(http.MethodGet, "/v1/news/feed", map[string]string{"X-Request-ID": "log-1"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}

	var found bool
	for _, line := range strings.Split(strings.TrimSpace(logBuf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("access log line is not JSON: %q: %v", line, err)
		}
		if entry["msg"] == "request" && entry["path"] == "/v1/news/feed" {
			found = true
			if entry["route_class"] != "news.public" {
				t.Errorf("route_class = %v, want news.public", entry["route_class"])
			}
			if entry["request_id"] != "log-1" {
				t.Errorf("request_id = %v, want log-1", entry["request_id"])
			}
		}
	}
	if !found {
		t.Fatalf("access log entry for /v1/news/feed not found in %s", logBuf.String())
	}
}

func TestProxyForwardsResolvedClientIP(t *testing.T) {
	t.Parallel()

	gotXFF := make(chan string, 2)
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotXFF <- r.Header.Get("X-Forwarded-For")
		w.WriteHeader(http.StatusNoContent)
	})
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.News = upstream.URL
		},
	})

	// A trusted proxy hop (loopback) resolves the client from XFF; the
	// upstream must receive that resolved Cloudflare edge address, not the
	// proxy's own loopback address.
	rec := h.request(http.MethodGet, "/v1/news/feed", map[string]string{
		"X-Forwarded-For": "173.245.48.1",
	}, nil, "127.0.0.1:5555")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("trusted proxy status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if got := <-gotXFF; got != "173.245.48.1" {
		t.Errorf("upstream X-Forwarded-For = %q, want 173.245.48.1", got)
	}

	// An untrusted direct peer cannot spoof XFF; the upstream receives the
	// peer address.
	rec = h.request(http.MethodGet, "/v1/news/feed", map[string]string{
		"X-Forwarded-For": "173.245.48.1",
	}, nil, "192.0.2.7:5555")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("untrusted peer status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if got := <-gotXFF; got != "192.0.2.7" {
		t.Errorf("upstream X-Forwarded-For = %q, want 192.0.2.7", got)
	}
}
