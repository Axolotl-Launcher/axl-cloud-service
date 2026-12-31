// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

func TestAPIErrorConstructors(t *testing.T) {
	cases := []struct {
		err    *APIError
		status int
		code   string
	}{
		{BadRequest("bad", "msg"), http.StatusBadRequest, "bad"},
		{Unauthorized("unauth", "msg"), http.StatusUnauthorized, "unauth"},
		{Forbidden("forbidden_x", "msg"), http.StatusForbidden, "forbidden_x"},
		{NotFound("not_found", "msg"), http.StatusNotFound, "not_found"},
		{MethodNotAllowed("method_not_allowed", "msg"), http.StatusMethodNotAllowed, "method_not_allowed"},
		{RequestTimeout("timeout_x", "msg"), http.StatusRequestTimeout, "timeout_x"},
		{Conflict("conflict_x", "msg"), http.StatusConflict, "conflict_x"},
		{PayloadTooLarge("too_large", "msg"), http.StatusRequestEntityTooLarge, "too_large"},
		{TooManyRequests("rate_limited", "msg"), http.StatusTooManyRequests, "rate_limited"},
		{Internal("internal_error", "msg"), http.StatusInternalServerError, "internal_error"},
		{ServiceUnavailable("unavailable", "msg"), http.StatusServiceUnavailable, "unavailable"},
		{GatewayTimeout("timeout", "msg"), http.StatusGatewayTimeout, "timeout"},
		{NewAPIError(499, "custom", "msg"), 499, "custom"},
	}
	for _, tc := range cases {
		if tc.err.Status != tc.status {
			t.Errorf("%s: Status = %d, want %d", tc.err.Code, tc.err.Status, tc.status)
		}
		if tc.err.Code != tc.code || tc.err.Message != "msg" {
			t.Errorf("constructor fields = %+v", tc.err)
		}
		if tc.err.StatusCode() != tc.status {
			t.Errorf("%s: StatusCode() = %d", tc.err.Code, tc.err.StatusCode())
		}
		if !strings.Contains(tc.err.Error(), tc.code) {
			t.Errorf("Error() = %q does not contain code", tc.err.Error())
		}
	}

	var nilErr *APIError
	if nilErr.StatusCode() != http.StatusInternalServerError {
		t.Errorf("nil StatusCode = %d", nilErr.StatusCode())
	}
	if nilErr.WithDetails("x") != nil {
		t.Errorf("nil WithDetails should return nil")
	}
}

func TestDefaultErrorCode(t *testing.T) {
	cases := map[int]string{
		http.StatusBadRequest:            "bad_request",
		http.StatusUnauthorized:          "unauthorized",
		http.StatusForbidden:             "forbidden",
		http.StatusNotFound:              "not_found",
		http.StatusMethodNotAllowed:      "method_not_allowed",
		http.StatusRequestTimeout:        "request_timeout",
		http.StatusConflict:              "conflict",
		http.StatusRequestEntityTooLarge: "payload_too_large",
		http.StatusTooManyRequests:       "rate_limited",
		http.StatusInternalServerError:   "internal_error",
		http.StatusBadGateway:            "bad_gateway",
		http.StatusServiceUnavailable:    "service_unavailable",
		http.StatusGatewayTimeout:        "gateway_timeout",
		418:                              "client_error",
		599:                              "internal_error",
	}
	for status, want := range cases {
		if got := DefaultErrorCode(status); got != want {
			t.Errorf("DefaultErrorCode(%d) = %q, want %q", status, got, want)
		}
	}
}

func TestErrorEnvelopeFromAPIError(t *testing.T) {
	s, _ := newTestServer(t)
	s.Echo.GET("/bad", func(c *echo.Context) error {
		return BadRequest("bad_input", "missing field").WithDetails(map[string]string{"field": "name"})
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/bad", nil, map[string]string{HeaderRequestID: "trace-42"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	if got := rec.Header().Get(HeaderRequestID); got != "trace-42" {
		t.Errorf("X-Request-ID = %q", got)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "bad_input" || env.Error.Message != "missing field" || env.Error.RequestID != "trace-42" {
		t.Errorf("envelope = %+v", env)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal raw: %v", err)
	}
	inner, ok := raw["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object: %s", rec.Body.String())
	}
	details, ok := inner["details"].(map[string]any)
	if !ok || details["field"] != "name" {
		t.Errorf("details not preserved: %s", rec.Body.String())
	}
}

func TestErrorEnvelopeFromEchoErrors(t *testing.T) {
	s, _ := newTestServer(t)
	s.Echo.GET("/teapot", func(c *echo.Context) error {
		return echo.NewHTTPError(http.StatusTeapot, "short and stout")
	})
	s.Echo.GET("/echo-not-found", func(c *echo.Context) error {
		return echo.ErrNotFound
	})
	s.Echo.GET("/echo-unauthorized", func(c *echo.Context) error {
		return echo.ErrUnauthorized
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/teapot", nil, nil)
	if rec.Code != http.StatusTeapot {
		t.Errorf("teapot status = %d", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Message != "short and stout" || env.Error.Code != "client_error" {
		t.Errorf("teapot envelope = %+v", env.Error)
	}

	rec = doRequest(t, s.Handler(), http.MethodGet, "/echo-not-found", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("echo not found status = %d", rec.Code)
	}
	env = decodeErrorEnvelope(t, rec)
	if env.Error.Code != "not_found" || env.Error.Message != "not found" {
		t.Errorf("not found envelope = %+v", env.Error)
	}

	rec = doRequest(t, s.Handler(), http.MethodGet, "/echo-unauthorized", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("echo unauthorized status = %d", rec.Code)
	}
	env = decodeErrorEnvelope(t, rec)
	if env.Error.Code != "unauthorized" {
		t.Errorf("unauthorized envelope = %+v", env.Error)
	}
}

func TestErrorEnvelopeUnknownError(t *testing.T) {
	s, logs := newTestServer(t)
	const secretDetail = "db connection failed: hunter2"
	s.Echo.GET("/boom", func(c *echo.Context) error {
		return errors.New(secretDetail)
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/boom", nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "internal_error" || env.Error.Message != "internal server error" {
		t.Errorf("envelope = %+v", env.Error)
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Errorf("response leaked internal error: %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), secretDetail) {
		t.Errorf("logs did not record underlying error: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"msg":"http server error"`) {
		t.Errorf("logs missing server error entry: %s", logs.String())
	}
}

func TestErrorEnvelopeNotFoundRoute(t *testing.T) {
	s, logs := newTestServer(t)
	rec := doRequest(t, s.Handler(), http.MethodGet, "/does/not/exist?token=secret", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "not_found" || env.Error.Message != "not found" {
		t.Errorf("envelope = %+v", env.Error)
	}
	if env.Error.RequestID != rec.Header().Get(HeaderRequestID) {
		t.Errorf("request_id mismatch")
	}
	if strings.Contains(logs.String(), "secret") {
		t.Errorf("query string leaked into logs: %s", logs.String())
	}
}

func TestErrorEnvelopeMethodNotAllowed(t *testing.T) {
	s, _ := newTestServer(t)
	s.Echo.GET("/only-get", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	rec := doRequest(t, s.Handler(), http.MethodPost, "/only-get", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
		t.Errorf("Allow header = %q, want GET", allow)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "method_not_allowed" {
		t.Errorf("envelope = %+v", env.Error)
	}
}

func TestErrorEnvelopeRecoversPanics(t *testing.T) {
	s, logs := newTestServer(t)
	s.Echo.GET("/panic", func(c *echo.Context) error {
		panic("boom panic value")
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/panic", nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "internal_error" || env.Error.Message != "internal server error" {
		t.Errorf("envelope = %+v", env.Error)
	}
	if strings.Contains(rec.Body.String(), "boom panic value") {
		t.Errorf("panic value leaked to client")
	}
	if !strings.Contains(logs.String(), "boom panic value") {
		t.Errorf("panic value missing from logs: %s", logs.String())
	}
}

func TestWriteErrorAfterResponseCommitted(t *testing.T) {
	s, _ := newTestServer(t)
	var written *APIError
	s.Echo.GET("/committed", func(c *echo.Context) error {
		if err := c.String(http.StatusOK, "already sent"); err != nil {
			return err
		}
		written = WriteError(c, BadRequest("late_error", "too late"))
		return nil
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/committed", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "already sent" {
		t.Errorf("body = %q, want original body", rec.Body.String())
	}
	if written == nil || written.Code != "late_error" {
		t.Errorf("WriteError return = %+v", written)
	}
}

func TestWriteErrorStandaloneEcho(t *testing.T) {
	e := echo.New()
	e.HTTPErrorHandler = func(c *echo.Context, err error) {
		WriteError(c, err)
	}
	e.GET("/bad", func(c *echo.Context) error {
		return BadRequest("standalone", "no request id middleware")
	})

	req := httptest.NewRequest(http.MethodGet, "/bad", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.RequestID == "" || env.Error.RequestID != rec.Header().Get(HeaderRequestID) {
		t.Errorf("missing generated request id: header=%q body=%q", rec.Header().Get(HeaderRequestID), env.Error.RequestID)
	}
}

func TestWriteErrorNilError(t *testing.T) {
	if got := WriteError(nil, errors.New("x")); got != nil {
		t.Errorf("WriteError(nil ctx) = %v", got)
	}
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	if got := WriteError(c, nil); got != nil {
		t.Errorf("WriteError(nil err) = %v", got)
	}
}

func TestAccessLogErrorCodeHelper(t *testing.T) {
	s, _ := newTestServer(t)
	var code string
	s.Echo.GET("/err", func(c *echo.Context) error {
		return BadRequest("custom_code", "bad")
	})
	// Verify ErrorCode is set by WriteError using a middleware probe.
	s.Echo.GET("/probe", func(c *echo.Context) error {
		WriteError(c, Conflict("conflict_code", "nope"))
		code = ErrorCode(c)
		return nil
	})
	rec := doRequest(t, s.Handler(), http.MethodGet, "/probe", nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d", rec.Code)
	}
	if code != "conflict_code" {
		t.Errorf("ErrorCode(c) = %q", code)
	}
}

func TestClassifyErrorDetails(t *testing.T) {
	// Ensure JSON body shape matches the shared envelope contract exactly.
	s, _ := newTestServer(t)
	s.Echo.GET("/shape", func(c *echo.Context) error {
		return NotFound("not_found", "widget missing")
	})
	rec := doRequest(t, s.Handler(), http.MethodGet, "/shape", nil, nil)
	var raw bytes.Buffer
	if err := json.Compact(&raw, rec.Body.Bytes()); err != nil {
		t.Fatalf("compact: %v", err)
	}
	want := `{"error":{"code":"not_found","message":"widget missing","request_id":"` + rec.Header().Get(HeaderRequestID) + `"}}`
	if raw.String() != want {
		t.Errorf("body = %s, want %s", raw.String(), want)
	}
}
