// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func parseLogLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	raw := bytes.TrimSpace(buf.Bytes())
	if len(raw) == 0 {
		return lines
	}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("invalid JSON log line %q: %v", line, err)
		}
		lines = append(lines, entry)
	}
	return lines
}

func findLogEntry(t *testing.T, lines []map[string]any, msg string, path string) map[string]any {
	t.Helper()
	for _, entry := range lines {
		if entry["msg"] != msg {
			continue
		}
		if path != "" {
			if p, _ := entry["path"].(string); p != path {
				continue
			}
		}
		return entry
	}
	t.Fatalf("log entry msg=%q path=%q not found in %v", msg, path, lines)
	return nil
}

func TestAccessLogFields(t *testing.T) {
	s, logs := newTestServer(t)
	s.Echo.GET("/items/:id", func(c *echo.Context) error {
		return c.String(http.StatusOK, "hello")
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/items/42?token=querysecret", nil, map[string]string{
		"Authorization": "Bearer authsecret",
		"Cookie":        "session=cookiesecret",
		"X-Request-ID":  "req-log-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	raw := logs.String()
	for _, secret := range []string{"querysecret", "authsecret", "cookiesecret", "Authorization", "Cookie", "token="} {
		if strings.Contains(raw, secret) {
			t.Errorf("access log leaked %q: %s", secret, raw)
		}
	}

	lines := parseLogLines(t, logs)
	if len(lines) != 1 {
		t.Fatalf("log lines = %d, want 1: %s", len(lines), raw)
	}
	entry := lines[0]
	checks := map[string]any{
		"msg":            "request",
		"level":          "INFO",
		"service":        "test-service",
		"version":        "1.2.3",
		"method":         "GET",
		"path":           "/items/42",
		"route":          "/items/:id",
		"status":         float64(http.StatusOK),
		"response_bytes": float64(5),
		"request_id":     "req-log-1",
		"client_ip":      "192.0.2.1",
	}
	for key, want := range checks {
		if got := entry[key]; got != want {
			t.Errorf("log %s = %v (%T), want %v (%T)", key, got, got, want, want)
		}
	}
	if latency, ok := entry["latency_ms"].(float64); !ok || latency < 0 {
		t.Errorf("latency_ms = %v, want non-negative number", entry["latency_ms"])
	}
	if _, ok := entry["route_class"]; ok {
		t.Errorf("route_class should be omitted when unresolved: %v", entry["route_class"])
	}
	if _, ok := entry["error_code"]; ok {
		t.Errorf("error_code should be omitted on success: %v", entry["error_code"])
	}
	// Config secrets never appear in any log line.
	for _, secret := range []string{"admin-secret", "service-secret", "webhook-secret"} {
		if strings.Contains(raw, secret) {
			t.Errorf("access log leaked config secret %q", secret)
		}
	}
}

func TestAccessLogErrorLevels(t *testing.T) {
	s, logs := newTestServer(t)
	s.Echo.GET("/bad", func(c *echo.Context) error {
		return BadRequest("bad_input", "nope")
	})
	s.Echo.GET("/boom", func(c *echo.Context) error {
		return errors.New("underlying db failure")
	})

	doRequest(t, s.Handler(), http.MethodGet, "/missing", nil, nil)
	doRequest(t, s.Handler(), http.MethodGet, "/bad", nil, nil)
	doRequest(t, s.Handler(), http.MethodGet, "/boom", nil, nil)

	lines := parseLogLines(t, logs)

	notFound := findLogEntry(t, lines, "request", "/missing")
	if notFound["level"] != "WARN" || notFound["status"] != float64(http.StatusNotFound) {
		t.Errorf("404 access log = %v", notFound)
	}
	if notFound["error_code"] != "not_found" || notFound["route"] != "not_found" {
		t.Errorf("404 access log fields = %v", notFound)
	}

	bad := findLogEntry(t, lines, "request", "/bad")
	if bad["level"] != "WARN" || bad["status"] != float64(http.StatusBadRequest) || bad["error_code"] != "bad_input" {
		t.Errorf("400 access log = %v", bad)
	}

	boom := findLogEntry(t, lines, "request", "/boom")
	if boom["level"] != "ERROR" || boom["status"] != float64(http.StatusInternalServerError) {
		t.Errorf("500 access log = %v", boom)
	}
	if boom["error_code"] != "internal_error" {
		t.Errorf("500 error_code = %v", boom["error_code"])
	}
	serverErr := findLogEntry(t, lines, "http server error", "/boom")
	if !strings.Contains(serverErr["error"].(string), "underlying db failure") {
		t.Errorf("server error log = %v", serverErr)
	}
	if serverErr["level"] != "ERROR" || serverErr["request_id"] == "" {
		t.Errorf("server error log fields = %v", serverErr)
	}
}

func TestAccessLogRouteClass(t *testing.T) {
	s, logs := newTestServer(t, WithRouteClassResolver(func(c *echo.Context) string {
		if c.Path() == "/resolved" {
			return "download_fetch"
		}
		return ""
	}))
	s.Echo.GET("/resolved", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})
	s.Echo.GET("/attached", func(c *echo.Context) error {
		SetRouteClass(c, "security_fetch")
		return c.String(http.StatusOK, "ok")
	})

	doRequest(t, s.Handler(), http.MethodGet, "/resolved", nil, nil)
	doRequest(t, s.Handler(), http.MethodGet, "/attached", nil, nil)

	lines := parseLogLines(t, logs)
	if got := findLogEntry(t, lines, "request", "/resolved")["route_class"]; got != "download_fetch" {
		t.Errorf("resolved route_class = %v", got)
	}
	if got := findLogEntry(t, lines, "request", "/attached")["route_class"]; got != "security_fetch" {
		t.Errorf("attached route_class = %v", got)
	}
}

func TestAccessLogDeterministicLatency(t *testing.T) {
	var buf bytes.Buffer
	base := time.Unix(1_700_000_000, 0)
	calls := 0
	clock := func() time.Time {
		calls++
		return base.Add(time.Duration(calls) * 25 * time.Millisecond)
	}
	s, err := New(testConfig(), WithLogWriter(&buf), withClock(clock))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/ok", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/ok", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	entry := findLogEntry(t, parseLogLines(t, &buf), "request", "/ok")
	if got := entry["latency_ms"]; got != float64(25) {
		t.Errorf("latency_ms = %v, want 25", got)
	}
}

func TestAccessLogRespectsLogLevel(t *testing.T) {
	cfg := testConfig()
	cfg.LogLevel = "error"
	var buf bytes.Buffer
	s, err := New(cfg, WithLogWriter(&buf))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/ok", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })
	s.Echo.GET("/boom", func(c *echo.Context) error { return errors.New("kaboom") })

	doRequest(t, s.Handler(), http.MethodGet, "/ok", nil, nil)
	doRequest(t, s.Handler(), http.MethodGet, "/missing", nil, nil)
	if buf.Len() != 0 {
		t.Errorf("info/warn logs should be filtered at error level, got: %s", buf.String())
	}

	doRequest(t, s.Handler(), http.MethodGet, "/boom", nil, nil)
	lines := parseLogLines(t, &buf)
	if len(lines) == 0 {
		t.Fatal("expected error logs for 500 response")
	}
	hasAccess := false
	for _, line := range lines {
		if line["level"] != "ERROR" {
			t.Errorf("unexpected non-error log at error level: %v", line)
		}
		if line["msg"] == "request" && line["path"] == "/boom" {
			hasAccess = true
		}
	}
	if !hasAccess {
		t.Errorf("missing 500 access log entry: %v", lines)
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"info":    slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"error":   slog.LevelError,
		"WARN":    slog.LevelWarn,
		"unknown": slog.LevelInfo,
	}
	for input, want := range cases {
		if got := parseLogLevel(input); got != want {
			t.Errorf("parseLogLevel(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestWithLoggerCustom(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s, err := New(testConfig(), WithLogger(logger))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/ok", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })
	rec := doRequest(t, s.Handler(), http.MethodGet, "/ok", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(buf.String(), `"msg":"request"`) {
		t.Errorf("custom logger did not receive access log: %s", buf.String())
	}
}
