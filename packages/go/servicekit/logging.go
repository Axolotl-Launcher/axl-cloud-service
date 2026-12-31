// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
)

// RouteClassResolver derives a bounded-cardinality route class for a request
// (for example "update_check" or "download_fetch"). Returning "" falls back to
// the class attached with SetRouteClass.
type RouteClassResolver func(c *echo.Context) string

func parseLogLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// newJSONLogger builds the structured JSON logger for the service. The
// service name is attached as a base attribute, and version is attached when
// non-empty. Secrets from cfg are never logged.
func newJSONLogger(cfg Config, w io.Writer) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: parseLogLevel(cfg.LogLevel)})
	attrs := []any{"service", cfg.ServiceName}
	if cfg.Version != "" {
		attrs = append(attrs, "version", cfg.Version)
	}
	return slog.New(handler).With(attrs...)
}

// contextMiddleware attaches the server logger to the request context so
// package-level helpers such as WriteError can log with the service logger.
func (s *Server) contextMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Set(ctxKeyLogger, s.logger)
		return next(c)
	}
}

// accessLogMiddleware emits one structured access log line per request and
// renders handler/middleware errors through WriteError so status, byte count
// and error code are final before logging.
//
// Sensitive data is never logged: only the URL path (no query string), route
// pattern, resolved client IP, status, latency, response size, request ID and
// error code are recorded. Request bodies and credential headers are never
// read for logging.
func (s *Server) accessLogMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		start := s.now()
		err := next(c)

		var apiErr *APIError
		if err != nil {
			apiErr = WriteError(c, err)
		}

		elapsed := s.now().Sub(start)
		if elapsed < 0 {
			elapsed = 0
		}

		status := http.StatusOK
		var size int64
		if resp, uerr := echo.UnwrapResponse(c.Response()); uerr == nil {
			if resp.Status != 0 {
				status = resp.Status
			}
			size = resp.Size
		} else if apiErr != nil {
			status = apiErr.Status
		} else if err != nil {
			_, status = echo.ResolveResponseStatus(c.Response(), err)
		}

		errorCode := ErrorCode(c)
		if apiErr != nil {
			errorCode = apiErr.Code
		}
		s.logAccess(c, status, size, elapsed, errorCode)
		return nil
	}
}

func (s *Server) logAccess(c *echo.Context, status int, size int64, elapsed time.Duration, errorCode string) {
	req := c.Request()
	method := ""
	path := ""
	if req != nil {
		method = req.Method
		if req.URL != nil {
			// Path only: query strings may contain tokens or other secrets.
			path = truncateLogValue(req.URL.Path, 1024)
		}
	}

	attrs := []slog.Attr{
		slog.String("method", method),
		slog.String("path", path),
		slog.String("route", routePattern(c)),
	}
	if class := s.routeClass(c); class != "" {
		attrs = append(attrs, slog.String("route_class", class))
	}
	attrs = append(attrs,
		slog.Int("status", status),
		slog.Float64("latency_ms", float64(elapsed.Microseconds())/1000.0),
		slog.Int64("response_bytes", size),
		slog.String("request_id", RequestID(c)),
		slog.String("client_ip", RealIP(c)),
	)
	if errorCode != "" {
		attrs = append(attrs, slog.String("error_code", errorCode))
	}

	level := slog.LevelInfo
	switch {
	case status >= 500:
		level = slog.LevelError
	case status >= 400:
		level = slog.LevelWarn
	}
	s.logger.LogAttrs(requestContext(c), level, "request", attrs...)
}

func truncateLogValue(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
