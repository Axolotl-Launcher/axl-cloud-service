// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api wires the assets blob service into Echo: the public /dist
// distribution route and the internal service-to-service release management
// endpoints.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// DefaultGitHubRepo is the legacy GitHub repository used for 302 fallbacks.
const DefaultGitHubRepo = "Axolotl-Launcher/Axolotl"

// Options configures the HTTP layer.
type Options struct {
	ServiceToken          string
	CloudflareOnly        bool
	ReadOnly              bool
	AllowRevokedDownloads bool
	GitHubRepo            string
	DistServer            string
}

// Handler owns the registered routes.
type Handler struct {
	svc  *blob.Service
	opts Options
}

// Register mounts the assets routes on e. Internal routes require the service
// bearer token when configured; /dist is optionally gated to Cloudflare
// clients.
func Register(e *echo.Echo, svc *blob.Service, opts Options) *Handler {
	if strings.TrimSpace(opts.GitHubRepo) == "" {
		opts.GitHubRepo = DefaultGitHubRepo
	}
	opts.DistServer = strings.TrimRight(strings.TrimSpace(opts.DistServer), "/")
	h := &Handler{svc: svc, opts: opts}

	// HEAD responses must never carry a body, including errors rendered by
	// servicekit middleware (Cloudflare gate, access log error rendering) or
	// the router for unmatched paths. Discard body bytes for HEAD /dist
	// requests before any middleware runs.
	e.Pre(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			if req != nil && req.Method == http.MethodHead && req.URL != nil && strings.HasPrefix(req.URL.Path, "/dist/") {
				c.SetResponse(&headResponseWriter{ResponseWriter: c.Response()})
			}
			return next(c)
		}
	})

	var distMiddleware []echo.MiddlewareFunc
	if opts.CloudflareOnly {
		gate, err := servicekit.CloudflareOnly()
		if err == nil {
			distMiddleware = append(distMiddleware, gate)
		}
	}

	e.GET("/dist/:version/:filename", h.dist, distMiddleware...)
	e.HEAD("/dist/:version/:filename", h.dist, distMiddleware...)
	e.OPTIONS("/dist/:version/:filename", h.dist, distMiddleware...)
	if opts.ReadOnly {
		return h
	}

	auth := servicekit.ServiceAuth(opts.ServiceToken)
	e.POST("/internal/releases/:version/stage", h.stage, auth)
	e.POST("/internal/releases/:version/manifest", h.registerManifest, auth)
	e.POST("/internal/releases/:version/revoke", h.revoke, auth)
	e.POST("/internal/releases/:version/restore", h.restore, auth)
	e.DELETE("/internal/releases/:version", h.deleteVersion, auth)
	e.GET("/internal/releases/:version", h.manifest, auth)
	e.POST("/internal/prune", h.prune, auth)

	return h
}

// mapError converts domain and servicekit errors into the shared envelope
// error. Unknown errors are logged and rendered as 500 internal_error.
func (h *Handler) mapError(c *echo.Context, err error) error {
	var be *blob.Error
	if errors.As(err, &be) && be != nil {
		return servicekit.NewAPIError(be.Status, be.Code, be.Message)
	}
	var ae *servicekit.APIError
	if errors.As(err, &ae) && ae != nil {
		return ae
	}
	slog.Error("assets request failed", "error", err, "request_id", servicekit.RequestID(c))
	return servicekit.Internal("internal_error", "internal server error")
}

type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func marshalEnvelope(c *echo.Context, code, message string) []byte {
	data, err := json.Marshal(errorEnvelope{Error: errorDetail{
		Code:      code,
		Message:   message,
		RequestID: servicekit.RequestID(c),
	}})
	if err != nil {
		return []byte(`{"error":{"code":"internal_error","message":"internal server error","request_id":""}}`)
	}
	return data
}

func writeHeadEnvelope(c *echo.Context, status int, code, message string) {
	body := marshalEnvelope(c, code, message)
	hdr := c.Response().Header()
	hdr.Set("Content-Type", "application/json; charset=UTF-8")
	hdr.Set("Content-Length", strconv.Itoa(len(body)))
	c.Response().WriteHeader(status)
}

// headResponseWriter discards body bytes while preserving headers and status.
// It is installed for HEAD /dist requests so error envelopes rendered by
// servicekit middleware never produce a response body.
type headResponseWriter struct {
	http.ResponseWriter
}

func (w *headResponseWriter) Write(p []byte) (int, error) { return len(p), nil }

func (w *headResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *headResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
