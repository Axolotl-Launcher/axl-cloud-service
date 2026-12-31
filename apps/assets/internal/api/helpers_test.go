// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const testServiceToken = "test-service-token"

var fixedNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

type testOptions struct {
	ServiceToken          string
	UnconfiguredToken     bool
	CloudflareOnly        bool
	AllowRevokedDownloads bool
	GitHubRepo            string
	DistServer            string
	MaxArtifactBytes      int64
	DownloadTimeout       time.Duration
	TrustedProxyCIDRs     string
	Now                   func() time.Time
}

type testEnv struct {
	t       *testing.T
	opts    testOptions
	root    string
	mem     *store.MemoryStore
	svc     *blob.Service
	sk      *servicekit.Server
	http    http.Handler
	handler *Handler
}

func newTestEnv(t *testing.T, opts testOptions) *testEnv {
	t.Helper()
	if opts.ServiceToken == "" && !opts.UnconfiguredToken {
		opts.ServiceToken = testServiceToken
	}
	if opts.MaxArtifactBytes == 0 {
		opts.MaxArtifactBytes = 1 << 20
	}
	if opts.DownloadTimeout == 0 {
		opts.DownloadTimeout = 5 * time.Second
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return fixedNow }
	}
	if opts.TrustedProxyCIDRs == "" {
		opts.TrustedProxyCIDRs = "127.0.0.0/8,::1/128"
	}
	root := t.TempDir()
	mem := store.NewMemoryStore()
	svc, err := blob.New(mem, blob.Options{
		DistRoot:         root,
		MaxArtifactBytes: opts.MaxArtifactBytes,
		DownloadTimeout:  opts.DownloadTimeout,
		Now:              opts.Now,
	})
	if err != nil {
		t.Fatalf("blob.New: %v", err)
	}
	cfg := servicekit.DefaultConfig("axl-assets")
	cfg.HTTPAddr = ":0"
	cfg.InternalAddr = ""
	cfg.ServiceToken = opts.ServiceToken
	cfg.TrustedProxyCIDRs = opts.TrustedProxyCIDRs
	sk, err := servicekit.New(cfg,
		servicekit.WithLogWriter(io.Discard),
		servicekit.WithTimeoutMiddleware(false),
		servicekit.WithMetrics(false),
	)
	if err != nil {
		t.Fatalf("servicekit.New: %v", err)
	}
	h := Register(sk.Echo, svc, Options{
		ServiceToken:          opts.ServiceToken,
		CloudflareOnly:        opts.CloudflareOnly,
		AllowRevokedDownloads: opts.AllowRevokedDownloads,
		GitHubRepo:            opts.GitHubRepo,
		DistServer:            opts.DistServer,
	})
	return &testEnv{
		t:       t,
		opts:    opts,
		root:    root,
		mem:     mem,
		svc:     svc,
		sk:      sk,
		http:    sk.Handler(),
		handler: h,
	}
}

func (e *testEnv) requestRaw(method, target string, headers map[string]string, body []byte) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.http.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) request(method, target string, headers map[string]string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var data []byte
	if body != nil {
		switch v := body.(type) {
		case []byte:
			data = v
		case string:
			data = []byte(v)
		default:
			var err error
			data, err = json.Marshal(body)
			if err != nil {
				e.t.Fatalf("marshal request body: %v", err)
			}
		}
	}
	hdrs := map[string]string{}
	for k, v := range headers {
		hdrs[k] = v
	}
	if data != nil {
		if _, ok := hdrs["Content-Type"]; !ok {
			hdrs["Content-Type"] = "application/json"
		}
	}
	return e.requestRaw(method, target, hdrs, data)
}

func (e *testEnv) internal(method, target string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.request(method, target, map[string]string{
		"Authorization": "Bearer " + testServiceToken,
	}, body)
}

func (e *testEnv) stage(version string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.internal(http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/stage", body)
}

func (e *testEnv) revoke(version string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.internal(http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/revoke", body)
}

func (e *testEnv) restore(version string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.internal(http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/restore", nil)
}

func (e *testEnv) deleteVersion(version string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.internal(http.MethodDelete, "/internal/releases/"+url.PathEscape(version), nil)
}

func (e *testEnv) prune(keep []string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.internal(http.MethodPost, "/internal/prune", map[string]any{"keep_versions": keep})
}

func (e *testEnv) manifest(version string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.internal(http.MethodGet, "/internal/releases/"+url.PathEscape(version), nil)
}

func (e *testEnv) getDist(version, filename string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.request(http.MethodGet, "/dist/"+version+"/"+filename, headers, nil)
}

func (e *testEnv) headDist(version, filename string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.request(http.MethodHead, "/dist/"+version+"/"+filename, headers, nil)
}

func (e *testEnv) filePath(version, filename string) string {
	return filepath.Join(e.root, version, filename)
}

func (e *testEnv) stagingEntries() []string {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.root, blob.StagingDirName))
	if err != nil {
		e.t.Fatalf("read staging dir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode JSON %q: %v", rec.Body.String(), err)
	}
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	decodeJSON(t, rec, &out)
	return out
}

func assertErrorCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json; body=%s", ct, rec.Body.String())
	}
	body := decodeMap(t, rec)
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %v", body)
	}
	if errObj["code"] != code {
		t.Fatalf("error.code = %v, want %q; body=%s", errObj["code"], code, rec.Body.String())
	}
	if errObj["message"] == "" || errObj["message"] == nil {
		t.Fatalf("error.message is empty: %v", errObj)
	}
	reqID := rec.Header().Get("X-Request-ID")
	if reqID == "" {
		t.Fatalf("missing X-Request-ID header")
	}
	if errObj["request_id"] != reqID {
		t.Fatalf("error.request_id = %v, want %q", errObj["request_id"], reqID)
	}
	return errObj
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func seqBytes(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(i % 251)
	}
	return out
}

type fakeArtifact struct {
	body   []byte
	status int
	header http.Header
}

type fakeArtifacts struct {
	srv   *httptest.Server
	mu    sync.Mutex
	files map[string]fakeArtifact
	hits  map[string]int
}

func newFakeArtifacts(t *testing.T) *fakeArtifacts {
	t.Helper()
	f := &fakeArtifacts{
		files: map[string]fakeArtifact{},
		hits:  map[string]int{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path]++
		file, ok := f.files[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		for k, values := range file.header {
			for _, v := range values {
				w.Header().Add(k, v)
			}
		}
		status := file.status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write(file.body)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeArtifacts) set(path string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = fakeArtifact{body: body}
}

func (f *fakeArtifacts) setStatus(path string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = fakeArtifact{status: status}
}

func (f *fakeArtifacts) setWithHeader(path string, body []byte, header http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = fakeArtifact{body: body, header: header}
}

func (f *fakeArtifacts) url(path string) string {
	return f.srv.URL + path
}

func (f *fakeArtifacts) hitCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func stageArtifact(filename, rawURL string) map[string]any {
	return map[string]any{"filename": filename, "url": rawURL}
}
