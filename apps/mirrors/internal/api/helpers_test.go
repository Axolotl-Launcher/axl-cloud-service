// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const testAdminToken = "test-admin-token"

var apiFixedNow = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

var (
	testManifestSeed = bytes.Repeat([]byte{7}, ed25519.SeedSize)
	testManifestKey  = ed25519.NewKeyFromSeed(testManifestSeed)
	testManifestPub  = testManifestKey.Public().(ed25519.PublicKey)
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock(t time.Time) *testClock { return &testClock{t: t} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fakeCatalog struct {
	mu        sync.Mutex
	artifacts map[string]catalog.Artifact
	listErr   error
	getErr    error
	listCalls int
	getCalls  int
}

func newFakeCatalog(arts ...catalog.Artifact) *fakeCatalog {
	f := &fakeCatalog{artifacts: map[string]catalog.Artifact{}}
	for _, a := range arts {
		f.artifacts[a.ID] = a
	}
	return f
}

func (f *fakeCatalog) put(a catalog.Artifact) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.artifacts == nil {
		f.artifacts = map[string]catalog.Artifact{}
	}
	f.artifacts[a.ID] = a
}

func (f *fakeCatalog) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.artifacts, id)
}

func (f *fakeCatalog) setListErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listErr = err
}

func (f *fakeCatalog) setGetErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getErr = err
}

func (f *fakeCatalog) ListArtifacts(ctx context.Context) ([]catalog.Artifact, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]catalog.Artifact, 0, len(f.artifacts))
	for _, a := range f.artifacts {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (f *fakeCatalog) GetArtifact(ctx context.Context, id string) (catalog.Artifact, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getCalls++
	if f.getErr != nil {
		return catalog.Artifact{}, f.getErr
	}
	a, ok := f.artifacts[id]
	if !ok {
		return catalog.Artifact{}, catalog.ErrArtifactNotFound
	}
	return a, nil
}

type testServer struct {
	t       *testing.T
	clock   *testClock
	store   *store.MemoryStore
	catalog *fakeCatalog
	sk      *servicekit.Server
	handler *Handler
	opts    Options
}

func defaultTrustedProxies(t *testing.T) []*net.IPNet {
	t.Helper()
	nets, err := servicekit.ParseCIDRs("127.0.0.0/8,::1/128")
	if err != nil {
		t.Fatalf("ParseCIDRs: %v", err)
	}
	return nets
}

func newTestServer(t *testing.T) *testServer {
	return newTestServerWith(t, nil)
}

func newTestServerWith(t *testing.T, mutate func(o *Options, cat *fakeCatalog)) *testServer {
	t.Helper()
	return newTestServerWithConfig(t, mutate, nil)
}

func newTestServerWithConfig(t *testing.T, mutate func(o *Options, cat *fakeCatalog), mutateCfg func(*servicekit.Config)) *testServer {
	t.Helper()
	clock := newTestClock(apiFixedNow)
	fc := newFakeCatalog()
	st := store.NewMemoryStore()
	opts := Options{
		AdminToken:        testAdminToken,
		Catalog:           fc,
		HeartbeatTTL:      10 * time.Minute,
		TrustedProxies:    defaultTrustedProxies(t),
		ManifestKey:       testManifestKey,
		ManifestKeyID:     "test-key",
		Now:               clock.Now,
		ResolveTTL:        DefaultResolveTTL,
		RetryAfterSeconds: DefaultRetryAfterSeconds,
	}
	if mutate != nil {
		mutate(&opts, fc)
	}
	cfg := servicekit.DefaultConfig("axl-mirrors")
	cfg.HTTPAddr = ":0"
	cfg.InternalAddr = ""
	cfg.AdminToken = opts.AdminToken
	cfg.TrustedProxyCIDRs = "127.0.0.0/8,::1/128"
	if mutateCfg != nil {
		mutateCfg(&cfg)
	}
	sk, err := servicekit.New(cfg, servicekit.WithLogWriter(io.Discard))
	if err != nil {
		t.Fatalf("servicekit.New: %v", err)
	}
	opts.Auth = sk
	h := Register(sk.Echo, st, opts)
	return &testServer{t: t, clock: clock, store: st, catalog: fc, sk: sk, handler: h, opts: opts}
}

func (ts *testServer) do(method, path string, headers map[string]string, body any, remoteAddr string) *httptest.ResponseRecorder {
	ts.t.Helper()
	var reader io.Reader
	switch v := body.(type) {
	case nil:
		reader = nil
	case string:
		reader = bytes.NewBufferString(v)
	case []byte:
		reader = bytes.NewReader(v)
	default:
		data, err := json.Marshal(v)
		if err != nil {
			ts.t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, path, reader)
	if remoteAddr == "" {
		req.RemoteAddr = "192.0.2.10:12345"
	} else {
		req.RemoteAddr = remoteAddr
	}
	if body != nil && reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	ts.sk.Echo.ServeHTTP(rec, req)
	return rec
}

func (ts *testServer) doTrusted(method, path string, headers map[string]string, body any) *httptest.ResponseRecorder {
	return ts.do(method, path, headers, body, "127.0.0.1:45678")
}

func (ts *testServer) doAdmin(method, path string, body any) *httptest.ResponseRecorder {
	return ts.do(method, path, map[string]string{"Authorization": "Bearer " + testAdminToken}, body, "")
}

func (ts *testServer) doAgent(method, path, token string, body any) *httptest.ResponseRecorder {
	return ts.do(method, path, map[string]string{HeaderMirrorToken: token}, body, "")
}

func (ts *testServer) seedMirror(token string, mutate func(*domain.Mirror)) domain.Mirror {
	ts.t.Helper()
	id, err := domain.NewMirrorID()
	if err != nil {
		ts.t.Fatalf("NewMirrorID: %v", err)
	}
	now := ts.clock.Now().UTC()
	m := domain.Mirror{
		ID:            id,
		Name:          "mirror-" + id,
		PublicBaseURL: "https://mirror.example/axolotl",
		Regions:       []string{},
		ASNs:          []int64{},
		ISPs:          []string{},
		Weight:        domain.DefaultWeight,
		Enabled:       true,
		TokenHash:     domain.HashToken(token),
		Kind:          domain.KindManaged,
		CreatedAt:     now,
		UpdatedAt:     now,
		Revision:      1,
	}
	if mutate != nil {
		mutate(&m)
	}
	created, err := ts.store.CreateMirror(context.Background(), m, domain.AuditEntry{})
	if err != nil {
		ts.t.Fatalf("CreateMirror seed: %v", err)
	}
	return created
}

func (ts *testServer) seedHealthyMirror(token string, mutate func(*domain.Mirror)) domain.Mirror {
	now := ts.clock.Now().UTC()
	return ts.seedMirror(token, func(m *domain.Mirror) {
		m.LastSeenAt = &now
		if mutate != nil {
			mutate(m)
		}
	})
}

func (ts *testServer) reportArtifacts(mirrorID string, reports ...domain.ArtifactReport) {
	ts.t.Helper()
	if err := ts.store.UpsertMirrorArtifacts(context.Background(), mirrorID, reports, ts.clock.Now().UTC()); err != nil {
		ts.t.Fatalf("UpsertMirrorArtifacts seed: %v", err)
	}
}

func (ts *testServer) addAvailable(mirrorID, artifactID string) {
	ts.reportArtifacts(mirrorID, domain.ArtifactReport{
		ArtifactID: artifactID, State: domain.StateAvailable, Version: "1.9.4", Filename: artifactID + ".exe",
	})
}

func (ts *testServer) requestPurge(mirrorID string, artifactIDs ...string) {
	ts.t.Helper()
	if err := ts.store.RequestPurge(context.Background(), mirrorID, artifactIDs, ts.clock.Now().UTC()); err != nil {
		ts.t.Fatalf("RequestPurge seed: %v", err)
	}
}

func strPtr(s string) *string { return &s }

func testArtifact(id string) catalog.Artifact {
	sum := sha256.Sum256([]byte(id))
	return catalog.Artifact{
		ID:              id,
		Version:         "1.9.4",
		Filename:        "Axolotl_1.9.4_x64-setup.exe",
		SizeBytes:       123456,
		SHA256:          hex.EncodeToString(sum[:]),
		Platform:        "windows",
		TargetPlatforms: []string{"windows"},
		Arch:            "x86_64",
		PackageKind:     "nsis",
		Kind:            "installer",
		Roles:           []string{"full"},
		Ready:           true,
		Revoked:         false,
		URLOrigin:       "https://dist.example/dist/1.9.4/Axolotl_1.9.4_x64-setup.exe",
		URLGitHub:       strPtr("https://github.com/Axolotl-Launcher/Axolotl/releases/download/v1.9.4/Axolotl_1.9.4_x64-setup.exe"),
	}
}

func decodeJSONMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode JSON body %q: %v", rec.Body.String(), err)
	}
	return out
}

func errorEnvelopeOf(t *testing.T, rec *httptest.ResponseRecorder) (code, message, requestID string) {
	t.Helper()
	body := decodeJSONMap(t, rec)
	env, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope in %q", rec.Body.String())
	}
	code, _ = env["code"].(string)
	message, _ = env["message"].(string)
	requestID, _ = env["request_id"].(string)
	return code, message, requestID
}

func requireError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) string {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status=%d, want %d; body=%s", rec.Code, status, rec.Body.String())
	}
	gotCode, _, rid := errorEnvelopeOf(t, rec)
	if gotCode != code {
		t.Fatalf("error code=%q, want %q; body=%s", gotCode, code, rec.Body.String())
	}
	if rid == "" {
		t.Fatalf("error envelope missing request_id")
	}
	if headerRID := rec.Header().Get("X-Request-ID"); headerRID == "" {
		t.Fatalf("response missing X-Request-ID header")
	}
	return rid
}
