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
	ctxKeyOperator   = "servicekit.operator"
	ctxKeyRoles      = "servicekit.roles"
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

// Operator returns the authenticated OIDC operator identity attached by
// RequireRoles or AuthorizeOIDC, or "" when the request was authenticated by
// another mechanism (for example a static admin token) or is unauthenticated.
func Operator(c *echo.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(ctxKeyOperator).(string); ok {
		return v
	}
	return ""
}

// Roles returns a copy of the resolved OIDC roles attached by RequireRoles or
// AuthorizeOIDC, or nil when none were attached.
func Roles(c *echo.Context) []string {
	if c == nil {
		return nil
	}
	roles, ok := c.Get(ctxKeyRoles).([]string)
	if !ok || len(roles) == 0 {
		return nil
	}
	out := make([]string, len(roles))
	copy(out, roles)
	return out
}

func loggerFromContext(c *echo.Context) *slog.Logger {
	if c != nil {
		if l, ok := c.Get(ctxKeyLogger).(*slog.Logger); ok && l != nil {
			return l
		}
	}
	return slog.Default()
}
