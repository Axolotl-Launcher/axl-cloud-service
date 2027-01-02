// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/gateway/internal/routes"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func TestReadSlotTargetPreservesControlRoutesAndOperatorTargets(t *testing.T) {
	gateway := App{cfg: Config{ReadSlot: "blue"}}
	for _, tc := range []struct {
		class   routes.RouteClass
		profile string
		url     string
		want    string
	}{
		{routes.ClassUpdatesPublic, "new", "http://updates:8082", "http://blue-updates:8082"},
		{routes.ClassUpdatesAdmin, "new", "http://updates:8082", "http://updates:8082"},
		{routes.ClassUpdatesWebhook, "new", "http://updates:8082", "http://updates:8082"},
		{routes.ClassAssetsDownload, "new", "http://assets:8083", "http://blue-assets:8083"},
		{routes.ClassAdminUI, "new", "http://axoadmin:3000", "http://blue-axoadmin:3000"},
		{routes.ClassUpdatesPublic, "legacy", "http://updates:8082", "http://updates:8082"},
		{routes.ClassUpdatesPublic, "new", "https://alternate.example", "https://alternate.example"},
	} {
		t.Run(string(tc.class)+"/"+tc.profile+"/"+tc.url, func(t *testing.T) {
			upstream, _ := routes.ClassUpstream(tc.class)
			target, err := parseRoutingURL(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			got := gateway.readSlotTarget(tc.class, routingClassResolution{
				upstream: upstream, profile: tc.profile, rawURL: tc.url, target: target,
			})
			if got.rawURL != tc.want || got.target.String() != tc.want || target.String() != tc.url {
				t.Fatalf("resolved URL = %s (%s), original = %s; want %s, %s", got.rawURL, got.target, target, tc.want, tc.url)
			}
		})
	}
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func routingFileJSON(t *testing.T, revision int, profilesJSON, classesJSON string) string {
	t.Helper()
	if profilesJSON == "" {
		profilesJSON = `{
			"updates": {"legacy": "http://127.0.0.1:18082", "new": "http://127.0.0.1:28082"},
			"assets": {"legacy": "http://127.0.0.1:18082", "new": "http://127.0.0.1:28083"},
			"announcements": {"legacy": "http://127.0.0.1:18081", "new": "http://127.0.0.1:28081"},
			"mirrors": {"new": "http://127.0.0.1:28084"},
			"security": {"new": "http://127.0.0.1:28085"},
			"news": {"new": "http://127.0.0.1:28086"},
			"analytics": {"new": "http://127.0.0.1:28087"},
			"axoadmin": {"new": "http://127.0.0.1:21000"}
		}`
	}
	if classesJSON == "" {
		classesJSON = `{}`
	}
	return `{"revision":` + itoa(revision) + `,"profiles":` + profilesJSON + `,"classes":` + classesJSON + `}`
}

func itoa(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func testProfiles(updatesLegacy, updatesNew, assetsLegacy, assetsNew, announcementsLegacy, announcementsNew string) string {
	return `{
		"updates": {"legacy": "` + updatesLegacy + `", "new": "` + updatesNew + `"},
		"assets": {"legacy": "` + assetsLegacy + `", "new": "` + assetsNew + `"},
		"announcements": {"legacy": "` + announcementsLegacy + `", "new": "` + announcementsNew + `"},
		"mirrors": {"new": "` + updatesNew + `"},
		"security": {"new": "` + updatesNew + `"},
		"news": {"new": "` + updatesNew + `"},
		"analytics": {"new": "` + updatesNew + `"},
		"axoadmin": {"new": "` + updatesNew + `"}
	}`
}

func atomicWriteFile(t *testing.T, path, content string) {
	t.Helper()
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".routing-*.tmp")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	tmpName := tmp.Name()
	if _, err := io.WriteString(tmp, content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		t.Fatalf("write temp routing file: %v", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		t.Fatalf("close temp routing file: %v", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		t.Fatalf("rename routing file: %v", err)
	}
}

func waitForRoutingStatus(t *testing.T, app *App, timeout time.Duration, predicate func(RoutingStatus) bool) RoutingStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		status := app.RoutingStatus()
		if predicate(status) {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("routing status condition not met within %s; last status: %+v", timeout, status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) requestWithHost(method, host, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if host != "" {
		req.Host = host
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func TestParseRoutingConfigValid(t *testing.T) {
	t.Parallel()

	valid := routingFileJSON(t, 3, "", `{"updates.public":"legacy"}`)
	spec, err := parseRoutingConfig([]byte(valid))
	if err != nil {
		t.Fatalf("parseRoutingConfig valid: %v", err)
	}
	if spec.revision != 3 {
		t.Errorf("revision = %d, want 3", spec.revision)
	}
	if got := spec.classes[routes.ClassUpdatesPublic].profile; got != "legacy" {
		t.Errorf("updates.public profile = %q, want legacy", got)
	}
	if got := spec.classes[routes.ClassUpdatesAdmin].profile; got != "new" {
		t.Errorf("updates.admin default profile = %q, want new", got)
	}
	if got := spec.classes[routes.ClassAdminUI].upstream; got != routes.UpstreamAxoadmin {
		t.Errorf("admin.ui upstream = %q, want axoadmin", got)
	}

	t.Run("revision omitted defaults to zero", func(t *testing.T) {
		t.Parallel()
		data := `{"profiles":` + testProfiles("http://a:1", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3") + `,"classes":{}}`
		spec, err := parseRoutingConfig([]byte(data))
		if err != nil {
			t.Fatalf("parseRoutingConfig: %v", err)
		}
		if spec.revision != 0 {
			t.Errorf("revision = %d, want 0", spec.revision)
		}
	})

	t.Run("base path and https allowed", func(t *testing.T) {
		t.Parallel()
		data := `{"profiles":` + testProfiles("https://legacy.example/base", "http://new.example:8082/base", "http://a:1", "http://b:2", "http://a:1", "http://b:3") + `,"classes":{}}`
		if _, err := parseRoutingConfig([]byte(data)); err != nil {
			t.Fatalf("parseRoutingConfig: %v", err)
		}
	})
}

func TestRoutingExampleFileValid(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "..", "..", "deploy", "routing", "routing.example.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read routing example: %v", err)
	}
	spec, err := parseRoutingConfig(data)
	if err != nil {
		t.Fatalf("routing example invalid: %v", err)
	}
	if spec.revision != 1 {
		t.Errorf("example revision = %d, want 1", spec.revision)
	}
	for _, class := range routes.AllClasses() {
		resolution, ok := spec.classes[class]
		if !ok {
			t.Errorf("example missing class %s", class)
			continue
		}
		if resolution.profile != "new" {
			t.Errorf("example class %s profile = %q, want new", class, resolution.profile)
		}
	}
}

func TestParseRoutingConfigInvalid(t *testing.T) {
	t.Parallel()

	validProfiles := testProfiles("http://a:1", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3")
	validClasses := `{}`

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "unknown top-level field",
			raw:  `{"revision":1,"profiles":` + validProfiles + `,"classes":{},"extra":true}`,
			want: "unknown field",
		},
		{
			name: "unknown upstream",
			raw: `{"profiles":{` +
				`"updates":{"new":"http://b:1"},"assets":{"new":"http://b:2"},"announcements":{"new":"http://b:3"},"mirrors":{"new":"http://b:4"},"security":{"new":"http://b:5"},"news":{"new":"http://b:6"},"analytics":{"new":"http://b:7"},"axoadmin":{"new":"http://b:8"},"sponsors":{"new":"http://b:9"}},` +
				`"classes":{}}`,
			want: "unknown upstream",
		},
		{
			name: "unknown class",
			raw:  routingFileJSON(t, 1, validProfiles, `{"updates.future":"new"}`),
			want: "unknown route class",
		},
		{
			name: "class profile missing for upstream",
			raw:  routingFileJSON(t, 1, validProfiles, `{"updates.public":"green"}`),
			want: "not defined for upstream updates",
		},
		{
			name: "omitted class missing new profile",
			raw:  routingFileJSON(t, 1, `{"updates":{"legacy":"http://a:1"},"assets":{"new":"http://b:2"},"announcements":{"new":"http://b:3"},"mirrors":{"new":"http://b:4"},"security":{"new":"http://b:5"},"news":{"new":"http://b:6"},"analytics":{"new":"http://b:7"},"axoadmin":{"new":"http://b:8"}}`, `{}`),
			want: `profile "new" is not defined for upstream updates`,
		},
		{
			name: "missing profiles object",
			raw:  `{"revision":1,"classes":{}}`,
			want: "profiles object is required",
		},
		{
			name: "null profiles upstream",
			raw:  `{"profiles":{"updates":null},"classes":{}}`,
			want: "must be an object",
		},
		{
			name: "invalid profile name uppercase",
			raw:  routingFileJSON(t, 1, strings.Replace(validProfiles, `"new": "http://b:1"`, `"New": "http://b:1"`, 1), validClasses),
			want: "invalid profile name",
		},
		{
			name: "invalid profile name too long",
			raw:  routingFileJSON(t, 1, strings.Replace(validProfiles, `"new": "http://b:1"`, `"`+strings.Repeat("a", 33)+`": "http://b:1"`, 1), validClasses),
			want: "invalid profile name",
		},
		{
			name: "profile name starts with dash",
			raw:  routingFileJSON(t, 1, strings.Replace(validProfiles, `"new": "http://b:1"`, `"-new": "http://b:1"`, 1), validClasses),
			want: "invalid profile name",
		},
		{
			name: "bad URL scheme",
			raw:  routingFileJSON(t, 1, testProfiles("ftp://a:1", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3"), validClasses),
			want: "http or https",
		},
		{
			name: "relative URL",
			raw:  routingFileJSON(t, 1, testProfiles("/relative", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3"), validClasses),
			want: "http or https",
		},
		{
			name: "URL with credentials",
			raw:  routingFileJSON(t, 1, testProfiles("http://user:pass@a:1", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3"), validClasses),
			want: "credentials",
		},
		{
			name: "URL with query",
			raw:  routingFileJSON(t, 1, testProfiles("http://a:1?x=1", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3"), validClasses),
			want: "query or fragment",
		},
		{
			name: "URL with fragment",
			raw:  routingFileJSON(t, 1, testProfiles("http://a:1#frag", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3"), validClasses),
			want: "query or fragment",
		},
		{
			name: "URL with surrounding whitespace",
			raw:  routingFileJSON(t, 1, testProfiles(" http://a:1", "http://b:1", "http://a:1", "http://b:2", "http://a:1", "http://b:3"), validClasses),
			want: "whitespace",
		},
		{
			name: "negative revision",
			raw:  `{"revision":-1,"profiles":` + validProfiles + `,"classes":{}}`,
			want: "revision",
		},
		{
			name: "non-integer revision",
			raw:  `{"revision":1.5,"profiles":` + validProfiles + `,"classes":{}}`,
			want: "revision",
		},
		{
			name: "duplicate class key",
			raw:  `{"revision":1,"profiles":` + validProfiles + `,"classes":{"updates.public":"legacy","updates.public":"new"}}`,
			want: "duplicate key",
		},
		{
			name: "duplicate profile key",
			raw:  `{"revision":1,"profiles":{"updates":{"new":"http://b:1","new":"http://c:1"},"assets":{"new":"http://b:2"},"announcements":{"new":"http://b:3"},"mirrors":{"new":"http://b:4"},"security":{"new":"http://b:5"},"news":{"new":"http://b:6"},"analytics":{"new":"http://b:7"},"axoadmin":{"new":"http://b:8"}},"classes":{}}`,
			want: "duplicate key",
		},
		{
			name: "trailing data",
			raw:  routingFileJSON(t, 1, validProfiles, validClasses) + `{}`,
			want: "trailing data",
		},
		{
			name: "malformed JSON",
			raw:  `{"revision":`,
			want: "invalid routing JSON",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseRoutingConfig([]byte(tc.raw))
			if err == nil {
				t.Fatalf("parseRoutingConfig(%s) succeeded, want error containing %q", tc.name, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("parseRoutingConfig error = %q, want containing %q", err.Error(), tc.want)
			}
		})
	}
}

func TestRoutingFileStartupInvalidFails(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	if err := os.WriteFile(path, []byte(`{"revision":1,"profiles":{"updates":{"new":"ftp://bad"}},"classes":{}}`), 0o600); err != nil {
		t.Fatalf("write routing file: %v", err)
	}
	cfg := DefaultConfig()
	cfg.RoutingFile = path
	_, err := New(cfg, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if err == nil {
		t.Fatal("New with invalid routing file succeeded, want startup error")
	}
	if !strings.Contains(err.Error(), "routing file") {
		t.Errorf("error = %q, want mention of routing file", err.Error())
	}
}

func TestRoutingFileMissingAtStartupThenAppears(t *testing.T) {
	t.Parallel()

	updatesNew := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "new-updates")
	})
	updatesLegacy := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "legacy-updates")
	})
	envFallback := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "env-fallback")
	})

	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	var logBuf syncLogBuffer
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Updates = envFallback.URL
			cfg.RoutingFile = path
			cfg.RoutingPollInterval = 10 * time.Millisecond
		},
		appOpts: []Option{WithLogger(slog.New(slog.NewJSONHandler(&logBuf, nil)))},
	})

	status := h.app.RoutingStatus()
	if !status.Enabled {
		t.Error("Enabled = false, want true")
	}
	if status.Source != path {
		t.Errorf("Source = %q, want %q", status.Source, path)
	}
	if status.Revision != 0 {
		t.Errorf("Revision = %d, want 0 before file appears", status.Revision)
	}
	if status.LastError == "" {
		t.Error("LastError = empty, want missing-file error")
	}
	if got := status.Classes["updates.public"].URL; got != envFallback.URL {
		t.Errorf("fallback updates.public URL = %q, want %q", got, envFallback.URL)
	}
	if !strings.Contains(logBuf.String(), "routing file not found at startup") {
		t.Errorf("startup warning missing from logs: %s", logBuf.String())
	}

	rec := h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "env-fallback" {
		t.Fatalf("fallback request = %d %q, want env fallback", rec.Code, rec.Body.String())
	}

	file := routingFileJSON(t, 1, testProfiles(updatesLegacy.URL, updatesNew.URL, updatesLegacy.URL, updatesNew.URL, updatesLegacy.URL, updatesNew.URL), `{"updates.public":"new"}`)
	atomicWriteFile(t, path, file)

	status = waitForRoutingStatus(t, h.app, 2*time.Second, func(s RoutingStatus) bool {
		return s.Revision == 1 && s.LastError == ""
	})
	if status.LoadedAt == "" {
		t.Error("LoadedAt = empty after load")
	}
	if got := status.Classes["updates.public"].Profile; got != "new" {
		t.Errorf("updates.public profile = %q, want new", got)
	}
	if got := status.Classes["updates.public"].URL; got != updatesNew.URL {
		t.Errorf("updates.public URL = %q, want %q", got, updatesNew.URL)
	}

	rec = h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "new-updates" {
		t.Fatalf("request after load = %d %q, want new-updates", rec.Code, rec.Body.String())
	}
}

func TestRoutingHotReloadSwitchAndInvalidKeepsLastGood(t *testing.T) {
	t.Parallel()

	legacy := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "legacy")
	})
	updated := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "new")
	})

	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	profiles := testProfiles(legacy.URL, updated.URL, legacy.URL, updated.URL, legacy.URL, updated.URL)
	atomicWriteFile(t, path, routingFileJSON(t, 1, profiles, `{"updates.public":"legacy"}`))

	registry := prometheus.NewRegistry()
	var logBuf syncLogBuffer
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.RoutingFile = path
			cfg.RoutingPollInterval = time.Hour
		},
		appOpts: []Option{WithLogger(slog.New(slog.NewJSONHandler(&logBuf, nil)))},
		srvOpts: []servicekit.Option{servicekit.WithMetricsRegistry(registry)},
	})
	if err := h.srv.RegisterCollector(h.app.RoutingCollector()); err != nil {
		t.Fatalf("RegisterCollector: %v", err)
	}

	status := h.app.RoutingStatus()
	if status.Revision != 1 {
		t.Fatalf("initial revision = %d, want 1", status.Revision)
	}
	rec := h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "legacy" {
		t.Fatalf("request with legacy profile = %d %q, want legacy", rec.Code, rec.Body.String())
	}

	// Hot reload to profile new (drive the poller step deterministically).
	atomicWriteFile(t, path, routingFileJSON(t, 2, profiles, `{"updates.public":"new"}`))
	h.app.checkRoutingFile()
	waitForRoutingStatus(t, h.app, 2*time.Second, func(s RoutingStatus) bool {
		return s.Revision == 2 && s.Classes["updates.public"].Profile == "new"
	})
	rec = h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "new" {
		t.Fatalf("request after reload = %d %q, want new", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logBuf.String(), `"old_revision":1`) || !strings.Contains(logBuf.String(), `"new_revision":2`) {
		t.Errorf("reload log missing old/new revision: %s", logBuf.String())
	}

	// Invalid reload keeps revision 2 and keeps serving the last good config.
	atomicWriteFile(t, path, `{"revision":3,"profiles":{"updates":{"new":"not-a-url"}},"classes":{}}`)
	h.app.checkRoutingFile()
	waitForRoutingStatus(t, h.app, 2*time.Second, func(s RoutingStatus) bool {
		return s.Revision == 2 && s.LastError != ""
	})
	rec = h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "new" {
		t.Fatalf("request after invalid reload = %d %q, want new", rec.Code, rec.Body.String())
	}

	metric := gatherRoutingMetric(t, registry, "gateway_routing_revision")
	if metric != 2 {
		t.Errorf("gateway_routing_revision = %v, want 2", metric)
	}
	successCount := gatherRoutingReloadCounter(t, registry, "success")
	errorCount := gatherRoutingReloadCounter(t, registry, "error")
	if successCount != 2 {
		t.Errorf("reload success counter = %v, want 2 (initial load + valid reload)", successCount)
	}
	if errorCount != 1 {
		t.Errorf("reload error counter = %v, want 1; logs:\n%s", errorCount, logBuf.String())
	}

	// Unchanged invalid content must not keep incrementing the error counter.
	h.app.checkRoutingFile()
	h.app.checkRoutingFile()
	if got := gatherRoutingReloadCounter(t, registry, "error"); got != 1 {
		t.Errorf("reload error counter after unchanged invalid polls = %v, want 1", got)
	}

	// Recover with a valid revision 4.
	atomicWriteFile(t, path, routingFileJSON(t, 4, profiles, `{"updates.public":"legacy"}`))
	h.app.checkRoutingFile()
	waitForRoutingStatus(t, h.app, 2*time.Second, func(s RoutingStatus) bool {
		return s.Revision == 4 && s.LastError == ""
	})
	rec = h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "legacy" {
		t.Fatalf("request after recovery = %d %q, want legacy", rec.Code, rec.Body.String())
	}
	if got := gatherRoutingMetric(t, registry, "gateway_routing_revision"); got != 4 {
		t.Errorf("gateway_routing_revision after recovery = %v, want 4", got)
	}
	if got := gatherRoutingReloadCounter(t, registry, "success"); got != 3 {
		t.Errorf("reload success counter after recovery = %v, want 3", got)
	}
}

func gatherRoutingMetric(t *testing.T, registry *prometheus.Registry, name string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		if len(family.GetMetric()) == 0 {
			t.Fatalf("metric %s has no samples", name)
		}
		return family.GetMetric()[0].GetGauge().GetValue()
	}
	t.Fatalf("metric %s not found", name)
	return 0
}

func gatherRoutingReloadCounter(t *testing.T, registry *prometheus.Registry, result string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, family := range families {
		if family.GetName() != "gateway_routing_reloads_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "result" && label.GetValue() == result {
					return metric.GetCounter().GetValue()
				}
			}
		}
	}
	t.Fatalf("gateway_routing_reloads_total{result=%q} not found", result)
	return 0
}

func TestRoutingAssetTimeout(t *testing.T) {
	t.Parallel()

	t.Run("assets and downloads use asset response header timeout", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		slow := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })

		dir := t.TempDir()
		path := filepath.Join(dir, "routing.json")
		profiles := testProfiles(slow.URL, slow.URL, slow.URL, slow.URL, slow.URL, slow.URL)
		atomicWriteFile(t, path, routingFileJSON(t, 1, profiles, `{}`))

		proxyCfg := DefaultProxyConfig()
		proxyCfg.ResponseHeaderTimeout = 2 * time.Second
		proxyCfg.AssetsResponseHeaderTimeout = 40 * time.Millisecond
		h := newHarness(t, harnessOptions{
			mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.RoutingFile = path
				cfg.RoutingPollInterval = 20 * time.Millisecond
			},
			appOpts: []Option{WithProxyConfig(proxyCfg), WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))},
		})

		for _, target := range []string{"/dist/1.0.0/app.zip", "/dl/1.0.0/app.zip"} {
			start := time.Now()
			rec := h.request(http.MethodGet, target, nil, nil, "")
			if rec.Code != http.StatusGatewayTimeout {
				t.Fatalf("%s status = %d, want 504; body=%s", target, rec.Code, rec.Body.String())
			}
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Errorf("%s took %s, want asset timeout well under 1s", target, elapsed)
			}
		}
	})

	t.Run("general classes use general response header timeout", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		slow := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })

		dir := t.TempDir()
		path := filepath.Join(dir, "routing.json")
		profiles := testProfiles(slow.URL, slow.URL, slow.URL, slow.URL, slow.URL, slow.URL)
		atomicWriteFile(t, path, routingFileJSON(t, 1, profiles, `{}`))

		proxyCfg := DefaultProxyConfig()
		proxyCfg.ResponseHeaderTimeout = 40 * time.Millisecond
		proxyCfg.AssetsResponseHeaderTimeout = 2 * time.Second
		h := newHarness(t, harnessOptions{
			mutate: func(cfg *Config) {
				cfg.CloudflareOnly = false
				cfg.RoutingFile = path
				cfg.RoutingPollInterval = 20 * time.Millisecond
			},
			appOpts: []Option{WithProxyConfig(proxyCfg), WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))},
		})

		start := time.Now()
		rec := h.request(http.MethodGet, "/latest", nil, nil, "")
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("/latest status = %d, want 504; body=%s", rec.Code, rec.Body.String())
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("/latest took %s, want general timeout well under 1s", elapsed)
		}
	})
}

func TestAdminUIHostRouting(t *testing.T) {
	t.Parallel()

	admin := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Seen", "axoadmin")
		_, _ = io.WriteString(w, "admin:"+r.Method+":"+r.URL.Path)
	})
	updates := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Seen", "updates")
		_, _ = io.WriteString(w, "updates:"+r.Method+":"+r.URL.Path)
	})
	announcements := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Seen", "announcements")
		_, _ = io.WriteString(w, "announcements")
	})

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Axoadmin = admin.URL
		cfg.Upstreams.Updates = updates.URL
		cfg.Upstreams.Announcements = announcements.URL
	}})

	// Admin host routes any path/method to axoadmin without the gateway admin
	// header gate and without CORS headers.
	rec := h.requestWithHost(http.MethodPost, "admin.axlmc.org", "/api/admin/updates/foo", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin host status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Upstream-Seen"); got != "axoadmin" {
		t.Errorf("admin host upstream = %q, want axoadmin", got)
	}
	if strings.Contains(rec.Body.String(), "updates:") {
		t.Errorf("admin host request hit updates upstream: %s", rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("admin.ui response has CORS header %q, want none", got)
	}

	// admin-new host also routes to axoadmin, including public announcement paths.
	rec = h.requestWithHost(http.MethodGet, "admin-new.axlmc.org.", "/api/public/announcements?version=1.0.0", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Upstream-Seen") != "axoadmin" {
		t.Fatalf("admin-new announcements = %d upstream=%q body=%s", rec.Code, rec.Header().Get("X-Upstream-Seen"), rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("admin.ui public path has CORS header %q, want none", got)
	}

	// Same path on the public API host keeps updates.admin and its admin gate.
	rec = h.requestWithHost(http.MethodPost, "api.axlmc.org", "/api/admin/updates/foo", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("api host admin path without auth status = %d, want 401", rec.Code)
	}
	rec = h.requestWithHost(http.MethodPost, "api.axlmc.org", "/api/admin/updates/foo", map[string]string{"Authorization": "Bearer token"})
	if rec.Code != http.StatusOK || rec.Header().Get("X-Upstream-Seen") != "updates" {
		t.Fatalf("api host admin path with auth = %d upstream=%q", rec.Code, rec.Header().Get("X-Upstream-Seen"))
	}

	// Public announcements on the API host still go to announcements with CORS.
	rec = h.requestWithHost(http.MethodGet, "api.axlmc.org", "/api/public/announcements", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Upstream-Seen") != "announcements" {
		t.Fatalf("api host announcements = %d upstream=%q", rec.Code, rec.Header().Get("X-Upstream-Seen"))
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("announcements CORS = %q, want *", got)
	}

	if got := analyticsRouteClass(routes.Result{Outcome: routes.OutcomeMatched, Class: routes.ClassAdminUI, Upstream: routes.UpstreamAxoadmin}, "/api/admin/updates/foo"); got != "admin" {
		t.Errorf("analyticsRouteClass(admin.ui) = %q, want admin", got)
	}
}

func TestAdminUIForwardedOrigin(t *testing.T) {
	t.Parallel()

	const host = "admin.axlmc.org"
	const path = "/api/admin/announcements/local-draft/publish"
	const proxy = "172.28.0.1:1234"
	admin := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Seen-Host", r.Host)
		w.Header().Set("Seen-Forwarded-Host", r.Header.Get("X-Forwarded-Host"))
		w.Header().Set("Seen-Proto", r.Header.Get("X-Forwarded-Proto"))
		w.Header().Set("Seen-Origin", r.Header.Get("Origin"))
		w.WriteHeader(http.StatusNoContent)
	})
	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.ServiceKit.TrustedProxyCIDRs = "172.28.0.0/16"
		cfg.Upstreams.Axoadmin = admin.URL
	}})

	for _, tc := range []struct {
		name, peer, scheme, origin string
		forwarded                  []string
		wantProto                  string
	}{
		{"TLS terminated at proxy", proxy, "http", "https://" + host, []string{"https"}, "https"},
		{"cross-site origin stays distinct", proxy, "http", "https://other.example", []string{"https"}, "https"},
		{"untrusted peer", "127.0.0.1:1234", "http", "https://" + host, []string{"https"}, "http"},
		{"no forwarded scheme", proxy, "http", "https://" + host, nil, "http"},
		{"ambiguous scheme", proxy, "http", "https://" + host, []string{"https, http"}, "http"},
		{"duplicate headers", proxy, "http", "https://" + host, []string{"https", "http"}, "http"},
		{"direct TLS", "192.0.2.1:1234", "https", "https://" + host, []string{"http"}, "https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.scheme+"://"+host+path, nil)
			req.RemoteAddr = tc.peer
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("X-Forwarded-Host", "other.example")
			req.Header.Set("X-Forwarded-For", "192.0.2.2")
			for _, proto := range tc.forwarded {
				req.Header.Add("X-Forwarded-Proto", proto)
			}
			rec := httptest.NewRecorder()
			h.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
			}
			for key, want := range map[string]string{
				"Seen-Host": host, "Seen-Forwarded-Host": host,
				"Seen-Proto": tc.wantProto, "Seen-Origin": tc.origin,
			} {
				if got := rec.Header().Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestAccessLogRouteClassAdminUIHost(t *testing.T) {
	t.Parallel()

	admin := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "admin")
	})
	var logBuf syncLogBuffer
	h := newHarness(t, harnessOptions{
		mutate: func(cfg *Config) {
			cfg.CloudflareOnly = false
			cfg.Upstreams.Axoadmin = admin.URL
		},
		srvOpts: []servicekit.Option{servicekit.WithLogWriter(&logBuf)},
	})
	rec := h.requestWithHost(http.MethodGet, "admin.axlmc.org", "/api/admin/updates/foo", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin host status = %d; body=%s", rec.Code, rec.Body.String())
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(logBuf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("access log line is not JSON: %q: %v", line, err)
		}
		if entry["msg"] == "request" && entry["path"] == "/api/admin/updates/foo" {
			found = true
			if entry["route_class"] != "admin.ui" {
				t.Errorf("route_class = %v, want admin.ui", entry["route_class"])
			}
		}
	}
	if !found {
		t.Fatalf("access log entry for admin request not found in %s", logBuf.String())
	}
}

func TestAdminUIHostOverride(t *testing.T) {
	t.Parallel()

	admin := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "custom-admin")
	})
	updates := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "updates")
	})
	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.AdminHosts = []string{"Ops.Example.com:443"}
		cfg.Upstreams.Axoadmin = admin.URL
		cfg.Upstreams.Updates = updates.URL
	}})

	rec := h.requestWithHost(http.MethodGet, "ops.example.com", "/latest", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "custom-admin" {
		t.Fatalf("custom admin host = %d %q, want custom-admin", rec.Code, rec.Body.String())
	}
	rec = h.requestWithHost(http.MethodGet, "admin.axlmc.org", "/latest", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "updates" {
		t.Fatalf("default admin host after override = %d %q, want updates", rec.Code, rec.Body.String())
	}
}

func TestRoutingStatusInternalEndpointAndPublic404(t *testing.T) {
	t.Parallel()

	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	profiles := testProfiles(upstream.URL, upstream.URL, upstream.URL, upstream.URL, upstream.URL, upstream.URL)
	atomicWriteFile(t, path, routingFileJSON(t, 7, profiles, `{}`))

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.RoutingFile = path
		cfg.RoutingPollInterval = 20 * time.Millisecond
	}})

	// Public listener must keep /internal/* not found.
	rec := h.request(http.MethodGet, "/internal/routing", nil, nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("public /internal/routing status = %d, want 404", rec.Code)
	}

	// Mirror main's internal route mount.
	if h.srv.Internal == nil {
		t.Fatal("srv.Internal is nil")
	}
	h.srv.Internal.GET("/internal/routing", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, h.app.RoutingStatus())
	})
	req := httptest.NewRequest(http.MethodGet, "/internal/routing", nil)
	internalRec := httptest.NewRecorder()
	h.srv.Internal.ServeHTTP(internalRec, req)
	if internalRec.Code != http.StatusOK {
		t.Fatalf("internal /internal/routing status = %d; body=%s", internalRec.Code, internalRec.Body.String())
	}
	var status RoutingStatus
	if err := json.Unmarshal(internalRec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode internal routing status: %v; body=%s", err, internalRec.Body.String())
	}
	if !status.Enabled || status.Revision != 7 || status.Source != path {
		t.Errorf("status = %+v", status)
	}
	if len(status.Classes) != 14 {
		t.Errorf("status classes = %d, want 14", len(status.Classes))
	}
	updatesPublic := status.Classes["updates.public"]
	if updatesPublic.Upstream != "updates" || updatesPublic.Profile != "new" || updatesPublic.URL != upstream.URL {
		t.Errorf("updates.public status = %+v", updatesPublic)
	}
	adminUI := status.Classes["admin.ui"]
	if adminUI.Upstream != "axoadmin" || adminUI.Profile != "new" || adminUI.URL != upstream.URL {
		t.Errorf("admin.ui status = %+v", adminUI)
	}

	// Raw JSON keys must match the documented status schema.
	var raw map[string]any
	if err := json.Unmarshal(internalRec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw status: %v", err)
	}
	for _, key := range []string{"enabled", "source", "revision", "loaded_at", "last_error", "classes"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("status JSON missing key %q", key)
		}
	}
}

func TestRoutingDisabledStatusUsesEnvUpstreams(t *testing.T) {
	t.Parallel()

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.Upstreams.Updates = "http://updates.env:8082"
	}})
	status := h.app.RoutingStatus()
	if status.Enabled {
		t.Error("Enabled = true, want false")
	}
	if status.Source != "" || status.Revision != 0 || status.LoadedAt != "" {
		t.Errorf("disabled status = %+v", status)
	}
	got := status.Classes["updates.public"]
	if got.Upstream != "updates" || got.Profile != "" || got.URL != "http://updates.env:8082" {
		t.Errorf("disabled updates.public status = %+v", got)
	}
	if status.Classes["admin.ui"].Upstream != "axoadmin" {
		t.Errorf("disabled admin.ui status = %+v", status.Classes["admin.ui"])
	}
}

func TestRoutingMetricsExposedWhenDisabled(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	h := newHarness(t, harnessOptions{
		mutate:  func(cfg *Config) { cfg.CloudflareOnly = false },
		srvOpts: []servicekit.Option{servicekit.WithMetricsRegistry(registry)},
	})
	if err := h.srv.RegisterCollector(h.app.RoutingCollector()); err != nil {
		t.Fatalf("RegisterCollector: %v", err)
	}
	if got := gatherRoutingMetric(t, registry, "gateway_routing_revision"); got != 0 {
		t.Errorf("gateway_routing_revision = %v, want 0", got)
	}
	if got := gatherRoutingReloadCounter(t, registry, "success"); got != 0 {
		t.Errorf("success counter = %v, want 0", got)
	}
	if got := gatherRoutingReloadCounter(t, registry, "error"); got != 0 {
		t.Errorf("error counter = %v, want 0", got)
	}
}

func TestRoutingReloadClosesRemovedProxyIdleConnections(t *testing.T) {
	t.Parallel()

	oldUpstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "old")
	})
	newUpstreamSrv := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "new")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	atomicWriteFile(t, path, routingFileJSON(t, 1, testProfiles(oldUpstream.URL, newUpstreamSrv.URL, oldUpstream.URL, newUpstreamSrv.URL, oldUpstream.URL, newUpstreamSrv.URL), `{"updates.public":"legacy"}`))

	h := newHarness(t, harnessOptions{mutate: func(cfg *Config) {
		cfg.CloudflareOnly = false
		cfg.RoutingFile = path
		cfg.RoutingPollInterval = time.Hour
	}})
	rec := h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "old" {
		t.Fatalf("first request = %d %q, want old", rec.Code, rec.Body.String())
	}
	oldSnapshot := h.app.currentRoutingSnapshot()
	var oldEntry *proxyEntry
	for _, target := range oldSnapshot.classes {
		if target.upstream == routes.UpstreamUpdates && target.profile == "legacy" {
			oldEntry = target.entry
			break
		}
	}
	if oldEntry == nil || oldEntry.transport == nil {
		t.Fatal("missing legacy updates proxy entry")
	}

	atomicWriteFile(t, path, routingFileJSON(t, 2, testProfiles(oldUpstream.URL, newUpstreamSrv.URL, oldUpstream.URL, newUpstreamSrv.URL, oldUpstream.URL, newUpstreamSrv.URL), `{"updates.public":"new"}`))
	h.app.checkRoutingFile()
	waitForRoutingStatus(t, h.app, 2*time.Second, func(s RoutingStatus) bool { return s.Revision == 2 })
	rec = h.request(http.MethodGet, "/latest", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "new" {
		t.Fatalf("second request = %d %q, want new", rec.Code, rec.Body.String())
	}
	// The removed legacy proxy's transport must no longer be used by the new
	// snapshot (proxies are built per unique URL).
	newSnapshot := h.app.currentRoutingSnapshot()
	for _, target := range newSnapshot.classes {
		if target.entry == oldEntry {
			t.Error("new snapshot reused the removed legacy proxy entry")
		}
	}
}
