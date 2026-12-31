// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

func newAuthTestServer(t *testing.T, mutate func(*Config)) *Server {
	t.Helper()
	cfg := testConfig()
	if mutate != nil {
		mutate(&cfg)
	}
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.GET("/admin", func(c *echo.Context) error {
		return c.String(http.StatusOK, "admin ok")
	}, s.AdminAuth())
	s.Echo.GET("/service", func(c *echo.Context) error {
		return c.String(http.StatusOK, "service ok")
	}, s.ServiceAuth())
	s.Echo.POST("/webhook", func(c *echo.Context) error {
		body, err := io.ReadAll(c.Request().Body)
		if err != nil {
			return err
		}
		return c.String(http.StatusOK, string(body))
	}, s.GitHubWebhook())
	return s
}

func testGitHubSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestAdminAuth(t *testing.T) {
	s := newAuthTestServer(t, nil)
	cases := []struct {
		name       string
		header     string
		wantStatus int
		wantCode   string
	}{
		{"missing", "", http.StatusUnauthorized, "unauthorized"},
		{"wrong token", "Bearer wrong-secret", http.StatusUnauthorized, "unauthorized"},
		{"wrong scheme", "Basic admin-secret", http.StatusUnauthorized, "unauthorized"},
		{"prefix token", "Bearer admin-secret-extra", http.StatusUnauthorized, "unauthorized"},
		{"empty bearer", "Bearer ", http.StatusUnauthorized, "unauthorized"},
		{"valid", "Bearer admin-secret", http.StatusOK, ""},
		{"valid lowercase scheme", "bearer admin-secret", http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{}
			if tc.header != "" {
				headers[HeaderAuthorization] = tc.header
			}
			rec := doRequest(t, s.Handler(), http.MethodGet, "/admin", nil, headers)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantCode == "" {
				if rec.Body.String() != "admin ok" {
					t.Errorf("body = %q", rec.Body.String())
				}
				return
			}
			env := decodeErrorEnvelope(t, rec)
			if env.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", env.Error.Code, tc.wantCode)
			}
			if !strings.Contains(rec.Header().Get("WWW-Authenticate"), "Bearer") {
				t.Errorf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
			}
		})
	}

	unconfigured := newAuthTestServer(t, func(c *Config) { c.AdminToken = "" })
	rec := doRequest(t, unconfigured.Handler(), http.MethodGet, "/admin", nil, map[string]string{
		HeaderAuthorization: "Bearer anything",
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured status = %d, want 503", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "admin_auth_unconfigured" {
		t.Errorf("code = %q, want admin_auth_unconfigured", env.Error.Code)
	}
}

func TestServiceAuth(t *testing.T) {
	s := newAuthTestServer(t, nil)
	cases := []struct {
		name       string
		headers    map[string]string
		wantStatus int
	}{
		{"missing", nil, http.StatusUnauthorized},
		{"wrong header", map[string]string{HeaderServiceToken: "nope"}, http.StatusUnauthorized},
		{"wrong bearer", map[string]string{HeaderAuthorization: "Bearer nope"}, http.StatusUnauthorized},
		{"header wins when wrong", map[string]string{
			HeaderServiceToken:  "wrong",
			HeaderAuthorization: "Bearer service-secret",
		}, http.StatusUnauthorized},
		{"service token header", map[string]string{HeaderServiceToken: "service-secret"}, http.StatusOK},
		{"bearer token", map[string]string{HeaderAuthorization: "Bearer service-secret"}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, s.Handler(), http.MethodGet, "/service", nil, tc.headers)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK {
				if rec.Body.String() != "service ok" {
					t.Errorf("body = %q", rec.Body.String())
				}
				return
			}
			env := decodeErrorEnvelope(t, rec)
			if env.Error.Code != "unauthorized" {
				t.Errorf("code = %q, want unauthorized", env.Error.Code)
			}
		})
	}

	unconfigured := newAuthTestServer(t, func(c *Config) { c.ServiceToken = "" })
	rec := doRequest(t, unconfigured.Handler(), http.MethodGet, "/service", nil, map[string]string{
		HeaderServiceToken: "anything",
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured status = %d, want 503", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "service_auth_unconfigured" {
		t.Errorf("code = %q, want service_auth_unconfigured", env.Error.Code)
	}
}

func TestGitHubWebhookValid(t *testing.T) {
	s := newAuthTestServer(t, nil)
	body := []byte(`{"action":"published","release":{"id":123}}`)
	rec := doRequest(t, s.Handler(), http.MethodPost, "/webhook", bytesReader(body), map[string]string{
		HeaderGitHubSignature: testGitHubSignature("webhook-secret", body),
		"Content-Type":        "application/json",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(body) {
		t.Errorf("handler body = %q, want %q (raw body must be preserved)", rec.Body.String(), string(body))
	}
}

func TestGitHubWebhookInvalid(t *testing.T) {
	s := newAuthTestServer(t, nil)
	body := []byte(`{"action":"published"}`)
	validSig := testGitHubSignature("webhook-secret", body)
	otherSig := testGitHubSignature("wrong-secret", body)

	cases := []struct {
		name      string
		body      []byte
		signature string
	}{
		{"missing signature", body, ""},
		{"wrong secret", body, otherSig},
		{"tampered body", []byte(`{"action":"deleted"}`), validSig},
		{"bad hex", body, "sha256=zzzz"},
		{"short hex", body, "sha256=abcd"},
		{"missing prefix", body, strings.TrimPrefix(validSig, "sha256=")},
		{"wrong prefix case", body, "SHA256=" + strings.TrimPrefix(validSig, "sha256=")},
		{"not sha256", body, "sha1=" + strings.TrimPrefix(validSig, "sha256=")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{}
			if tc.signature != "" {
				headers[HeaderGitHubSignature] = tc.signature
			}
			rec := doRequest(t, s.Handler(), http.MethodPost, "/webhook", bytesReader(tc.body), headers)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			env := decodeErrorEnvelope(t, rec)
			if env.Error.Code != "invalid_signature" {
				t.Errorf("code = %q, want invalid_signature", env.Error.Code)
			}
		})
	}

	unconfigured := newAuthTestServer(t, func(c *Config) { c.WebhookSecret = "" })
	rec := doRequest(t, unconfigured.Handler(), http.MethodPost, "/webhook", bytesReader(body), map[string]string{
		HeaderGitHubSignature: validSig,
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured status = %d, want 503", rec.Code)
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "webhook_secret_unconfigured" {
		t.Errorf("code = %q, want webhook_secret_unconfigured", env.Error.Code)
	}
}

func TestVerifyGitHubWebhookSignature(t *testing.T) {
	body := []byte("payload")
	secret := "top-secret"
	valid := testGitHubSignature(secret, body)
	upperHex := "sha256=" + strings.ToUpper(strings.TrimPrefix(valid, "sha256="))

	cases := []struct {
		name   string
		secret string
		body   []byte
		header string
		want   bool
	}{
		{"valid", secret, body, valid, true},
		{"valid with surrounding spaces", secret, body, "  " + valid + "  ", true},
		{"valid uppercase hex", secret, body, upperHex, true},
		{"empty secret", "", body, valid, false},
		{"empty header", secret, body, "", false},
		{"wrong secret", "other", body, valid, false},
		{"different body", secret, []byte("payload2"), valid, false},
		{"uppercase prefix", secret, body, "SHA256=" + strings.TrimPrefix(valid, "sha256="), false},
		{"raw hex without prefix", secret, body, strings.TrimPrefix(valid, "sha256="), false},
	}
	for _, tc := range cases {
		if got := VerifyGitHubWebhookSignature(tc.secret, tc.body, tc.header); got != tc.want {
			t.Errorf("%s: VerifyGitHubWebhookSignature = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestGitHubWebhookChunkedBodyLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBodyBytes = 8
	s, err := New(cfg, WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Echo.POST("/webhook", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	}, s.GitHubWebhook())

	body := []byte(`{"action":"this body is longer than eight bytes"}`)
	sig := testGitHubSignature(cfg.WebhookSecret, body)
	rec := doRequest(t, s.Handler(), http.MethodPost, "/webhook", unknownLengthReader{r: bytesReader(body)}, map[string]string{
		HeaderGitHubSignature: sig,
	})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body=%s)", rec.Code, rec.Body.String())
	}
	env := decodeErrorEnvelope(t, rec)
	if env.Error.Code != "payload_too_large" {
		t.Errorf("code = %q, want payload_too_large", env.Error.Code)
	}
}

func TestConstantTimeEqual(t *testing.T) {
	if !ConstantTimeEqual("abc", "abc") {
		t.Error("equal strings should match")
	}
	if ConstantTimeEqual("abc", "abx") {
		t.Error("different strings should not match")
	}
	if ConstantTimeEqual("abc", "abcd") {
		t.Error("different length strings should not match")
	}
	if !ConstantTimeEqual("", "") {
		t.Error("empty strings should match")
	}
}
