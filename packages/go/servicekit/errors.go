// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// ErrorEnvelope is the JSON body of every error response produced by
// servicekit and services built on it.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail is the inner error object of the shared envelope:
//
//	{"error":{"code":"...","message":"...","request_id":"..."}}
//
// Details is omitted from JSON unless it was set on the APIError.
type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Details   any    `json:"details,omitempty"`
}

// APIError is an application error that maps directly onto the shared HTTP
// error envelope.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e == nil {
		return "<nil APIError>"
	}
	return fmt.Sprintf("%s (%d): %s", e.Code, e.Status, e.Message)
}

// StatusCode implements echo.HTTPStatusCoder so Echo can resolve status codes
// returned from handlers.
func (e *APIError) StatusCode() int {
	if e == nil {
		return http.StatusInternalServerError
	}
	return e.Status
}

// WithDetails attaches structured details to the error and returns it.
func (e *APIError) WithDetails(details any) *APIError {
	if e != nil {
		e.Details = details
	}
	return e
}

// NewAPIError constructs an APIError with an explicit status, code and
// message.
func NewAPIError(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}

// BadRequest returns a 400 API error.
func BadRequest(code, message string) *APIError {
	return NewAPIError(http.StatusBadRequest, code, message)
}

// Unauthorized returns a 401 API error.
func Unauthorized(code, message string) *APIError {
	return NewAPIError(http.StatusUnauthorized, code, message)
}

// Forbidden returns a 403 API error.
func Forbidden(code, message string) *APIError {
	return NewAPIError(http.StatusForbidden, code, message)
}

// NotFound returns a 404 API error.
func NotFound(code, message string) *APIError {
	return NewAPIError(http.StatusNotFound, code, message)
}

// MethodNotAllowed returns a 405 API error.
func MethodNotAllowed(code, message string) *APIError {
	return NewAPIError(http.StatusMethodNotAllowed, code, message)
}

// RequestTimeout returns a 408 API error.
func RequestTimeout(code, message string) *APIError {
	return NewAPIError(http.StatusRequestTimeout, code, message)
}

// Conflict returns a 409 API error.
func Conflict(code, message string) *APIError {
	return NewAPIError(http.StatusConflict, code, message)
}

// PayloadTooLarge returns a 413 API error.
func PayloadTooLarge(code, message string) *APIError {
	return NewAPIError(http.StatusRequestEntityTooLarge, code, message)
}

// TooManyRequests returns a 429 API error. Callers that rate limit requests
// should also set the Retry-After response header.
func TooManyRequests(code, message string) *APIError {
	return NewAPIError(http.StatusTooManyRequests, code, message)
}

// Internal returns a 500 API error. The message is sent to the client and
// should stay generic; log or wrap diagnostic details separately.
func Internal(code, message string) *APIError {
	return NewAPIError(http.StatusInternalServerError, code, message)
}

// ServiceUnavailable returns a 503 API error.
func ServiceUnavailable(code, message string) *APIError {
	return NewAPIError(http.StatusServiceUnavailable, code, message)
}

// GatewayTimeout returns a 504 API error.
func GatewayTimeout(code, message string) *APIError {
	return NewAPIError(http.StatusGatewayTimeout, code, message)
}

// DefaultErrorCode maps an HTTP status code to the canonical error code used
// when an error does not carry an explicit code.
func DefaultErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusRequestTimeout:
		return "request_timeout"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case http.StatusUnsupportedMediaType:
		return "unsupported_media_type"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusInternalServerError:
		return "internal_error"
	case http.StatusBadGateway:
		return "bad_gateway"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	case http.StatusGatewayTimeout:
		return "gateway_timeout"
	}
	if status >= 400 && status < 500 {
		return "client_error"
	}
	if status >= 500 && status < 600 {
		return "internal_error"
	}
	return "error"
}

func defaultErrorMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not found"
	case http.StatusMethodNotAllowed:
		return "method not allowed"
	case http.StatusRequestTimeout:
		return "request timeout"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "request body too large"
	case http.StatusUnsupportedMediaType:
		return "unsupported media type"
	case http.StatusTooManyRequests:
		return "too many requests"
	case http.StatusInternalServerError:
		return "internal server error"
	case http.StatusBadGateway:
		return "bad gateway"
	case http.StatusServiceUnavailable:
		return "service unavailable"
	case http.StatusGatewayTimeout:
		return "gateway timeout"
	}
	if text := http.StatusText(status); text != "" {
		return strings.ToLower(text)
	}
	return "request failed"
}

// classifyError converts any error returned by a handler or middleware into
// an APIError suitable for the shared envelope.
func classifyError(err error) *APIError {
	if err == nil {
		return nil
	}

	var ae *APIError
	if errors.As(err, &ae) && ae != nil {
		out := *ae
		if out.Status < 400 || out.Status > 599 {
			out.Status = http.StatusInternalServerError
		}
		if out.Code == "" {
			out.Code = DefaultErrorCode(out.Status)
		}
		if out.Message == "" {
			out.Message = defaultErrorMessage(out.Status)
		}
		return &out
	}

	var he *echo.HTTPError
	if errors.As(err, &he) && he != nil {
		status := he.Code
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		msg := defaultErrorMessage(status)
		if status < 500 && he.Message != "" {
			msg = he.Message
		}
		return &APIError{Status: status, Code: DefaultErrorCode(status), Message: msg}
	}

	var sc echo.HTTPStatusCoder
	if errors.As(err, &sc) {
		status := sc.StatusCode()
		if status >= 400 && status <= 599 {
			return &APIError{Status: status, Code: DefaultErrorCode(status), Message: defaultErrorMessage(status)}
		}
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return GatewayTimeout("request_timeout", "request timed out")
	}

	// Unknown error: never expose its message to the client.
	return Internal("internal_error", "internal server error")
}

// WriteError converts err to the shared error envelope, writes it to the
// response and returns the APIError that was used. Unknown errors are
// reported as a generic 500 envelope and their underlying message is logged.
//
// WriteError is safe to call when the response has already been committed: in
// that case it logs 5xx errors but does not write a second body.
func WriteError(c *echo.Context, err error) *APIError {
	if c == nil || err == nil {
		return nil
	}
	apiErr := classifyError(err)

	rid := RequestID(c)
	if rid == "" {
		rid = uuid.NewString()
		c.Set(ctxKeyRequestID, rid)
	}
	c.Set(ctxKeyErrorCode, apiErr.Code)
	c.Response().Header().Set(HeaderRequestID, rid)

	logger := loggerFromContext(c)
	req := c.Request()
	path := ""
	method := ""
	if req != nil {
		method = req.Method
		if req.URL != nil {
			path = req.URL.Path
		}
	}

	// Log server-side failures (5xx) with the underlying error. Client errors
	// (4xx) are expected and are covered by the access log.
	if apiErr.Status >= 500 {
		logger.ErrorContext(requestContext(c), "http server error",
			"error", err.Error(),
			"status", apiErr.Status,
			"code", apiErr.Code,
			"request_id", rid,
			"method", method,
			"path", path,
		)
	}

	if responseCommitted(c) {
		return apiErr
	}

	h := c.Response().Header()
	h.Del(echo.HeaderContentLength)
	h.Del(echo.HeaderContentEncoding)
	h.Del(echo.HeaderContentDisposition)
	h.Del("ETag")
	h.Del(echo.HeaderLastModified)
	h.Set(echo.HeaderContentType, echo.MIMEApplicationJSONCharsetUTF8)

	envelope := ErrorEnvelope{
		Error: ErrorDetail{
			Code:      apiErr.Code,
			Message:   apiErr.Message,
			RequestID: rid,
			Details:   apiErr.Details,
		},
	}
	if werr := c.JSON(apiErr.Status, envelope); werr != nil {
		logger.ErrorContext(requestContext(c), "failed to write error response",
			"error", werr.Error(),
			"request_id", rid,
		)
	}
	return apiErr
}

func responseCommitted(c *echo.Context) bool {
	resp, err := echo.UnwrapResponse(c.Response())
	if err != nil {
		return false
	}
	return resp.Committed
}

func requestContext(c *echo.Context) context.Context {
	if c != nil {
		if req := c.Request(); req != nil {
			return req.Context()
		}
	}
	return context.Background()
}
