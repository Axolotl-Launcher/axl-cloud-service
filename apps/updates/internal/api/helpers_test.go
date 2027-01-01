// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/publisher"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

var fixedNow = time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

const testAdminToken = "test-admin-token"

type testServer struct {
	t       *testing.T
	store   *store.MemoryStore
	sk      *servicekit.Server
	http    http.Handler
	handler *Handler
	worker  *publisher.Worker
	assets  *assetsclient.Client
}

func newTestServerWithOptions(t *testing.T, opts Options, adminToken string) *testServer {
	t.Helper()
	return newTestServerWithConfig(t, opts, adminToken, nil)
}

func newTestServerWithConfig(t *testing.T, opts Options, adminToken string, customizeCfg func(*servicekit.Config)) *testServer {
	t.Helper()
	st := store.NewMemoryStore()
	cfg := servicekit.DefaultConfig("axl-updates")
	cfg.HTTPAddr = ":0"
	cfg.InternalAddr = ""
	cfg.AdminToken = adminToken
	cfg.TrustedProxyCIDRs = "127.0.0.0/8,::1/128"
	if customizeCfg != nil {
		customizeCfg(&cfg)
	}
	sk, err := servicekit.New(cfg, servicekit.WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("servicekit.New: %v", err)
	}
	if opts.AdminToken == "" {
		opts.AdminToken = adminToken
	}
	opts.Auth = sk
	if opts.HelpURL == "" {
		opts.HelpURL = "https://help.example/repair"
	}
	if opts.PublicDistBaseURL == "" {
		opts.PublicDistBaseURL = "https://dist.example/dist"
	}
	if opts.LatestCacheSeconds == 0 {
		opts.LatestCacheSeconds = 30
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return fixedNow }
	}
	assets := opts.AssetsClient
	if assets == nil {
		assets = assetsclient.New(opts.AssetsInternalURL, opts.InternalServiceToken, nil)
	}
	opts.AssetsClient = assets
	worker := opts.Worker
	if worker == nil && opts.AssetsInternalURL != "" {
		worker = publisher.New(st, publisher.Config{
			Assets:       assets,
			Now:          func() time.Time { return fixedNow },
			PollInterval: time.Hour,
			Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		opts.Worker = worker
	}
	h := Register(sk.Echo, st, opts)
	return &testServer{t: t, store: st, sk: sk, http: sk.Handler(), handler: h, worker: worker, assets: assets}
}

func newTestServer(t *testing.T) *testServer {
	return newTestServerWithOptions(t, Options{AdminToken: testAdminToken}, testAdminToken)
}

func shaForTest(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func testArtifact(version, id, kind, platform, arch string, roles []string, ready bool) domain.Artifact {
	filename := id + ".bin"
	if kind == "updater" && !strings.Contains(filename, "updater") {
		filename = id + ".updater"
	}
	if roles == nil {
		if kind == "updater" {
			roles = []string{domain.RoleUpdater}
		} else {
			roles = []string{domain.RoleFull}
		}
	}
	method := domain.InstallMethodExternal
	if kind == "updater" {
		method = domain.InstallMethodInApp
	}
	a := domain.Artifact{
		ID:            id,
		Version:       version,
		Platform:      platform,
		Architecture:  arch,
		Kind:          kind,
		Filename:      filename,
		RelativePath:  "dist/" + version + "/" + filename,
		SizeBytes:     1000,
		SHA256:        shaForTest(id),
		Roles:         roles,
		InstallMethod: method,
		IsPublic:      true,
		ContentType:   "application/octet-stream",
		Ready:         ready,
	}
	if kind == "updater" {
		sig := "signature-" + id
		a.Signature = &sig
	}
	return a
}

func seedVersion(t *testing.T, st *store.MemoryStore, version, status string, channels []string, artifacts ...domain.Artifact) domain.Version {
	t.Helper()
	pub := fixedNow.Add(-time.Hour)
	v := domain.Version{
		Version:     version,
		Title:       "Axolotl " + version,
		Notes:       "Release notes for " + version,
		Status:      status,
		Revision:    1,
		CreatedAt:   fixedNow.Add(-2 * time.Hour),
		UpdatedAt:   fixedNow.Add(-time.Hour),
		Channels:    channels,
		Artifacts:   artifacts,
		ForceUpdate: false,
	}
	if status == domain.StatusPublished || status == domain.StatusRevoked {
		v.PublishedAt = &pub
	}
	if status == domain.StatusRevoked {
		v.RevokedAt = &pub
	}
	created, err := st.CreateVersion(t.Context(), v, channels, artifacts)
	if err != nil {
		t.Fatalf("seed version %s: %v", version, err)
	}
	return created
}

func seedPlan(t *testing.T, st *store.MemoryStore, version, channel, platform, kind string, normal, priority int, paused bool) domain.Plan {
	t.Helper()
	v, err := st.GetVersion(t.Context(), version)
	if err != nil {
		t.Fatalf("get version %s: %v", version, err)
	}
	plan, _, err := st.PutPlan(t.Context(), domain.Plan{
		Version: version, Channel: channel, Platform: platform, PackageKind: kind,
		NormalRateBP: normal, PriorityRateBP: priority, Paused: paused,
	}, v.Revision, fixedNow)
	if err != nil {
		t.Fatalf("put plan: %v", err)
	}
	return plan
}

func seedMinSupported(t *testing.T, st *store.MemoryStore, channel, platform, kind, minVersion string) domain.MinSupported {
	t.Helper()
	rules, err := st.ListMinSupported(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	expected := 0
	for _, r := range rules {
		if r.Channel == channel && r.Platform == platform && r.PackageKind == kind {
			expected = r.Revision
		}
	}
	stored, err := st.PutMinSupported(t.Context(), domain.MinSupported{
		Channel: channel, Platform: platform, PackageKind: kind, MinVersion: minVersion,
	}, expected, fixedNow)
	if err != nil {
		t.Fatalf("put min supported: %v", err)
	}
	return stored
}

func (ts *testServer) do(method, path string, headers map[string]string, body any) *httptest.ResponseRecorder {
	ts.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	case []byte:
		reader = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			ts.t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	ts.http.ServeHTTP(rec, req)
	return rec
}

func fullCheckHeaders(version string) map[string]string {
	return map[string]string{
		HeaderSource:      "auto",
		HeaderVersion:     version,
		HeaderChannel:     "release",
		HeaderPlatform:    "windows",
		HeaderArch:        "x86_64",
		HeaderPackageKind: "installer",
		HeaderInstallID:   "install-123",
	}
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response JSON %q: %v", rec.Body.String(), err)
	}
	return out
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	body := decodeJSON(t, rec)
	env, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %v", body)
	}
	code, _ := env["code"].(string)
	return code
}

func authHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer " + testAdminToken}
}
