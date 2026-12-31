// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

var testNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func sampleArtifact(id string) Artifact {
	gh := "https://github.com/Axolotl-Launcher/Axolotl/releases/download/v1.9.4/" + id + ".exe"
	published := testNow.Add(-24 * time.Hour)
	return Artifact{
		ID:              id,
		Version:         "1.9.4",
		Filename:        id + ".exe",
		SizeBytes:       12345,
		SHA256:          strings.Repeat("a", 64),
		Platform:        "windows",
		TargetPlatforms: []string{"windows", "linux"},
		Arch:            "x86_64",
		PackageKind:     "nsis",
		Kind:            "installer",
		Roles:           []string{"full", "updater"},
		Ready:           true,
		Revoked:         false,
		PublishedAt:     &published,
		URLOrigin:       "https://dist.example/dist/1.9.4/" + id + ".exe",
		URLGitHub:       &gh,
	}
}

type upstream struct {
	mu     sync.Mutex
	hits   map[string]int
	header http.Header
	fail   bool
	server *httptest.Server
}

func newUpstream(t *testing.T, artifacts []Artifact) *upstream {
	t.Helper()
	u := &upstream{hits: map[string]int{}}
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.hits[r.URL.Path]++
		u.header = r.Header.Clone()
		fail := u.fail
		u.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":"boom"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/internal/artifacts":
			_ = json.NewEncoder(w).Encode(map[string]any{"artifacts": artifacts})
		case strings.HasPrefix(r.URL.Path, "/internal/artifacts/"):
			id := strings.TrimPrefix(r.URL.Path, "/internal/artifacts/")
			for _, a := range artifacts {
				if a.ID == id {
					_ = json.NewEncoder(w).Encode(map[string]any{"artifact": a})
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"artifact_not_found"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(u.server.Close)
	return u
}

func (u *upstream) setFail(fail bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.fail = fail
}

func (u *upstream) hitCount(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits[path]
}

func (u *upstream) totalHits() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	total := 0
	for _, n := range u.hits {
		total += n
	}
	return total
}

func (u *upstream) lastHeader() http.Header {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.header
}

func newTestClient(t *testing.T, baseURL string, clock *fakeClock, mutate func(*ClientOptions)) *HTTPClient {
	t.Helper()
	opts := ClientOptions{
		BaseURL:      baseURL,
		ServiceToken: "svc-token",
		CacheTTL:     30 * time.Second,
		StaleGrace:   5 * time.Minute,
		Timeout:      time.Second,
		Now:          clock.Now,
		UserAgent:    "axl-mirrors/test",
	}
	if mutate != nil {
		mutate(&opts)
	}
	c, err := NewHTTPClient(opts)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	return c
}

func TestNewHTTPClientValidation(t *testing.T) {
	if _, err := NewHTTPClient(ClientOptions{BaseURL: "", CacheTTL: time.Second}); err == nil {
		t.Fatalf("expected error for empty base URL")
	}
	if _, err := NewHTTPClient(ClientOptions{BaseURL: "ftp://example", CacheTTL: time.Second}); err == nil {
		t.Fatalf("expected error for non-http base URL")
	}
	if _, err := NewHTTPClient(ClientOptions{BaseURL: "http://example", CacheTTL: 0}); err == nil {
		t.Fatalf("expected error for zero cache TTL")
	}
}

func TestListArtifactsCacheAuthAndDecode(t *testing.T) {
	clock := newFakeClock(testNow)
	up := newUpstream(t, []Artifact{sampleArtifact("a1"), sampleArtifact("a2")})
	c := newTestClient(t, up.server.URL+"/", clock, nil)

	list, err := c.ListArtifacts(context.Background())
	if err != nil {
		t.Fatalf("ListArtifacts: %v", err)
	}
	if len(list) != 2 || list[0].ID != "a1" || list[1].ID != "a2" {
		t.Fatalf("unexpected list: %+v", list)
	}
	a := list[0]
	if a.URLOrigin != "https://dist.example/dist/1.9.4/a1.exe" || a.URLGitHub == nil || !strings.Contains(*a.URLGitHub, "a1.exe") {
		t.Fatalf("unexpected decoded artifact: %+v", a)
	}
	if a.SizeBytes != 12345 || a.SHA256 != strings.Repeat("a", 64) || !a.Ready || a.Revoked {
		t.Fatalf("unexpected artifact fields: %+v", a)
	}
	if a.PublishedAt == nil || !a.PublishedAt.Equal(testNow.Add(-24*time.Hour)) {
		t.Fatalf("unexpected published_at: %v", a.PublishedAt)
	}
	if len(a.TargetPlatforms) != 2 || len(a.Roles) != 2 || a.PackageKind != "nsis" || a.Arch != "x86_64" {
		t.Fatalf("unexpected artifact detail: %+v", a)
	}
	hdr := up.lastHeader()
	if got := hdr.Get("Authorization"); got != "Bearer "+"svc"+"-token" {
		t.Fatalf("Authorization=%q", got)
	}
	if got := hdr.Get("Accept"); got != "application/json" {
		t.Fatalf("Accept=%q", got)
	}
	if got := hdr.Get("User-Agent"); got != "axl-mirrors/test" {
		t.Fatalf("User-Agent=%q", got)
	}

	// Second call within TTL is served from cache.
	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("cached ListArtifacts: %v", err)
	}
	if up.hitCount("/internal/artifacts") != 1 {
		t.Fatalf("expected 1 upstream list hit, got %d", up.hitCount("/internal/artifacts"))
	}

	// Caller mutation must not corrupt the cached snapshot.
	list[0].ID = "mutated"
	again, err := c.ListArtifacts(context.Background())
	if err != nil {
		t.Fatalf("ListArtifacts: %v", err)
	}
	if again[0].ID != "a1" {
		t.Fatalf("cache was mutated through returned slice: %+v", again)
	}

	// Past the TTL the snapshot is refetched.
	clock.Advance(31 * time.Second)
	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("refetch ListArtifacts: %v", err)
	}
	if up.hitCount("/internal/artifacts") != 2 {
		t.Fatalf("expected 2 upstream list hits, got %d", up.hitCount("/internal/artifacts"))
	}
}

func TestListArtifactsStaleFallbackAndExpiry(t *testing.T) {
	clock := newFakeClock(testNow)
	up := newUpstream(t, []Artifact{sampleArtifact("a1")})
	c := newTestClient(t, up.server.URL, clock, nil)

	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("initial ListArtifacts: %v", err)
	}
	up.setFail(true)
	clock.Advance(31 * time.Second)
	list, err := c.ListArtifacts(context.Background())
	if err != nil {
		t.Fatalf("expected stale fallback, got error: %v", err)
	}
	if len(list) != 1 || list[0].ID != "a1" {
		t.Fatalf("unexpected stale result: %+v", list)
	}
	if up.hitCount("/internal/artifacts") != 2 {
		t.Fatalf("expected retry attempt, hits=%d", up.hitCount("/internal/artifacts"))
	}
	// Still within the stale grace window (5m from last success).
	clock.Advance(4 * time.Minute)
	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("expected stale fallback within grace, got: %v", err)
	}
	// Beyond the stale grace window the client reports unavailability.
	clock.Advance(2 * time.Minute)
	_, err = c.ListArtifacts(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestListArtifactsStaleFallbackOnTransportError(t *testing.T) {
	clock := newFakeClock(testNow)
	up := newUpstream(t, []Artifact{sampleArtifact("a1")})
	c := newTestClient(t, up.server.URL, clock, nil)
	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("initial ListArtifacts: %v", err)
	}
	up.server.Close()
	clock.Advance(31 * time.Second)
	list, err := c.ListArtifacts(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("expected stale fallback on transport error, got list=%v err=%v", list, err)
	}
}

func TestListArtifactsSingleflight(t *testing.T) {
	clock := newFakeClock(testNow)
	var hits int32
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		once.Do(func() {
			<-release
		})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"artifacts": []Artifact{sampleArtifact("a1")}})
	}))
	defer server.Close()
	c := newTestClient(t, server.URL, clock, func(o *ClientOptions) {
		o.Timeout = 2 * time.Second
	})

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			list, err := c.ListArtifacts(context.Background())
			if err != nil {
				errs <- err
				return
			}
			if len(list) != 1 || list[0].ID != "a1" {
				errs <- errors.New("unexpected snapshot")
			}
		}()
	}
	// Give the goroutines time to join the in-flight request.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("worker error: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected 1 upstream hit with singleflight, got %d", got)
	}
}

func TestListArtifactsTimeout(t *testing.T) {
	clock := newFakeClock(testNow)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	c := newTestClient(t, server.URL, clock, func(o *ClientOptions) {
		o.Timeout = 40 * time.Millisecond
	})
	start := time.Now()
	_, err := c.ListArtifacts(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on timeout, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("timeout took too long: %s", elapsed)
	}
}

func TestListArtifactsInvalidPayload(t *testing.T) {
	clock := newFakeClock(testNow)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`not json`))
	}))
	defer server.Close()
	c := newTestClient(t, server.URL, clock, nil)
	if _, err := c.ListArtifacts(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for invalid JSON, got %v", err)
	}
}

func TestGetArtifactUsesFreshSnapshotAndNotFound(t *testing.T) {
	clock := newFakeClock(testNow)
	up := newUpstream(t, []Artifact{sampleArtifact("a1"), sampleArtifact("a2")})
	c := newTestClient(t, up.server.URL, clock, nil)
	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("ListArtifacts: %v", err)
	}
	a, err := c.GetArtifact(context.Background(), "a1")
	if err != nil || a.ID != "a1" {
		t.Fatalf("GetArtifact from snapshot: %+v err=%v", a, err)
	}
	if _, err := c.GetArtifact(context.Background(), "missing"); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("expected ErrArtifactNotFound, got %v", err)
	}
	if up.hitCount("/internal/artifacts/a1") != 0 || up.hitCount("/internal/artifacts/missing") != 0 {
		t.Fatalf("fresh snapshot must answer GetArtifact without upstream calls: %v", up.hits)
	}
}

func TestGetArtifactSingleEndpointCacheAndStaleFallback(t *testing.T) {
	clock := newFakeClock(testNow)
	up := newUpstream(t, []Artifact{sampleArtifact("a1")})
	c := newTestClient(t, up.server.URL, clock, nil)
	clock.Advance(0)

	// Direct get without a snapshot.
	a, err := c.GetArtifact(context.Background(), "a1")
	if err != nil || a.ID != "a1" {
		t.Fatalf("direct GetArtifact: %+v err=%v", a, err)
	}
	if up.hitCount("/internal/artifacts/a1") != 1 {
		t.Fatalf("expected 1 single hit, got %d", up.hitCount("/internal/artifacts/a1"))
	}
	// Cached within TTL.
	if _, err := c.GetArtifact(context.Background(), "a1"); err != nil {
		t.Fatalf("cached GetArtifact: %v", err)
	}
	if up.hitCount("/internal/artifacts/a1") != 1 {
		t.Fatalf("expected cached single get, hits=%d", up.hitCount("/internal/artifacts/a1"))
	}
	// Unknown id: explicit 404 yields ErrArtifactNotFound and is not cached.
	if _, err := c.GetArtifact(context.Background(), "missing"); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("expected ErrArtifactNotFound, got %v", err)
	}
	if _, err := c.GetArtifact(context.Background(), "missing"); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("expected repeated ErrArtifactNotFound, got %v", err)
	}
	if up.hitCount("/internal/artifacts/missing") != 2 {
		t.Fatalf("expected 404 not cached, hits=%d", up.hitCount("/internal/artifacts/missing"))
	}

	// Upstream failure after TTL falls back to the stale single entry.
	up.setFail(true)
	clock.Advance(31 * time.Second)
	a, err = c.GetArtifact(context.Background(), "a1")
	if err != nil || a.ID != "a1" {
		t.Fatalf("expected stale single fallback, got %+v err=%v", a, err)
	}
	// Beyond the stale grace window the failure surfaces.
	clock.Advance(6 * time.Minute)
	if _, err := c.GetArtifact(context.Background(), "a1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestGetArtifactFallsBackToStaleSnapshot(t *testing.T) {
	clock := newFakeClock(testNow)
	up := newUpstream(t, []Artifact{sampleArtifact("a1")})
	c := newTestClient(t, up.server.URL, clock, nil)
	if _, err := c.ListArtifacts(context.Background()); err != nil {
		t.Fatalf("ListArtifacts: %v", err)
	}
	up.setFail(true)
	clock.Advance(31 * time.Second)
	a, err := c.GetArtifact(context.Background(), "a1")
	if err != nil || a.ID != "a1" {
		t.Fatalf("expected stale snapshot fallback, got %+v err=%v", a, err)
	}
	// An id absent from the stale snapshot cannot be confirmed while upstream fails.
	if _, err := c.GetArtifact(context.Background(), "other"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for unknown id with stale snapshot, got %v", err)
	}
	clock.Advance(6 * time.Minute)
	if _, err := c.GetArtifact(context.Background(), "a1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable past stale grace, got %v", err)
	}
}
