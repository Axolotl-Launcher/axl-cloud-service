// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

func TestRequestIDPassThrough(t *testing.T) {
	s, _ := newTestServer(t)
	var downstreamHeader string
	s.Echo.GET("/id", func(c *echo.Context) error {
		downstreamHeader = c.Request().Header.Get(HeaderRequestID)
		return c.String(http.StatusOK, RequestID(c))
	})

	const incoming = "req-123_ABC.def"
	rec := doRequest(t, s.Handler(), http.MethodGet, "/id", nil, map[string]string{HeaderRequestID: incoming})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get(HeaderRequestID); got != incoming {
		t.Errorf("response X-Request-ID = %q, want %q", got, incoming)
	}
	if got := rec.Body.String(); got != incoming {
		t.Errorf("RequestID(c) = %q, want %q", got, incoming)
	}
	if downstreamHeader != incoming {
		t.Errorf("downstream request header = %q, want %q", downstreamHeader, incoming)
	}
}

func TestRequestIDRejectsUnsafeValues(t *testing.T) {
	tooLong := strings.Repeat("a", 129)
	cases := []struct {
		name string
		set  func(*http.Request)
	}{
		{"missing", func(*http.Request) {}},
		{"empty", func(r *http.Request) { r.Header.Set(HeaderRequestID, "") }},
		{"space", func(r *http.Request) { r.Header.Set(HeaderRequestID, "abc def") }},
		{"tab", func(r *http.Request) { r.Header.Set(HeaderRequestID, "abc\tdef") }},
		{"newline", func(r *http.Request) { r.Header.Set(HeaderRequestID, "abc\ndef") }},
		{"control", func(r *http.Request) { r.Header.Set(HeaderRequestID, "abc\x01def") }},
		{"del", func(r *http.Request) { r.Header.Set(HeaderRequestID, "abc\x7fdef") }},
		{"non-ascii", func(r *http.Request) { r.Header.Set(HeaderRequestID, "abcé") }},
		{"too long", func(r *http.Request) { r.Header.Set(HeaderRequestID, tooLong) }},
		{"multiple headers", func(r *http.Request) {
			r.Header.Add(HeaderRequestID, "one")
			r.Header.Add(HeaderRequestID, "two")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestServer(t)
			s.Echo.GET("/id", func(c *echo.Context) error {
				return c.String(http.StatusOK, RequestID(c))
			})

			req := httptest.NewRequest(http.MethodGet, "/id", nil)
			tc.set(req)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)

			id := rec.Body.String()
			if id == "" {
				t.Fatalf("expected generated request id")
			}
			if id == tooLong || id == "one" || id == "abc def" {
				t.Fatalf("unsafe id was accepted: %q", id)
			}
			parsed, err := uuid.Parse(id)
			if err != nil {
				t.Fatalf("generated request id %q is not a UUID: %v", id, err)
			}
			if parsed.Version() != 4 {
				t.Errorf("generated UUID version = %d, want 4", parsed.Version())
			}
			if got := rec.Header().Get(HeaderRequestID); got != id {
				t.Errorf("response header = %q, body = %q", got, id)
			}
		})
	}
}

func TestValidRequestIDBounds(t *testing.T) {
	if !validRequestID("a") {
		t.Error("1-char id should be valid")
	}
	if !validRequestID(strings.Repeat("~", 128)) {
		t.Error("128-char printable id should be valid")
	}
	if validRequestID(strings.Repeat("~", 129)) {
		t.Error("129-char id should be invalid")
	}
	if validRequestID("") {
		t.Error("empty id should be invalid")
	}
	if validRequestID("abc def") {
		t.Error("id with space should be invalid")
	}
	if validRequestID("abc\x7f") {
		t.Error("id with DEL should be invalid")
	}
	if !validRequestID("AZaz09-_.~!#$%&'()*+,/:;=?@[]") {
		t.Error("printable ASCII id should be valid")
	}
}

func TestRequestIDOnErrorResponses(t *testing.T) {
	s, _ := newTestServer(t)
	rec := doRequest(t, s.Handler(), http.MethodGet, "/missing", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	headerID := rec.Header().Get(HeaderRequestID)
	if headerID == "" {
		t.Fatal("missing X-Request-ID header on 404")
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.RequestID != headerID {
		t.Errorf("envelope request_id = %q, header = %q", env.Error.RequestID, headerID)
	}
	if _, err := uuid.Parse(headerID); err != nil {
		t.Errorf("header id is not a UUID: %v", err)
	}
}
