// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func testConfig() Config {
	return Config{
		ServiceName:       "test-service",
		Version:           "1.2.3",
		HTTPAddr:          "127.0.0.1:0",
		InternalAddr:      "",
		LogLevel:          "info",
		TrustedProxyCIDRs: DefaultTrustedProxyCIDRs,
		AdminToken:        "admin-secret",
		ServiceToken:      "service-secret",
		WebhookSecret:     "webhook-secret",
		RequestTimeout:    2 * time.Second,
		MaxBodyBytes:      1024,
	}
}

func newTestServer(t *testing.T, opts ...Option) (*Server, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	all := make([]Option, 0, len(opts)+1)
	all = append(all, WithLogWriter(&logs))
	all = append(all, opts...)
	s, err := New(testConfig(), all...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, &logs
}

func doRequest(t *testing.T, h http.Handler, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func doRequestFrom(t *testing.T, h http.Handler, remote, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr = remote
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func bytesReader(b []byte) io.Reader {
	return bytes.NewReader(b)
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode JSON body %q: %v", rec.Body.String(), err)
	}
}

func decodeErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) ErrorEnvelope {
	t.Helper()
	var env ErrorEnvelope
	decodeJSON(t, rec, &env)
	if env.Error.Code == "" {
		t.Fatalf("error envelope missing code: %s", rec.Body.String())
	}
	if env.Error.Message == "" {
		t.Fatalf("error envelope missing message: %s", rec.Body.String())
	}
	if env.Error.RequestID == "" {
		t.Fatalf("error envelope missing request_id: %s", rec.Body.String())
	}
	return env
}
