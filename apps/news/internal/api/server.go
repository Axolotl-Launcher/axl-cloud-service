// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP surface of the news service: the public
// read-only /v1/news endpoints, the internal publish/withdraw/restore write
// API consumed by the news pipeline, and a static copy of the OpenAPI spec.
package api

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/etag"
	"github.com/labstack/echo/v5"
)

// Cache-Control directives for public responses.
const (
	FeedCacheControl    = "public, max-age=300, s-maxage=3600, stale-while-revalidate=86400"
	ChangesCacheControl = "public, max-age=60, s-maxage=300"
)

// DefaultPublicBaseURL is used in documentation only.
const DefaultPublicBaseURL = "https://api.axlmc.org"

//go:embed openapi/news.v1.yaml
var openAPISpec []byte

// Options configures the news HTTP handler.
type Options struct {
	// DefaultLang is the default localization language (default zh-CN).
	DefaultLang string
	// PublicBaseURL is the documentation-only public origin of the service.
	PublicBaseURL string
	// ServiceToken protects /internal/* routes. Empty means 503
	// service_auth_unconfigured.
	ServiceToken string
	// Now is the injectable clock used for publish/withdraw timestamps.
	Now func() time.Time
}

// Handler wires the store into Echo routes.
type Handler struct {
	store store.Store
	opts  Options
}

// Register mounts every route of the news service on e.
func Register(e *echo.Echo, st store.Store, opts Options) *Handler {
	if strings.TrimSpace(opts.DefaultLang) == "" {
		opts.DefaultLang = domain.DefaultLang
	}
	if normalized, err := domain.NormalizeLang(opts.DefaultLang); err == nil {
		opts.DefaultLang = normalized
	} else {
		opts.DefaultLang = domain.DefaultLang
	}
	if strings.TrimSpace(opts.PublicBaseURL) == "" {
		opts.PublicBaseURL = DefaultPublicBaseURL
	}
	opts.PublicBaseURL = strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/")
	if opts.Now == nil {
		opts.Now = time.Now
	}
	h := &Handler{store: st, opts: opts}
	h.register(e)
	return h
}

func (h *Handler) register(e *echo.Echo) {
	h.publicRoute(e, "/v1/news/feed", h.handleFeed)
	h.publicRoute(e, "/v1/news/articles/:id", h.handleArticle)
	h.publicRoute(e, "/v1/news/changes", h.handleChanges)

	e.GET("/openapi", h.handleOpenAPI)
	e.HEAD("/openapi", h.handleOpenAPI)

	internal := e.Group("/internal", h.internalNoStoreMiddleware, servicekit.ServiceAuth(h.opts.ServiceToken))
	internal.POST("/articles/publish", h.handlePublish)
	internal.POST("/articles/:id/withdraw", h.handleWithdraw)
	internal.POST("/articles/:id/revisions/:revision/restore", h.handleRestore)
	internal.GET("/articles/:id", h.handleGetInternalArticle)
}

func (h *Handler) publicRoute(e *echo.Echo, path string, handler echo.HandlerFunc) {
	middleware := []echo.MiddlewareFunc{h.publicNoStoreMiddleware, servicekit.CORS()}
	e.GET(path, handler, middleware...)
	e.HEAD(path, handler, middleware...)
	e.OPTIONS(path, h.handleOptions, middleware...)
}

func (h *Handler) publicNoStoreMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		return next(c)
	}
}

func (h *Handler) internalNoStoreMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		return next(c)
	}
}

func (h *Handler) handleOptions(c *echo.Context) error {
	return c.NoContent(http.StatusNoContent)
}

func (h *Handler) now() time.Time {
	return h.opts.Now().UTC()
}

func (h *Handler) handleOpenAPI(c *echo.Context) error {
	hdr := c.Response().Header()
	tag := etag.Strong(openAPISpec)
	hdr.Set("ETag", tag)
	hdr.Set("Cache-Control", "public, max-age=300")
	if etag.IfNoneMatch(c.Request(), tag) {
		hdr.Del("Content-Type")
		c.Response().WriteHeader(http.StatusNotModified)
		return nil
	}
	return writeRaw(c, http.StatusOK, "application/yaml; charset=utf-8", openAPISpec)
}

func writeJSON(c *echo.Context, status int, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return servicekit.Internal("internal_error", "failed to encode response")
	}
	return writeRaw(c, status, "application/json; charset=utf-8", data)
}

func writeRaw(c *echo.Context, status int, contentType string, data []byte) error {
	hdr := c.Response().Header()
	if contentType != "" {
		hdr.Set("Content-Type", contentType)
	}
	hdr.Set("Content-Length", strconv.Itoa(len(data)))
	c.Response().WriteHeader(status)
	if c.Request().Method == http.MethodHead || len(data) == 0 {
		return nil
	}
	_, err := c.Response().Write(data)
	return err
}

// writeCacheableJSON marshals payload, sets caching headers and a strong ETag
// over the exact response body, answers matching If-None-Match requests with
// 304 Not Modified and suppresses the body for HEAD requests.
func writeCacheableJSON(c *echo.Context, cacheControl string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return servicekit.Internal("internal_error", "failed to encode response")
	}
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", cacheControl)
	tag := etag.Strong(body)
	hdr.Set("ETag", tag)
	if etag.IfNoneMatch(c.Request(), tag) {
		hdr.Del("Content-Type")
		c.Response().WriteHeader(http.StatusNotModified)
		return nil
	}
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Content-Length", strconv.Itoa(len(body)))
	c.Response().WriteHeader(http.StatusOK)
	if c.Request().Method == http.MethodHead {
		return nil
	}
	_, err = c.Response().Write(body)
	return err
}

func mapStoreError(err error) error {
	var conflict *store.RevisionConflictError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return servicekit.NotFound("not_found", "article not found")
	case errors.Is(err, store.ErrRevisionNotFound):
		return servicekit.NotFound("revision_not_found", "article revision not found")
	case errors.As(err, &conflict):
		return servicekit.Conflict("revision_conflict", fmt.Sprintf("current revision is %d", conflict.Current))
	default:
		slog.Error("news store error", "error", err)
		return servicekit.Internal("internal_error", "internal server error")
	}
}
