// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/signing"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const (
	testAdminToken = "test-admin-token"
	testKeyID      = "test-key-1"
)

var testSeed = bytes.Repeat([]byte{0x42}, 32)

type testEnv struct {
	t        *testing.T
	store    *store.MemoryStore
	signer   *signing.Signer
	api      *Handler
	server   *servicekit.Server
	now      time.Time
	fixedNow *time.Time
	adminTok string
	feedAge  time.Duration
	handler  http.Handler
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvWith(t, testAdminToken, nil)
}

func newTestEnvWith(t *testing.T, adminToken string, customize func(*Options)) *testEnv {
	t.Helper()
	return newTestEnvWithConfig(t, adminToken, customize, nil)
}

func newTestEnvWithConfig(t *testing.T, adminToken string, customize func(*Options), customizeCfg func(*servicekit.Config)) *testEnv {
	t.Helper()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	env := &testEnv{
		t:        t,
		store:    store.NewMemoryStoreAt(now),
		now:      now,
		fixedNow: &now,
		adminTok: adminToken,
		feedAge:  time.Hour,
	}
	signer, err := signing.NewSigner(testSeed, testKeyID, nil)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	env.signer = signer
	opts := Options{
		AdminToken: adminToken,
		FeedMaxAge: env.feedAge,
		Now: func() time.Time {
			return *env.fixedNow
		},
	}
	if customize != nil {
		customize(&opts)
	}
	cfg := servicekit.DefaultConfig("axl-security-test")
	cfg.AdminToken = opts.AdminToken
	cfg.LogLevel = "error"
	if customizeCfg != nil {
		customizeCfg(&cfg)
	}
	srv, err := servicekit.New(cfg,
		servicekit.WithLogWriter(io.Discard),
		servicekit.WithAccessLog(false),
		servicekit.WithMetrics(false),
	)
	if err != nil {
		t.Fatalf("new servicekit server: %v", err)
	}
	env.server = srv
	opts.Auth = srv
	apiHandler, err := Register(srv.Echo, env.store, signer, opts)
	if err != nil {
		t.Fatalf("register routes: %v", err)
	}
	env.api = apiHandler
	env.handler = srv.Handler()
	return env
}

func (e *testEnv) advance(d time.Duration) {
	*e.fixedNow = e.fixedNow.Add(d)
	e.now = *e.fixedNow
}

func (e *testEnv) do(method, path string, headers map[string]string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader io.Reader
	switch v := body.(type) {
	case nil:
		reader = nil
	case []byte:
		reader = bytes.NewReader(v)
	case string:
		reader = strings.NewReader(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, "http://example.test"+path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) adminHeaders(extra map[string]string) map[string]string {
	headers := map[string]string{"Authorization": "Bearer " + testAdminToken}
	for key, value := range extra {
		headers[key] = value
	}
	return headers
}

func (e *testEnv) feedHeaders() map[string]string {
	return map[string]string{
		HeaderSource:          "auto",
		HeaderLauncherVersion: "1.10.0",
	}
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode JSON body %q: %v", rec.Body.String(), err)
	}
	return out
}

func errorObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := decodeJSON(t, rec)
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("response has no error envelope: %s", rec.Body.String())
	}
	return errObj
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	code, _ := errorObject(t, rec)["code"].(string)
	return code
}

func expectError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, status, rec.Body.String())
	}
	errObj := errorObject(t, rec)
	if errObj["code"] != code {
		t.Fatalf("error.code = %v, want %q; body=%s", errObj["code"], code, rec.Body.String())
	}
	if rid, _ := errObj["request_id"].(string); rid == "" {
		t.Fatalf("error.request_id missing: %s", rec.Body.String())
	}
	if got := rec.Header().Get("X-Request-ID"); got == "" || got != errObj["request_id"] {
		t.Fatalf("X-Request-ID = %q, error.request_id = %v", got, errObj["request_id"])
	}
	return errObj
}

func expectValidationError(t *testing.T, rec *httptest.ResponseRecorder, reason string) map[string]any {
	t.Helper()
	errObj := expectError(t, rec, http.StatusBadRequest, "validation_failed")
	if reason != "" {
		details, _ := errObj["details"].(map[string]any)
		if details == nil || details["reason"] != reason {
			t.Fatalf("validation details = %v, want reason %q", errObj["details"], reason)
		}
		if field, _ := details["field"].(string); field == "" {
			t.Fatalf("validation details missing field: %v", details)
		}
	}
	return errObj
}

func validAdvisoryBody() map[string]any {
	return map[string]any{
		"title":       "Critical example vulnerability",
		"summary":     "A short summary of the issue.",
		"severity":    "high",
		"impact":      "Attackers can do bad things.",
		"remediation": "Upgrade to the fixed version.",
		"references":  []string{"https://example.com/advisory/1"},
	}
}

func validRuleBody(advisoryID string) map[string]any {
	return map[string]any{
		"advisory_id": advisoryID,
		"action":      "block_launch",
		"match": map[string]any{
			"predicate": map[string]any{
				"component":     "minecraft",
				"version_range": ">=1.20.1 <1.21.0",
			},
		},
		"remediation": map[string]any{
			"message": "Upgrade or disable the affected mod.",
			"fixed_versions": []any{
				map[string]any{"component": "minecraft", "version": "1.21.1"},
			},
			"disable_component": map[string]any{
				"component": "mod",
				"mod_id":    "example-mod",
				"hint":      "Disable the mod until it is updated.",
			},
			"restore_hint":        "Re-enable the mod after upgrading.",
			"modpack_locked_hint": "Update the modpack.",
		},
	}
}

func (e *testEnv) createAdvisory(body map[string]any) (id string, etag string, resp map[string]any) {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/admin/security/advisories", e.adminHeaders(nil), body)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("create advisory status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp = decodeJSON(e.t, rec)
	id, _ = resp["id"].(string)
	return id, rec.Header().Get("ETag"), resp
}

func (e *testEnv) createRule(advisoryID string, body map[string]any) (id string, etag string, resp map[string]any) {
	e.t.Helper()
	if body == nil {
		body = validRuleBody(advisoryID)
	}
	rec := e.do(http.MethodPost, "/v1/admin/security/rules", e.adminHeaders(nil), body)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("create rule status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp = decodeJSON(e.t, rec)
	id, _ = resp["id"].(string)
	return id, rec.Header().Get("ETag"), resp
}

func asSlice(t *testing.T, v any) []any {
	t.Helper()
	out, ok := v.([]any)
	if !ok {
		t.Fatalf("value is not an array: %#v", v)
	}
	return out
}
