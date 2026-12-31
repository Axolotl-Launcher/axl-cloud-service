// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const testToken = "test-service-token"

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t.UTC()
}

type testEnv struct {
	t       *testing.T
	server  *servicekit.Server
	store   *store.MemoryStore
	clock   *testClock
	token   string
	baseURL string
}

func newTestEnv(t *testing.T, mutate ...func(*Options)) *testEnv {
	t.Helper()
	clock := &testClock{now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)}
	st := store.NewMemoryStore()
	cfg := servicekit.DefaultConfig("axl-news")
	cfg.HTTPAddr = ":8086"
	cfg.InternalAddr = ""
	cfg.MaxBodyBytes = 8 * 1024 * 1024
	server, err := servicekit.New(cfg, servicekit.WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("servicekit.New: %v", err)
	}
	opts := Options{
		DefaultLang:   "zh-CN",
		PublicBaseURL: "https://api.axlmc.org",
		ServiceToken:  testToken,
		Now:           clock.Now,
	}
	for _, fn := range mutate {
		fn(&opts)
	}
	Register(server.Echo, st, opts)
	return &testEnv{
		t:       t,
		server:  server,
		store:   st,
		clock:   clock,
		token:   opts.ServiceToken,
		baseURL: opts.PublicBaseURL,
	}
}

func (e *testEnv) request(method, target string, body any, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(v)
	case []byte:
		reader = bytes.NewReader(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			e.t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.server.Echo.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) authHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer " + e.token}
}

func (e *testEnv) publishRaw(article map[string]any, headers map[string]string) *httptest.ResponseRecorder {
	return e.request(http.MethodPost, "/internal/articles/publish", map[string]any{"article": article}, headers)
}

func (e *testEnv) publish(article map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.publishRaw(article, e.authHeaders())
}

func (e *testEnv) mustPublish(article map[string]any) map[string]any {
	e.t.Helper()
	rec := e.publish(article)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("publish status = %d body=%s", rec.Code, rec.Body.String())
	}
	return decodeMap(e.t, rec)
}

func (e *testEnv) withdraw(id string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.request(http.MethodPost, "/internal/articles/"+id+"/withdraw", body, e.authHeaders())
}

func sampleArticle(id string) map[string]any {
	return map[string]any{
		"id":                  id,
		"source_url":          "https://www.minecraft.net/en-us/article/" + id,
		"source_title":        "Source " + id,
		"author":              "Mojang Studios",
		"image_url":           "https://www.minecraft.net/images/" + id + ".jpg",
		"source_published_at": "2026-12-30T08:00:00Z",
		"source_hash":         strings.Repeat("a", 64),
		"title":               "标题 " + id,
		"summary":             "摘要 " + id,
		"body_html":           "<p>正文 <strong>加粗</strong></p>",
		"translation": map[string]any{
			"kind":           "machine",
			"provider":       "openai",
			"model":          "gpt-5",
			"prompt_version": "prompt-v1",
			"translated_at":  "2026-12-31T10:00:00Z",
		},
	}
}

func hashOf(ch byte) string {
	return strings.Repeat(string(ch), 64)
}

func setHash(article map[string]any, hash string) map[string]any {
	article["source_hash"] = hash
	return article
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode JSON body %q: %v", rec.Body.String(), err)
	}
	return out
}

func errorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (code, message, requestID string) {
	t.Helper()
	body := decodeMap(t, rec)
	rawErr, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %s", rec.Body.String())
	}
	code, _ = rawErr["code"].(string)
	message, _ = rawErr["message"].(string)
	requestID, _ = rawErr["request_id"].(string)
	if code == "" || message == "" || requestID == "" {
		t.Fatalf("incomplete error envelope: %v", rawErr)
	}
	if requestID != rec.Header().Get("X-Request-ID") {
		t.Fatalf("request_id %q != header %q", requestID, rec.Header().Get("X-Request-ID"))
	}
	return code, message, requestID
}

func assertError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) (message string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, status, rec.Body.String())
	}
	gotCode, msg, _ := errorEnvelope(t, rec)
	if gotCode != code {
		t.Fatalf("error code = %q, want %q (body=%s)", gotCode, code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	return msg
}

func assertKeys(t *testing.T, obj map[string]any, required []string, optional ...string) {
	t.Helper()
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, k := range required {
		allowed[k] = true
		if _, ok := obj[k]; !ok {
			t.Errorf("missing required key %q in %v", k, obj)
		}
	}
	for _, k := range optional {
		allowed[k] = true
	}
	var extra []string
	for k := range obj {
		if !allowed[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		t.Errorf("unexpected keys %v in %v", extra, obj)
	}
}

func parseJSONTime(t *testing.T, raw any) time.Time {
	t.Helper()
	s, ok := raw.(string)
	if !ok {
		t.Fatalf("timestamp is not a string: %v", raw)
	}
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("parse timestamp %q: %v", s, err)
	}
	return parsed.UTC()
}
