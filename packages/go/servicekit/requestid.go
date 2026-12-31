// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// HeaderRequestID is the request identifier header accepted from clients and
// always set on responses.
const HeaderRequestID = "X-Request-ID"

const (
	maxRequestIDLen = 128
)

// RequestIDMiddleware propagates a safe incoming X-Request-ID or generates a
// UUIDv4 when the header is missing or invalid. The resolved identifier is
// stored in the Echo context, written back to the request headers for
// downstream forwarding and always set on the response.
//
// A valid request ID is 1 to 128 printable ASCII characters (0x21-0x7E) with
// no whitespace or control characters, and must be supplied as a single header
// value.
func RequestIDMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			id := ""
			if req != nil {
				values := req.Header.Values(HeaderRequestID)
				if len(values) == 1 && validRequestID(values[0]) {
					id = values[0]
				}
			}
			if id == "" {
				id = uuid.NewString()
			}

			c.Set(ctxKeyRequestID, id)
			if req != nil {
				req.Header.Set(HeaderRequestID, id)
			}
			c.Response().Header().Set(HeaderRequestID, id)

			err := next(c)

			// Re-assert the header in case a handler replaced response headers.
			c.Response().Header().Set(HeaderRequestID, id)
			return err
		}
	}
}

// RequestID returns the request identifier stored on the Echo context by
// RequestIDMiddleware, or "" when the middleware did not run.
func RequestID(c *echo.Context) string {
	if c == nil {
		return ""
	}
	if id, ok := c.Get(ctxKeyRequestID).(string); ok {
		return id
	}
	return ""
}

func validRequestID(id string) bool {
	if len(id) < 1 || len(id) > maxRequestIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7E {
			return false
		}
	}
	return true
}
