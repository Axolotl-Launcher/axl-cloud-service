// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

// Authentication headers.
const (
	HeaderAuthorization   = "Authorization"
	HeaderServiceToken    = "X-Service-Token"
	HeaderGitHubSignature = "X-Hub-Signature-256"
)

// ConstantTimeEqual compares two strings without leaking their contents or
// lengths through timing. Both values are hashed with SHA-256 before the
// constant-time comparison.
func ConstantTimeEqual(a, b string) bool {
	ah := sha256.Sum256([]byte(a))
	bh := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ah[:], bh[:]) == 1
}

// AdminAuth returns middleware that requires a matching admin bearer token.
//
// When token is empty the middleware is considered unconfigured and responds
// with 503 admin_auth_unconfigured. Missing or mismatched credentials respond
// with 401 unauthorized and a WWW-Authenticate header. The token is compared
// in constant time.
func AdminAuth(token string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if token == "" {
				return ServiceUnavailable("admin_auth_unconfigured", "admin authentication is not configured")
			}
			presented, ok := bearerToken(c.Request().Header.Get(HeaderAuthorization))
			if !ok || !ConstantTimeEqual(presented, token) {
				c.Response().Header().Set("WWW-Authenticate", `Bearer realm="admin"`)
				return Unauthorized("unauthorized", "missing or invalid admin token")
			}
			return next(c)
		}
	}
}

// ServiceAuth returns middleware that requires a matching service token,
// accepted either in the X-Service-Token header or as an Authorization Bearer
// token.
//
// When token is empty the middleware responds with 503
// service_auth_unconfigured. Missing or mismatched credentials respond with
// 401 unauthorized. The token is compared in constant time.
func ServiceAuth(token string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if token == "" {
				return ServiceUnavailable("service_auth_unconfigured", "service authentication is not configured")
			}
			header := c.Request().Header
			presented := strings.TrimSpace(header.Get(HeaderServiceToken))
			if presented == "" {
				presented, _ = bearerToken(header.Get(HeaderAuthorization))
			}
			if presented == "" || !ConstantTimeEqual(presented, token) {
				return Unauthorized("unauthorized", "missing or invalid service token")
			}
			return next(c)
		}
	}
}

// GitHubWebhook returns middleware that verifies GitHub webhook deliveries
// using HMAC-SHA256 over the raw request body and the
// X-Hub-Signature-256 header.
//
// When secret is empty the middleware responds with 503
// webhook_secret_unconfigured. Missing, malformed or mismatched signatures
// respond with 401 invalid_signature. On success the raw body is restored so
// the handler can read it again.
func GitHubWebhook(secret string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if secret == "" {
				return ServiceUnavailable("webhook_secret_unconfigured", "webhook verification is not configured")
			}
			req := c.Request()
			signature := req.Header.Get(HeaderGitHubSignature)
			if strings.TrimSpace(signature) == "" {
				return Unauthorized("invalid_signature", "invalid webhook signature")
			}

			var body []byte
			if req.Body != nil {
				var err error
				body, err = io.ReadAll(req.Body)
				_ = req.Body.Close()
				if err != nil {
					if echo.StatusCode(err) == http.StatusRequestEntityTooLarge || errors.Is(err, echo.ErrStatusRequestEntityTooLarge) {
						return PayloadTooLarge("payload_too_large", "request body too large")
					}
					return fmt.Errorf("read webhook body: %w", err)
				}
			}

			// Preserve the body for the downstream handler.
			req.Body = io.NopCloser(bytes.NewReader(body))
			req.ContentLength = int64(len(body))
			req.GetBody = func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(body)), nil
			}

			if !VerifyGitHubWebhookSignature(secret, body, signature) {
				return Unauthorized("invalid_signature", "invalid webhook signature")
			}
			return next(c)
		}
	}
}

// VerifyGitHubWebhookSignature reports whether signatureHeader is a valid
// "sha256=<hex>" HMAC-SHA256 signature of body computed with secret. The
// comparison is constant time.
func VerifyGitHubWebhookSignature(secret string, body []byte, signatureHeader string) bool {
	if secret == "" {
		return false
	}
	hexSig, ok := strings.CutPrefix(strings.TrimSpace(signatureHeader), "sha256=")
	if !ok || len(hexSig) != sha256.Size*2 {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	expected := mac.Sum(nil)
	return hmac.Equal(expected, got)
}

// bearerToken extracts the credentials from an "Authorization: Bearer ..."
// header value. The scheme is matched case-insensitively.
func bearerToken(header string) (string, bool) {
	header = strings.TrimSpace(header)
	scheme, rest, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(rest)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

// AdminAuth returns the admin bearer auth middleware configured with
// cfg.AdminToken.
func (s *Server) AdminAuth() echo.MiddlewareFunc {
	return AdminAuth(s.cfg.AdminToken)
}

// ServiceAuth returns the service token auth middleware configured with
// cfg.ServiceToken.
func (s *Server) ServiceAuth() echo.MiddlewareFunc {
	return ServiceAuth(s.cfg.ServiceToken)
}

// GitHubWebhook returns the GitHub webhook verification middleware configured
// with cfg.WebhookSecret.
func (s *Server) GitHubWebhook() echo.MiddlewareFunc {
	return GitHubWebhook(s.cfg.WebhookSecret)
}
