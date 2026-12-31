// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metric names exposed on the internal /metrics listener.
const (
	MetricHTTPRequestsTotal   = "http_requests_total"
	MetricHTTPRequestDuration = "http_request_duration_seconds"
)

// RouteClassOther is the route_class label value used when no route class is
// resolvable or attached for a request.
const RouteClassOther = "other"

var httpMetricLabels = []string{"service", "method", "route", "route_class", "status"}

type httpMetrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

func (s *Server) setupMetrics(reg *prometheus.Registry, extra []prometheus.Collector) error {
	if err := registerIgnoringDuplicate(reg, collectors.NewGoCollector()); err != nil {
		return fmt.Errorf("register Go collector: %w", err)
	}
	if err := registerIgnoringDuplicate(reg, collectors.NewProcessCollector(collectors.ProcessCollectorOpts{})); err != nil {
		return fmt.Errorf("register process collector: %w", err)
	}

	requests, err := registerCounterVec(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricHTTPRequestsTotal,
		Help: "Total number of HTTP requests handled by the service.",
	}, httpMetricLabels))
	if err != nil {
		return err
	}
	duration, err := registerHistogramVec(reg, prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    MetricHTTPRequestDuration,
		Help:    "HTTP request duration in seconds.",
		Buckets: prometheus.DefBuckets,
	}, httpMetricLabels))
	if err != nil {
		return err
	}
	s.metrics = &httpMetrics{requests: requests, duration: duration}

	for _, collector := range extra {
		if collector == nil {
			continue
		}
		if err := reg.Register(collector); err != nil {
			return fmt.Errorf("register custom collector: %w", err)
		}
	}

	s.metricsHandler = promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	return nil
}

func registerIgnoringDuplicate(reg *prometheus.Registry, c prometheus.Collector) error {
	if err := reg.Register(c); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			return nil
		}
		return err
	}
	return nil
}

func registerCounterVec(reg *prometheus.Registry, vec *prometheus.CounterVec) (*prometheus.CounterVec, error) {
	if err := reg.Register(vec); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			if existing, ok := are.ExistingCollector.(*prometheus.CounterVec); ok {
				return existing, nil
			}
		}
		return nil, fmt.Errorf("register %s: %w", MetricHTTPRequestsTotal, err)
	}
	return vec, nil
}

func registerHistogramVec(reg *prometheus.Registry, vec *prometheus.HistogramVec) (*prometheus.HistogramVec, error) {
	if err := reg.Register(vec); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			if existing, ok := are.ExistingCollector.(*prometheus.HistogramVec); ok {
				return existing, nil
			}
		}
		return nil, fmt.Errorf("register %s: %w", MetricHTTPRequestDuration, err)
	}
	return vec, nil
}

// RegisterCollector registers a custom Prometheus collector on the server's
// registry. It returns an error when metrics are disabled or the collector is
// already registered.
func (s *Server) RegisterCollector(c prometheus.Collector) error {
	if s == nil || s.registry == nil {
		return errors.New("servicekit: metrics are disabled")
	}
	if c == nil {
		return errors.New("servicekit: collector must not be nil")
	}
	return s.registry.Register(c)
}

// MetricsRegistry returns the Prometheus registry used by the server, or nil
// when metrics are disabled.
func (s *Server) MetricsRegistry() *prometheus.Registry {
	if s == nil {
		return nil
	}
	return s.registry
}

// MetricsHandler returns the Prometheus HTTP handler exposed on the internal
// listener at /metrics, or nil when metrics are disabled.
func (s *Server) MetricsHandler() http.Handler {
	if s == nil {
		return nil
	}
	return s.metricsHandler
}

func (s *Server) metricsMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	if s.metrics == nil {
		return next
	}
	return func(c *echo.Context) error {
		start := s.now()
		err := next(c)

		status := http.StatusOK
		if resp, uerr := echo.UnwrapResponse(c.Response()); uerr == nil && resp.Status != 0 {
			status = resp.Status
		} else if err != nil {
			_, status = echo.ResolveResponseStatus(c.Response(), err)
		}

		elapsed := s.now().Sub(start)
		if elapsed < 0 {
			elapsed = 0
		}
		route := routePattern(c)
		class := s.routeClass(c)
		if class == "" {
			class = RouteClassOther
		}
		method := ""
		if req := c.Request(); req != nil {
			method = req.Method
		}
		labels := []string{s.cfg.ServiceName, method, route, class, strconv.Itoa(status)}
		s.metrics.requests.WithLabelValues(labels...).Inc()
		s.metrics.duration.WithLabelValues(labels...).Observe(elapsed.Seconds())
		return err
	}
}

// routePattern returns a bounded-cardinality route identifier: the matched
// route pattern, or a synthetic name for unmatched requests.
func routePattern(c *echo.Context) string {
	if c == nil {
		return "unmatched"
	}
	if p := c.Path(); p != "" {
		return p
	}
	info := c.RouteInfo()
	switch info.Name {
	case echo.NotFoundRouteName:
		return "not_found"
	case echo.MethodNotAllowedRouteName:
		return "method_not_allowed"
	default:
		return "unmatched"
	}
}

func (s *Server) routeClass(c *echo.Context) string {
	if s.routeClassResolver != nil {
		if class := strings.TrimSpace(s.routeClassResolver(c)); class != "" {
			return class
		}
	}
	return strings.TrimSpace(RouteClass(c))
}
