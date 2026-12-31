// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus"
)

func TestMetricsEndpoint(t *testing.T) {
	cfg := testConfig()
	cfg.InternalAddr = "127.0.0.1:0"
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if s.Internal == nil {
		t.Fatal("Internal Echo instance should exist when InternalAddr is set")
	}
	s.Echo.GET("/items/:id", func(c *echo.Context) error {
		SetRouteClass(c, "update_check")
		return c.String(http.StatusOK, "ok")
	})

	if rec := doRequest(t, s.Handler(), http.MethodGet, "/items/7", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("public request status = %d", rec.Code)
	}
	if rec := doRequest(t, s.Handler(), http.MethodGet, "/missing", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing request status = %d", rec.Code)
	}

	rec := doRequest(t, s.Internal, http.MethodGet, "/metrics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d", rec.Code)
	}
	body := rec.Body.String()
	wants := []string{
		"go_goroutines",
		"process_",
		`http_requests_total{method="GET",route="/items/:id",route_class="update_check",service="test-service",status="200"} 1`,
		`http_requests_total{method="GET",route="not_found",route_class="other",service="test-service",status="404"} 1`,
		`http_request_duration_seconds_count{method="GET",route="/items/:id",route_class="update_check",service="test-service",status="200"} 1`,
		"http_request_duration_seconds_bucket{",
	}
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics output missing %q\n%s", want, body)
		}
	}
}

func TestMetricsNotOnPublicListener(t *testing.T) {
	s, _ := newTestServer(t)
	rec := doRequest(t, s.Handler(), http.MethodGet, "/metrics", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("public /metrics status = %d, want 404", rec.Code)
	}
	if env := decodeErrorEnvelope(t, rec); env.Error.Code != "not_found" {
		t.Errorf("code = %q, want not_found", env.Error.Code)
	}
}

func TestMetricsDisabled(t *testing.T) {
	s, _ := newTestServer(t, WithMetrics(false))
	if s.MetricsHandler() != nil || s.MetricsRegistry() != nil {
		t.Error("metrics handler/registry should be nil when metrics are disabled")
	}
	if err := s.RegisterCollector(prometheus.NewGauge(prometheus.GaugeOpts{Name: "x", Help: "x"})); err == nil {
		t.Error("RegisterCollector should fail when metrics are disabled")
	}

	cfg := testConfig()
	cfg.InternalAddr = "127.0.0.1:0"
	s2, err := New(cfg, WithLogWriter(io.Discard), WithMetrics(false))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rec := doRequest(t, s2.Internal, http.MethodGet, "/metrics", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("internal /metrics with metrics disabled = %d, want 404", rec.Code)
	}
}

func TestMetricsCustomCollectors(t *testing.T) {
	cfg := testConfig()
	cfg.InternalAddr = "127.0.0.1:0"
	registry := prometheus.NewRegistry()
	gauge := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "test_custom_gauge",
		Help: "Custom gauge registered via option.",
	})
	gauge.Set(7)

	s, err := New(cfg, WithLogWriter(io.Discard), WithMetricsRegistry(registry), WithCollectors(gauge))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if s.MetricsRegistry() != registry {
		t.Error("MetricsRegistry should return the supplied registry")
	}

	registered := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "test_registered_gauge",
		Help: "Custom gauge registered after New.",
	})
	registered.Set(3)
	if err := s.RegisterCollector(registered); err != nil {
		t.Fatalf("RegisterCollector: %v", err)
	}
	if err := s.RegisterCollector(registered); err == nil {
		t.Error("duplicate RegisterCollector should fail")
	}

	rec := httptest.NewRecorder()
	s.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("MetricsHandler status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"test_custom_gauge 7", "test_registered_gauge 3", "go_goroutines"} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q", want)
		}
	}
}

func TestMetricsSharedRegistry(t *testing.T) {
	registry := prometheus.NewRegistry()
	cfg := testConfig()
	cfg.InternalAddr = "127.0.0.1:0"

	s1, err := New(cfg, WithLogWriter(io.Discard), WithMetricsRegistry(registry))
	if err != nil {
		t.Fatalf("New s1: %v", err)
	}
	s2, err := New(cfg, WithLogWriter(io.Discard), WithMetricsRegistry(registry))
	if err != nil {
		t.Fatalf("New s2 on shared registry: %v", err)
	}

	if rec := doRequest(t, s1.Handler(), http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", rec.Code)
	}
	rec := doRequest(t, s2.Internal, http.MethodGet, "/metrics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape status = %d", rec.Code)
	}
	want := `http_requests_total{method="GET",route="/healthz",route_class="other",service="test-service",status="200"} 1`
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("shared registry missing %q\n%s", want, rec.Body.String())
	}
}

func TestMetricsMethodNotAllowedRoute(t *testing.T) {
	cfg := testConfig()
	cfg.InternalAddr = "127.0.0.1:0"
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if rec := doRequest(t, s.Handler(), http.MethodPost, "/healthz", nil, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	rec := doRequest(t, s.Internal, http.MethodGet, "/metrics", nil, nil)
	want := `http_requests_total{method="POST",route="/healthz",route_class="other",service="test-service",status="405"} 1`
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("metrics missing %q\n%s", want, rec.Body.String())
	}
}
