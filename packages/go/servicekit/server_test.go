// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func TestHealthz(t *testing.T) {
	s, _ := newTestServer(t)
	rec := doRequest(t, s.Handler(), http.MethodGet, "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	var got HealthResponse
	decodeJSON(t, rec, &got)
	want := HealthResponse{Status: "ok", Service: "test-service", Version: "1.2.3"}
	if got != want {
		t.Errorf("healthz = %+v, want %+v", got, want)
	}
	if rec.Header().Get(HeaderRequestID) == "" {
		t.Error("healthz response missing X-Request-ID")
	}
}

func TestReadyzNoChecks(t *testing.T) {
	s, _ := newTestServer(t)
	rec := doRequest(t, s.Handler(), http.MethodGet, "/readyz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got ReadinessResponse
	decodeJSON(t, rec, &got)
	if got.Status != "ok" || got.Service != "test-service" {
		t.Errorf("readyz = %+v", got)
	}
	if len(got.Checks) != 0 {
		t.Errorf("checks = %+v, want empty", got.Checks)
	}
}

func TestReadyzChecks(t *testing.T) {
	s, _ := newTestServer(t,
		WithReadinessCheck("db", func(ctx context.Context) error { return nil }),
		WithReadinessCheck("cache", func(ctx context.Context) error { return errors.New("connection refused") }),
	)
	rec := doRequest(t, s.Handler(), http.MethodGet, "/readyz", nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	var got ReadinessResponse
	decodeJSON(t, rec, &got)
	if got.Status != "unavailable" || got.Service != "test-service" {
		t.Errorf("readyz = %+v", got)
	}
	if got.Checks["db"].Status != "ok" {
		t.Errorf("db check = %+v", got.Checks["db"])
	}
	if got.Checks["cache"].Status != "error" || !strings.Contains(got.Checks["cache"].Error, "connection refused") {
		t.Errorf("cache check = %+v", got.Checks["cache"])
	}

	// Once the failing dependency recovers, readiness flips back to 200.
	s2, _ := newTestServer(t,
		WithReadinessCheck("db", func(ctx context.Context) error { return nil }),
		WithReadinessCheck("cache", func(ctx context.Context) error { return nil }),
	)
	rec = doRequest(t, s2.Handler(), http.MethodGet, "/readyz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthy status = %d, want 200", rec.Code)
	}
	var ok ReadinessResponse
	decodeJSON(t, rec, &ok)
	if ok.Status != "ok" || ok.Checks["db"].Status != "ok" || ok.Checks["cache"].Status != "ok" {
		t.Errorf("healthy readyz = %+v", ok)
	}
}

func TestReadyzTimeoutAndPanic(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	s, _ := newTestServer(t,
		WithReadinessTimeout(30*time.Millisecond),
		WithReadinessCheck("slow", func(ctx context.Context) error {
			<-block
			return nil
		}),
		WithReadinessCheck("panics", func(ctx context.Context) error {
			panic("check exploded")
		}),
		WithReadinessCheck("ok", func(ctx context.Context) error { return nil }),
	)

	start := time.Now()
	rec := doRequest(t, s.Handler(), http.MethodGet, "/readyz", nil, nil)
	elapsed := time.Since(start)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if elapsed > 2*time.Second {
		t.Errorf("readyz took %s, timeout was not enforced", elapsed)
	}
	var got ReadinessResponse
	decodeJSON(t, rec, &got)
	if got.Checks["slow"].Status != "error" || got.Checks["slow"].Error != "check timed out" {
		t.Errorf("slow check = %+v", got.Checks["slow"])
	}
	if got.Checks["panics"].Status != "error" || !strings.Contains(got.Checks["panics"].Error, "panicked") {
		t.Errorf("panics check = %+v", got.Checks["panics"])
	}
	if got.Checks["ok"].Status != "ok" {
		t.Errorf("ok check = %+v", got.Checks["ok"])
	}
}

func TestHealthRoutesDisabled(t *testing.T) {
	s, _ := newTestServer(t, WithHealthRoutes(false))
	for _, target := range []string{"/healthz", "/readyz"} {
		rec := doRequest(t, s.Handler(), http.MethodGet, target, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", target, rec.Code)
		}
		if env := decodeErrorEnvelope(t, rec); env.Error.Code != "not_found" {
			t.Errorf("%s code = %q", target, env.Error.Code)
		}
	}
}

func TestServerOptionValidation(t *testing.T) {
	cfg := testConfig()
	bad := []struct {
		name string
		opt  Option
	}{
		{"nil logger", WithLogger(nil)},
		{"nil log writer", WithLogWriter(nil)},
		{"empty check name", WithReadinessCheck("", func(context.Context) error { return nil })},
		{"nil check", WithReadinessCheck("db", nil)},
		{"duplicate check", WithReadinessCheck("db", func(context.Context) error { return nil })},
		{"zero readiness timeout", WithReadinessTimeout(0)},
		{"zero shutdown timeout", WithShutdownTimeout(-time.Second)},
		{"nil registry", WithMetricsRegistry(nil)},
		{"nil collector", WithCollectors(nil)},
		{"bad cloudflare cidr", WithCloudflareCIDRs("not-a-cidr")},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			opts := []Option{tc.opt}
			if tc.name == "duplicate check" {
				opts = []Option{
					WithReadinessCheck("db", func(context.Context) error { return nil }),
					tc.opt,
				}
			}
			if tc.name == "bad cloudflare cidr" {
				opts = append(opts, WithCloudflareOnly(true))
			}
			if _, err := New(cfg, opts...); err == nil {
				t.Fatalf("expected New to fail")
			}
		})
	}

	// Invalid config is rejected by New.
	badCfg := cfg
	badCfg.ServiceName = ""
	if _, err := New(badCfg); err == nil {
		t.Fatal("expected invalid config error")
	}
}

func TestServerAccessors(t *testing.T) {
	s, _ := newTestServer(t)
	if s.Handler() == nil {
		t.Error("Handler() is nil")
	}
	if s.InternalHandler() != nil {
		t.Error("InternalHandler() should be nil when InternalAddr is empty")
	}
	if s.Internal != nil {
		t.Error("Internal should be nil when InternalAddr is empty")
	}
	if s.Logger() == nil {
		t.Error("Logger() is nil")
	}
	if s.Config().ServiceName != "test-service" {
		t.Errorf("Config().ServiceName = %q", s.Config().ServiceName)
	}
	if s.PublicAddr() != nil || s.InternalAddr() != nil {
		t.Error("listener addresses should be nil before Start")
	}
}

func TestSecurityHeaders(t *testing.T) {
	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	s, _ := newTestServer(t)
	s.Echo.GET("/ok", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })
	for _, target := range []string{"/ok", "/missing"} {
		rec := doRequest(t, s.Handler(), http.MethodGet, target, nil, nil)
		for header, value := range want {
			if got := rec.Header().Get(header); got != value {
				t.Errorf("%s: %s = %q, want %q", target, header, got, value)
			}
		}
	}

	s2, _ := newTestServer(t, WithSecurityHeaders(false))
	s2.Echo.GET("/ok", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })
	rec := doRequest(t, s2.Handler(), http.MethodGet, "/ok", nil, nil)
	for header := range want {
		if got := rec.Header().Get(header); got != "" {
			t.Errorf("disabled security headers: %s = %q", header, got)
		}
	}
}

func TestCORSGlobal(t *testing.T) {
	s, _ := newTestServer(t, WithCORS(true))
	s.Echo.GET("/public", func(c *echo.Context) error { return c.String(http.StatusOK, "data") })

	rec := doRequest(t, s.Handler(), http.MethodGet, "/public", nil, map[string]string{"Origin": "https://example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
		t.Errorf("CORP = %q, want cross-origin", got)
	}
	if got := rec.Header().Get("Access-Control-Expose-Headers"); !strings.Contains(got, "ETag") {
		t.Errorf("Expose-Headers = %q", got)
	}

	rec = doRequest(t, s.Handler(), http.MethodOptions, "/public", nil, map[string]string{
		"Origin":                         "https://example.com",
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "If-None-Match",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("preflight body = %q, want empty", rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("preflight ACAO = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, HEAD, OPTIONS" {
		t.Errorf("preflight ACAM = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, "If-None-Match") || !strings.Contains(got, "Range") {
		t.Errorf("preflight ACAH = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "600" {
		t.Errorf("preflight Max-Age = %q", got)
	}
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
		t.Errorf("preflight CORP = %q", got)
	}

	// Preflight to an unknown path is still answered by the CORS middleware.
	rec = doRequest(t, s.Handler(), http.MethodOptions, "/unknown", nil, map[string]string{
		"Origin":                        "https://example.com",
		"Access-Control-Request-Method": "GET",
	})
	if rec.Code != http.StatusNoContent {
		t.Errorf("unknown preflight status = %d, want 204", rec.Code)
	}
}

func TestCORSHelperPerRoute(t *testing.T) {
	s, _ := newTestServer(t) // global CORS disabled
	s.Echo.GET("/cors", func(c *echo.Context) error {
		return c.String(http.StatusOK, "data")
	}, CORS())

	rec := doRequest(t, s.Handler(), http.MethodGet, "/cors", nil, map[string]string{"Origin": "https://example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("ACAO = %q, want *", got)
	}
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
		t.Errorf("CORP = %q, want cross-origin override", got)
	}

	rec = doRequest(t, s.Handler(), http.MethodGet, "/missing", nil, nil)
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Errorf("unrelated route CORP = %q, want same-origin", got)
	}
}

func TestCORSWithConfig(t *testing.T) {
	s, _ := newTestServer(t, WithCORSConfig(CORSConfig{
		AllowOrigin:  "https://app.example",
		AllowMethods: []string{http.MethodGet},
		MaxAge:       60,
	}))
	s.Echo.GET("/public", func(c *echo.Context) error { return c.String(http.StatusOK, "data") })
	rec := doRequest(t, s.Handler(), http.MethodOptions, "/public", nil, map[string]string{
		"Origin":                        "https://app.example",
		"Access-Control-Request-Method": "GET",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Errorf("ACAO = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET" {
		t.Errorf("ACAM = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "60" {
		t.Errorf("Max-Age = %q", got)
	}
}

type unknownLengthReader struct {
	r io.Reader
}

func (u unknownLengthReader) Read(p []byte) (int, error) {
	return u.r.Read(p)
}

func TestBodyLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBodyBytes = 16
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.POST("/upload", func(c *echo.Context) error {
		body, err := io.ReadAll(c.Request().Body)
		if err != nil {
			return err
		}
		return c.String(http.StatusOK, string(body))
	})

	// Exactly at the limit is accepted.
	rec := doRequest(t, s.Handler(), http.MethodPost, "/upload", strings.NewReader(strings.Repeat("a", 16)), nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 16 {
		t.Fatalf("at-limit request: status=%d body=%q", rec.Code, rec.Body.String())
	}

	// Declared Content-Length over the limit is rejected before the handler.
	rec = doRequest(t, s.Handler(), http.MethodPost, "/upload", strings.NewReader(strings.Repeat("a", 17)), nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request: status = %d, want 413", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "payload_too_large" {
		t.Errorf("code = %q, want payload_too_large", env.Error.Code)
	}

	// Body streamed without a Content-Length is cut off while reading.
	rec = doRequest(t, s.Handler(), http.MethodPost, "/upload", unknownLengthReader{r: strings.NewReader(strings.Repeat("a", 17))}, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked oversized request: status = %d, want 413", rec.Code)
	}
	env = decodeErrorEnvelope(t, rec)
	if env.Error.Code != "payload_too_large" {
		t.Errorf("chunked code = %q, want payload_too_large", env.Error.Code)
	}
}

func TestRequestTimeout(t *testing.T) {
	cfg := testConfig()
	cfg.RequestTimeout = 50 * time.Millisecond
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/fast", func(c *echo.Context) error {
		return c.String(http.StatusOK, "fast")
	})
	s.Echo.GET("/slow", func(c *echo.Context) error {
		<-c.Request().Context().Done()
		return c.Request().Context().Err()
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/fast", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "fast" {
		t.Fatalf("fast request: status=%d body=%q", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, s.Handler(), http.MethodGet, "/slow", nil, nil)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("slow request: status = %d, want 504", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "request_timeout" {
		t.Errorf("code = %q, want request_timeout", env.Error.Code)
	}
	if env.Error.Message != "request timed out" {
		t.Errorf("message = %q, want %q", env.Error.Message, "request timed out")
	}
}

func TestStartBindError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	cfg := testConfig()
	cfg.HTTPAddr = ln.Addr().String()
	cfg.InternalAddr = ""
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = s.Start(context.Background())
	if err == nil {
		t.Fatal("expected listen error for in-use address")
	}
	if !strings.Contains(err.Error(), "listen") {
		t.Errorf("error = %v, want listen error", err)
	}
}

func waitForHTTP(url string, client *http.Client) error {
	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = errors.New("status " + resp.Status)
		} else {
			lastErr = err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return lastErr
}

func TestGracefulShutdownViaRun(t *testing.T) {
	cfg := testConfig()
	cfg.InternalAddr = "127.0.0.1:0"
	pubLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen public: %v", err)
	}
	intLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		pubLn.Close()
		t.Fatalf("listen internal: %v", err)
	}

	var logs bytes.Buffer
	s, err := New(cfg, WithLogWriter(&logs), withListeners(pubLn, intLn))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	s.Echo.GET("/slow", func(c *echo.Context) error {
		close(entered)
		<-release
		return c.String(http.StatusOK, "done")
	})

	client := &http.Client{Timeout: 5 * time.Second}
	pubBase := "http://" + pubLn.Addr().String()
	internalURL := "http://" + intLn.Addr().String() + "/metrics"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(ctx) }()

	if err := waitForHTTP(pubBase+"/healthz", client); err != nil {
		t.Fatalf("public server not ready: %v", err)
	}
	if err := waitForHTTP(internalURL, client); err != nil {
		t.Fatalf("internal server not ready: %v", err)
	}
	if s.PublicAddr() == nil || s.PublicAddr().String() != pubLn.Addr().String() {
		t.Errorf("PublicAddr() = %v, want %v", s.PublicAddr(), pubLn.Addr())
	}
	if s.InternalAddr() == nil || s.InternalAddr().String() != intLn.Addr().String() {
		t.Errorf("InternalAddr() = %v, want %v", s.InternalAddr(), intLn.Addr())
	}
	if s.Internal == nil {
		t.Fatal("Internal Echo instance is nil")
	}

	type result struct {
		status int
		body   string
		err    error
	}
	slowCh := make(chan result, 1)
	go func() {
		resp, err := client.Get(pubBase + "/slow")
		if err != nil {
			slowCh <- result{err: err}
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		slowCh <- result{status: resp.StatusCode, body: string(body)}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow handler was not entered")
	}

	// Cancel the context (same path as SIGINT/SIGTERM through Run). Shutdown
	// must wait for the in-flight request rather than dropping it.
	cancel()
	close(release)

	select {
	case res := <-slowCh:
		if res.err != nil {
			t.Fatalf("in-flight request failed during shutdown: %v", res.err)
		}
		if res.status != http.StatusOK || res.body != "done" {
			t.Errorf("in-flight response = %d %q", res.status, res.body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request did not complete")
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}

	// Both listeners must be closed now.
	shortClient := &http.Client{Timeout: 200 * time.Millisecond}
	if _, err := shortClient.Get(pubBase + "/healthz"); err == nil {
		t.Error("public listener still accepting connections after shutdown")
	}
	if _, err := shortClient.Get(internalURL); err == nil {
		t.Error("internal listener still accepting connections after shutdown")
	}
}

func TestStartAndExplicitShutdown(t *testing.T) {
	pubLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s, err := New(testConfig(), WithLogWriter(io.Discard), withListeners(pubLn, nil))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Start(ctx) }()

	client := &http.Client{Timeout: 2 * time.Second}
	if err := waitForHTTP("http://"+pubLn.Addr().String()+"/healthz", client); err != nil {
		t.Fatalf("server not ready: %v", err)
	}

	// Starting twice is rejected.
	if err := s.Start(context.Background()); err == nil {
		t.Error("second Start should fail")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutdownCancel()
	if err := s.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Start returned error after external Shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start did not return after external Shutdown")
	}
	// Shutdown is idempotent.
	if err := s.Shutdown(context.Background()); err != nil {
		t.Errorf("second Shutdown: %v", err)
	}
}
