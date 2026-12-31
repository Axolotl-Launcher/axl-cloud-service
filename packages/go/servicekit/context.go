// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"log/slog"

	"github.com/labstack/echo/v5"
)

// Echo context keys used to pass request-scoped values between servicekit
// middleware and handlers. All keys are namespaced to avoid collisions.
const (
	ctxKeyRequestID  = "servicekit.request_id"
	ctxKeyRealIP     = "servicekit.real_ip"
	ctxKeyRouteClass = "servicekit.route_class"
	ctxKeyErrorCode  = "servicekit.error_code"
	ctxKeyLogger     = "servicekit.logger"
)

// SetRouteClass attaches a route class (for example "update_check") to the
// current request. Access logs include the class when it is resolvable and
// metrics use it as the route_class label.
func SetRouteClass(c *echo.Context, class string) {
	if c == nil {
		return
	}
	c.Set(ctxKeyRouteClass, class)
}

// RouteClass returns the route class attached with SetRouteClass, or "" when
// none was attached.
func RouteClass(c *echo.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(ctxKeyRouteClass).(string); ok {
		return v
	}
	return ""
}

// ErrorCode returns the API error code that was written for this request, or
// "" when no error envelope was written.
func ErrorCode(c *echo.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(ctxKeyErrorCode).(string); ok {
		return v
	}
	return ""
}

func loggerFromContext(c *echo.Context) *slog.Logger {
	if c != nil {
		if l, ok := c.Get(ctxKeyLogger).(*slog.Logger); ok && l != nil {
			return l
		}
	}
	return slog.Default()
}
