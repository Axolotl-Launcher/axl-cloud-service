// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const (
	testAdminToken   = "test-admin-token"
	testServiceToken = "test-service-token"
	testRawToken     = "test-raw-token"
	testIPSecret     = "test-ip-hash-secret"
)

type testEnv struct {
	t           *testing.T
	store       *store.MemoryStore
	handler     *Handler
	server      *servicekit.Server
	httpHandler http.Handler
	now         time.Time
	opts        Options
}

func defaultOptions() Options {
	return Options{
		ServiceToken:     testServiceToken,
		AdminToken:       testAdminToken,
		RawToken:         testRawToken,
		IPHashSecret:     []byte(testIPSecret),
		MaxEventAgeDays:  7,
		RawRetentionDays: 14,
	}
}

func newTestEnv(t *testing.T, customize func(*Options)) *testEnv {
	t.Helper()
	return newTestEnvWithConfig(t, customize, nil)
}

func newTestEnvWithConfig(t *testing.T, customize func(*Options), customizeCfg func(*servicekit.Config)) *testEnv {
	t.Helper()
	now := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	env := &testEnv{t: t, now: now}
	env.store = store.NewMemoryStoreWithClock(func() time.Time { return env.now })
	opts := defaultOptions()
	if customize != nil {
		customize(&opts)
	}
	opts.Now = func() time.Time { return env.now }
	env.opts = opts

	cfg := servicekit.DefaultConfig("axl-analytics-test")
	cfg.LogLevel = "error"
	cfg.AdminToken = opts.AdminToken
	if customizeCfg != nil {
		customizeCfg(&cfg)
	}
	srv, err := servicekit.New(cfg,
		servicekit.WithLogWriter(io.Discard),
		servicekit.WithAccessLog(false),
		servicekit.WithMetrics(false),
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return env.store.Ping(ctx)
		}),
	)
	if err != nil {
		t.Fatalf("servicekit.New: %v", err)
	}
	opts.Auth = srv
	handler, err := Register(srv.Echo, env.store, opts)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	env.server = srv
	env.handler = handler
	env.httpHandler = srv.Handler()
	return env
}

func (e *testEnv) request(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.httpHandler.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) postEvents(body, token string) *httptest.ResponseRecorder {
	e.t.Helper()
	headers := map[string]string{}
	if token != "" {
		headers["X-Service-Token"] = token
	}
	return e.request(http.MethodPost, "/internal/events", body, headers)
}

func (e *testEnv) ingest(t *testing.T, events []map[string]any) ingestResponse {
	t.Helper()
	data, err := json.Marshal(map[string]any{"events": events})
	if err != nil {
		t.Fatalf("marshal events: %v", err)
	}
	rec := e.postEvents(string(data), testServiceToken)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp ingestResponse
	decodeJSON(t, rec, &resp)
	if resp.Accepted != len(events) || resp.Rejected != 0 {
		t.Fatalf("ingest response = %+v, want accepted=%d rejected=0", resp, len(events))
	}
	return resp
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode JSON %q: %v", rec.Body.String(), err)
	}
}

func errorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) servicekit.ErrorEnvelope {
	t.Helper()
	var env servicekit.ErrorEnvelope
	decodeJSON(t, rec, &env)
	return env
}

func adminHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer " + testAdminToken}
}

func rawHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer " + testRawToken}
}

func reportEvents() []map[string]any {
	return []map[string]any{
		{
			"occurred_at": "2027-01-01T10:00:00Z", "service": "updates", "route_class": "update_check",
			"outcome": "ok", "status": 200, "latency_ms": 100, "bytes": 1000, "source": "auto",
			"launcher_version": "1.9.4", "channel": "stable", "platform": "windows", "arch": "x64",
			"package_kind": "installer", "user_agent": "AxolotlLauncher/1.9.4 (Windows NT 10.0; Win64; x64)",
			"client_ip": "1.1.1.1", "install_id": "inst-1", "request_id": "r1",
		},
		{
			"occurred_at": "2027-01-01T11:00:00Z", "service": "updates", "route_class": "update_check",
			"outcome": "error", "status": 500, "latency_ms": 300, "bytes": 0, "source": "auto",
			"launcher_version": "1.9.4", "channel": "stable", "platform": "windows", "arch": "x64",
			"package_kind": "installer", "user_agent": "AxolotlLauncher/1.9.4 (Windows NT 10.0; Win64; x64)",
			"client_ip": "1.1.1.1", "install_id": "inst-1", "request_id": "r2", "error_code": "E1",
			"inconsistency_reasons": []string{"manual_flag"},
		},
		{
			"occurred_at": "2027-01-01T12:00:00Z", "service": "assets", "route_class": "download_resolve",
			"outcome": "ok", "status": 200, "latency_ms": 50, "bytes": 200, "source": "website",
			"launcher_version": "1.9.4", "channel": "stable", "platform": "windows", "arch": "x64",
			"package_kind": "archive", "user_agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
			"client_ip": "2.2.2.2", "install_id": "inst-2", "request_id": "r3",
		},
		{
			"occurred_at": "2027-01-01T13:00:00Z", "service": "security", "route_class": "security_fetch",
			"outcome": "not_modified", "status": 304, "bytes": 0, "source": "auto",
			"user_agent": "curl/8.5.0", "client_ip": "2.2.2.2", "request_id": "r4",
		},
		{
			"occurred_at": "2027-01-02T09:00:00Z", "service": "updates", "route_class": "update_check",
			"outcome": "ok", "status": 200, "latency_ms": 200, "bytes": 500, "source": "manual",
			"launcher_version": "1.8.0", "channel": "beta", "platform": "linux", "arch": "arm64",
			"package_kind": "deb", "user_agent": "AxolotlLauncher/1.8.0 (X11; Linux x86_64)",
			"client_ip": "1.1.1.1", "install_id": "inst-3", "request_id": "r5",
		},
		{
			"occurred_at": "2027-01-02T10:00:00Z", "service": "updates", "route_class": "update_check",
			"outcome": "ok", "status": 200, "latency_ms": 400, "bytes": 1000, "source": "auto",
			"launcher_version": "1.9.4", "channel": "stable", "platform": "windows", "arch": "x64",
			"package_kind": "installer", "user_agent": "AxolotlLauncher/1.9.4 (Windows NT 10.0; Win64; x64)",
			"client_ip": "3.3.3.3", "install_id": "inst-4", "request_id": "r6",
		},
		{
			"occurred_at": "2027-01-02T11:00:00Z", "service": "assets", "route_class": "download_fetch",
			"outcome": "ok", "status": 200, "bytes": 2000, "source": "mirror",
			"launcher_version": "1.9.4", "channel": "stable", "platform": "windows", "arch": "x64",
			"package_kind": "archive", "user_agent": "Go-http-client/1.1",
			"client_ip": "2.2.2.2", "request_id": "r7",
		},
		{
			"occurred_at": "2027-01-02T12:00:00Z", "service": "updates", "route_class": "update_check",
			"outcome": "error", "status": 503, "latency_ms": 150, "bytes": 0, "source": "auto",
			"launcher_version": "1.9.4", "channel": "stable", "platform": "windows", "arch": "x64",
			"package_kind": "installer", "user_agent": "AxolotlLauncher/1.9.4 (Windows NT 10.0; Win64; x64)",
			"request_id": "r8",
		},
	}
}
