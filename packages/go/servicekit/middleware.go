// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
)

// TimeoutMiddleware bounds request handling with a context deadline.
//
// Handlers should pass the request context to downstream calls. When the
// deadline expires (or the handler returns context.DeadlineExceeded) the
// middleware returns a 504 request_timeout API error, which the server renders
// as the shared error envelope. A non-positive timeout disables the middleware.
func TimeoutMiddleware(timeout time.Duration) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		if timeout <= 0 {
			return next
		}
		return func(c *echo.Context) error {
			ctx, cancel := context.WithTimeout(c.Request().Context(), timeout)
			defer cancel()
			c.SetRequest(c.Request().WithContext(ctx))

			err := next(c)
			timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)
			if !timedOut {
				return err
			}
			if err == nil && responseCommitted(c) {
				return nil
			}
			return GatewayTimeout("request_timeout", "request timed out")
		}
	}
}

// SecurityHeadersConfig configures SecurityHeadersWithConfig. Empty fields
// fall back to the defaults (nosniff, DENY, no-referrer, same-origin).
type SecurityHeadersConfig struct {
	ContentTypeOptions        string
	FrameOptions              string
	ReferrerPolicy            string
	CrossOriginResourcePolicy string
}

// DefaultSecurityHeadersConfig returns the default security header values.
func DefaultSecurityHeadersConfig() SecurityHeadersConfig {
	return SecurityHeadersConfig{
		ContentTypeOptions:        "nosniff",
		FrameOptions:              "DENY",
		ReferrerPolicy:            "no-referrer",
		CrossOriginResourcePolicy: "same-origin",
	}
}

// SecurityHeaders applies the default security headers:
// X-Content-Type-Options: nosniff, X-Frame-Options: DENY,
// Referrer-Policy: no-referrer and
// Cross-Origin-Resource-Policy: same-origin.
func SecurityHeaders() echo.MiddlewareFunc {
	return SecurityHeadersWithConfig(DefaultSecurityHeadersConfig())
}

// SecurityHeadersWithConfig applies security headers, filling empty fields
// from DefaultSecurityHeadersConfig. Set CrossOriginResourcePolicy to
// "cross-origin" when responses are meant to be consumed by other origins
// (for example alongside CORS).
func SecurityHeadersWithConfig(cfg SecurityHeadersConfig) echo.MiddlewareFunc {
	def := DefaultSecurityHeadersConfig()
	if cfg.ContentTypeOptions == "" {
		cfg.ContentTypeOptions = def.ContentTypeOptions
	}
	if cfg.FrameOptions == "" {
		cfg.FrameOptions = def.FrameOptions
	}
	if cfg.ReferrerPolicy == "" {
		cfg.ReferrerPolicy = def.ReferrerPolicy
	}
	if cfg.CrossOriginResourcePolicy == "" {
		cfg.CrossOriginResourcePolicy = def.CrossOriginResourcePolicy
	}
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			h := c.Response().Header()
			h.Set("X-Content-Type-Options", cfg.ContentTypeOptions)
			h.Set("X-Frame-Options", cfg.FrameOptions)
			h.Set("Referrer-Policy", cfg.ReferrerPolicy)
			h.Set("Cross-Origin-Resource-Policy", cfg.CrossOriginResourcePolicy)
			return next(c)
		}
	}
}

// CORSConfig configures CORSWithConfig. Zero values fall back to the defaults
// returned by DefaultCORSConfig.
type CORSConfig struct {
	AllowOrigin   string
	AllowMethods  []string
	AllowHeaders  []string
	ExposeHeaders []string
	MaxAge        int
}

// DefaultCORSConfig returns the CORS policy intended for public GET routes:
// wildcard origin, GET/HEAD/OPTIONS, common conditional and range request
// headers, and ETag/range response headers exposed to browsers.
func DefaultCORSConfig() CORSConfig {
	return CORSConfig{
		AllowOrigin:   "*",
		AllowMethods:  []string{http.MethodGet, http.MethodHead, http.MethodOptions},
		AllowHeaders:  []string{"If-None-Match", "If-Modified-Since", "Range", "If-Range"},
		ExposeHeaders: []string{"ETag", "Content-Range", "Accept-Ranges"},
		MaxAge:        600,
	}
}

// CORS returns the default CORS middleware for public GET routes. It sets
// Access-Control-Allow-Origin: * and answers OPTIONS preflight requests with
// 204 No Content. It also sets Cross-Origin-Resource-Policy: cross-origin so
// resources remain readable cross-origin when SecurityHeaders is active.
func CORS() echo.MiddlewareFunc {
	return CORSWithConfig(DefaultCORSConfig())
}

// CORSWithConfig applies CORS headers and handles OPTIONS preflight requests
// (those carrying Access-Control-Request-Method) with 204 No Content.
func CORSWithConfig(cfg CORSConfig) echo.MiddlewareFunc {
	def := DefaultCORSConfig()
	if cfg.AllowOrigin == "" {
		cfg.AllowOrigin = def.AllowOrigin
	}
	if len(cfg.AllowMethods) == 0 {
		cfg.AllowMethods = def.AllowMethods
	}
	if len(cfg.AllowHeaders) == 0 {
		cfg.AllowHeaders = def.AllowHeaders
	}
	if len(cfg.ExposeHeaders) == 0 {
		cfg.ExposeHeaders = def.ExposeHeaders
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = def.MaxAge
	}
	allowMethods := strings.Join(cfg.AllowMethods, ", ")
	allowHeaders := strings.Join(cfg.AllowHeaders, ", ")
	exposeHeaders := strings.Join(cfg.ExposeHeaders, ", ")
	maxAge := strconv.Itoa(cfg.MaxAge)

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			h := c.Response().Header()
			h.Set(echo.HeaderAccessControlAllowOrigin, cfg.AllowOrigin)
			h.Set("Cross-Origin-Resource-Policy", "cross-origin")
			if exposeHeaders != "" {
				h.Set(echo.HeaderAccessControlExposeHeaders, exposeHeaders)
			}
			if req.Method == http.MethodOptions && req.Header.Get(echo.HeaderAccessControlRequestMethod) != "" {
				h.Set(echo.HeaderAccessControlAllowMethods, allowMethods)
				h.Set(echo.HeaderAccessControlAllowHeaders, allowHeaders)
				h.Set(echo.HeaderAccessControlMaxAge, maxAge)
				return c.NoContent(http.StatusNoContent)
			}
			return next(c)
		}
	}
}
