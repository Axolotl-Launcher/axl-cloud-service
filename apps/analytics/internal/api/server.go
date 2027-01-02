// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP surface of the analytics service: the
// internal event ingestion endpoint, the admin aggregate report APIs and the
// audited raw detail endpoint.
package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// Request headers used by the analytics API.
const (
	HeaderOperator = "X-Axl-Operator"
)

// Defaults and limits for the HTTP API.
const (
	DefaultOperator  = "admin"
	maxOperatorLen   = 128
	adminRouteClass  = "admin"
	internalRouteCls = "admin"
)

// Options configures the HTTP handler.
type Options struct {
	ServiceToken     string
	AdminToken       string
	RawToken         string
	IPHashSecret     []byte
	MaxEventAgeDays  int
	RawRetentionDays int
	Now              func() time.Time
	// Auth optionally supplies servicekit role-based admin authentication
	// (OIDC or static ADMIN_TOKEN fallback). When nil, AdminToken uses
	// servicekit.AdminAuth and OIDC is unavailable.
	Auth *servicekit.Server
}

// Handler wires the store and options into Echo routes.
type Handler struct {
	store store.Store
	opts  Options
}

// Register mounts every route of the analytics service on e.
func Register(e *echo.Echo, st store.Store, opts Options) (*Handler, error) {
	if e == nil {
		return nil, errors.New("api: echo instance is required")
	}
	if st == nil {
		return nil, errors.New("api: store is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.MaxEventAgeDays <= 0 {
		opts.MaxEventAgeDays = 7
	}
	if opts.RawRetentionDays <= 0 {
		opts.RawRetentionDays = 14
	}
	if len(opts.IPHashSecret) == 0 {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("api: generate ip hash secret: %w", err)
		}
		opts.IPHashSecret = secret
	}
	h := &Handler{store: st, opts: opts}

	e.POST("/internal/events", h.ingestEvents, servicekit.ServiceAuth(opts.ServiceToken))

	adminAuth := servicekit.AdminAuth(opts.AdminToken)
	if opts.Auth != nil {
		adminAuth = opts.Auth.RequireRoles("analytics")
	}
	admin := e.Group("/v1/admin/analytics", h.noStoreMiddleware, adminAuth)
	admin.GET("/overview", h.getOverview)
	admin.GET("/breakdown", h.getBreakdown)
	admin.GET("/failures", h.getFailures)
	admin.GET("/active", h.getActive)
	admin.GET("/traffic", h.getTraffic)

	// Raw detail access uses the dedicated raw token or an OIDC token with
	// the analytics.raw (or admin) role. The static admin token cannot reach
	// it, keeping aggregate and raw permissions separate.
	e.GET("/v1/admin/analytics/requests", h.getRawRequests, h.rawMiddleware)
	return h, nil
}

func (h *Handler) now() time.Time {
	return h.opts.Now().UTC()
}

func (h *Handler) noStoreMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		servicekit.SetRouteClass(c, adminRouteClass)
		return next(c)
	}
}

// rawMiddleware sets no-store, enforces the dedicated raw token or OIDC role
// and records the route class. When the raw token is unset and OIDC is not
// configured every request is rejected with 403 raw_access_disabled.
// Presenting the static admin token is rejected with 403 raw_access_denied so
// aggregate and raw permissions stay separate.
func (h *Handler) rawMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		servicekit.SetRouteClass(c, adminRouteClass)
		rawToken := h.opts.RawToken
		oidcEnabled := h.opts.Auth != nil && h.opts.Auth.OIDCEnabled()
		if rawToken == "" && !oidcEnabled {
			return servicekit.Forbidden("raw_access_disabled", "raw analytics access is disabled")
		}
		presented, ok := bearerToken(c.Request().Header.Get(servicekit.HeaderAuthorization))
		if !ok {
			c.Response().Header().Set("WWW-Authenticate", `Bearer realm="analytics raw"`)
			return servicekit.Unauthorized("unauthorized", "missing or invalid raw analytics token")
		}
		if h.opts.AdminToken != "" && servicekit.ConstantTimeEqual(presented, h.opts.AdminToken) {
			return servicekit.Forbidden("raw_access_denied", "raw analytics access requires the dedicated raw token")
		}
		if rawToken != "" && servicekit.ConstantTimeEqual(presented, rawToken) {
			return next(c)
		}
		if oidcEnabled {
			if apiErr := h.opts.Auth.AuthorizeOIDC(c, "analytics.raw"); apiErr != nil {
				return apiErr
			}
			return next(c)
		}
		c.Response().Header().Set("WWW-Authenticate", `Bearer realm="analytics raw"`)
		return servicekit.Unauthorized("unauthorized", "missing or invalid raw analytics token")
	}
}

func bearerToken(header string) (string, bool) {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

func (h *Handler) operator(c *echo.Context) (string, *servicekit.APIError) {
	if operator := strings.TrimSpace(servicekit.Operator(c)); operator != "" {
		return operator, nil
	}
	operator := strings.TrimSpace(c.Request().Header.Get(HeaderOperator))
	if operator == "" {
		return DefaultOperator, nil
	}
	if utf8.RuneCountInString(operator) > maxOperatorLen {
		return "", servicekit.BadRequest("invalid_operator", "X-Axl-Operator must be at most 128 characters.")
	}
	return operator, nil
}

func parseRouteClassFilter(c *echo.Context) (string, *servicekit.APIError) {
	raw := strings.TrimSpace(c.Request().URL.Query().Get("route_class"))
	if utf8.RuneCountInString(raw) > 64 {
		return "", servicekit.BadRequest("invalid_query", "route_class must be at most 64 characters")
	}
	return raw, nil
}

func (h *Handler) parseWindow(c *echo.Context) (domain.DateRange, *servicekit.APIError) {
	q := c.Request().URL.Query()
	window, err := domain.ParseReportWindow(q.Get("from"), q.Get("to"), h.now())
	if err != nil {
		return domain.DateRange{}, servicekit.BadRequest("invalid_query", err.Error())
	}
	return window, nil
}
