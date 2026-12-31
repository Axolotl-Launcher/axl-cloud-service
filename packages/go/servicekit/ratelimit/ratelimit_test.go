// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package ratelimit

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func TestLimiterBurstAndRefill(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l, err := New(2, 2, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	allowed, retry, remaining := l.Allow("k")
	if !allowed || retry != 0 || remaining != 1 {
		t.Fatalf("first Allow = %v, %v, %d; want true, 0, 1", allowed, retry, remaining)
	}
	allowed, retry, remaining = l.Allow("k")
	if !allowed || retry != 0 || remaining != 0 {
		t.Fatalf("second Allow = %v, %v, %d; want true, 0, 0", allowed, retry, remaining)
	}
	allowed, retry, remaining = l.Allow("k")
	if allowed || remaining != 0 {
		t.Fatalf("third Allow = %v, %d; want false, 0", allowed, remaining)
	}
	if retry != 500*time.Millisecond {
		t.Fatalf("retryAfter = %s, want 500ms", retry)
	}

	// Half a token is not enough.
	now = now.Add(250 * time.Millisecond)
	allowed, retry, remaining = l.Allow("k")
	if allowed || remaining != 0 {
		t.Fatalf("after 250ms Allow = %v, %d; want false, 0", allowed, remaining)
	}
	if retry != 250*time.Millisecond {
		t.Fatalf("retryAfter after 250ms = %s, want 250ms", retry)
	}

	// One full token after 500ms.
	now = now.Add(250 * time.Millisecond)
	allowed, retry, remaining = l.Allow("k")
	if !allowed || retry != 0 || remaining != 0 {
		t.Fatalf("after 500ms Allow = %v, %v, %d; want true, 0, 0", allowed, retry, remaining)
	}
	allowed, _, _ = l.Allow("k")
	if allowed {
		t.Fatal("bucket should be empty again")
	}

	// Long idle refills only up to the burst ceiling.
	now = now.Add(10 * time.Second)
	for i := 0; i < 2; i++ {
		allowed, _, _ = l.Allow("k")
		if !allowed {
			t.Fatalf("refilled burst Allow #%d denied", i+1)
		}
	}
	allowed, _, _ = l.Allow("k")
	if allowed {
		t.Fatal("burst ceiling was exceeded")
	}
}

func TestLimiterPartialRefillRetryAfter(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l, err := New(4, 1, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if allowed, _, _ := l.Allow("k"); !allowed {
		t.Fatal("initial Allow denied")
	}
	now = now.Add(100 * time.Millisecond) // 0.4 tokens
	allowed, retry, remaining := l.Allow("k")
	if allowed || remaining != 0 {
		t.Fatalf("partial refill Allow = %v, %d; want false, 0", allowed, remaining)
	}
	if retry != 150*time.Millisecond {
		t.Fatalf("retryAfter = %s, want 150ms", retry)
	}
	now = now.Add(150 * time.Millisecond) // 1.0 token total
	if allowed, _, _ := l.Allow("k"); !allowed {
		t.Fatal("Allow after full refill denied")
	}
}

func TestLimiterKeysIndependent(t *testing.T) {
	l, err := New(1, 1) // slow real clock; refill is negligible within the test
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if allowed, _, _ := l.Allow("a"); !allowed {
		t.Fatal("first Allow(a) denied")
	}
	if allowed, _, _ := l.Allow("a"); allowed {
		t.Fatal("second Allow(a) allowed")
	}
	if allowed, _, _ := l.Allow("b"); !allowed {
		t.Fatal("first Allow(b) denied")
	}
	if allowed, _, _ := l.Allow(""); !allowed {
		t.Fatal("first Allow(empty) denied")
	}
	if allowed, _, _ := l.Allow(""); allowed {
		t.Fatal("second Allow(empty) allowed")
	}
	if got := l.Len(); got != 3 {
		t.Errorf("Len() = %d, want 3", got)
	}
}

func TestLimiterIdleEviction(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	now := base
	l, err := New(1, 1,
		WithClock(func() time.Time { return now }),
		WithIdleTTL(10*time.Second),
		WithSweepInterval(3*time.Second),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	l.Allow("a") // t=0
	now = base.Add(4 * time.Second)
	l.Allow("b") // sweep due: a idle 4s < 10s, kept
	if got := l.Len(); got != 2 {
		t.Fatalf("Len after b = %d, want 2", got)
	}

	now = base.Add(11 * time.Second)
	l.Allow("c") // sweep due: a idle 11s >= 10s evicted, b idle 7s kept
	if got := l.Len(); got != 2 {
		t.Fatalf("Len after c = %d, want 2 (a evicted)", got)
	}
	if keys := bucketKeys(l); !equalStrings(keys, []string{"b", "c"}) {
		t.Errorf("buckets after c = %v, want [b c]", keys)
	}

	now = base.Add(15 * time.Second)
	l.Allow("d") // sweep due: b idle 11s >= 10s evicted, c idle 4s kept
	if keys := bucketKeys(l); !equalStrings(keys, []string{"c", "d"}) {
		t.Errorf("buckets after d = %v, want [c d]", keys)
	}
}

func TestLimiterMaxKeysBound(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	now := base
	l, err := New(1, 1,
		WithClock(func() time.Time { return now }),
		WithMaxKeys(2),
		WithIdleTTL(time.Hour),
		WithSweepInterval(time.Hour),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	l.Allow("a") // t=0
	now = base.Add(1 * time.Second)
	l.Allow("b")
	now = base.Add(2 * time.Second)
	l.Allow("c") // evicts oldest "a"
	if keys := bucketKeys(l); !equalStrings(keys, []string{"b", "c"}) {
		t.Fatalf("buckets = %v, want [b c]", keys)
	}

	// Touching "b" refreshes its recency so "c" is evicted next.
	now = base.Add(3 * time.Second)
	l.Allow("b")
	now = base.Add(4 * time.Second)
	l.Allow("d")
	if keys := bucketKeys(l); !equalStrings(keys, []string{"b", "d"}) {
		t.Fatalf("buckets after touch = %v, want [b d]", keys)
	}

	// The map never grows past maxKeys.
	for i := 0; i < 50; i++ {
		now = now.Add(time.Millisecond)
		l.Allow("extra-" + strconv.Itoa(i))
		if got := l.Len(); got > 2 {
			t.Fatalf("Len() = %d, want <= 2", got)
		}
	}
}

func TestLimiterClockGoingBackwards(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	now := base
	l, err := New(1, 1, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if allowed, _, _ := l.Allow("k"); !allowed {
		t.Fatal("initial Allow denied")
	}
	now = base.Add(-time.Minute)
	allowed, retry, _ := l.Allow("k")
	if allowed {
		t.Fatal("clock going backwards should not grant tokens")
	}
	if retry <= 0 {
		t.Errorf("retryAfter = %s, want positive", retry)
	}
	if l.Len() != 1 {
		t.Errorf("bucket unexpectedly evicted: Len=%d", l.Len())
	}
}

func TestNewValidation(t *testing.T) {
	bad := []struct {
		name  string
		rate  float64
		burst int
		opts  []Option
	}{
		{"zero rate", 0, 1, nil},
		{"negative rate", -1, 1, nil},
		{"NaN rate", math.NaN(), 1, nil},
		{"Inf rate", math.Inf(1), 1, nil},
		{"zero burst", 1, 0, nil},
		{"negative burst", 1, -2, nil},
		{"zero idle ttl", 1, 1, []Option{WithIdleTTL(0)}},
		{"zero max keys", 1, 1, []Option{WithMaxKeys(0)}},
		{"zero sweep interval", 1, 1, []Option{WithSweepInterval(0)}},
		{"nil clock", 1, 1, []Option{WithClock(nil)}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.rate, tc.burst, tc.opts...); err == nil {
				t.Fatalf("expected error")
			}
		})
	}
}

func TestLimiterConcurrentAllow(t *testing.T) {
	// Rate is slow enough that refill is negligible during the test.
	l, err := New(0.0001, 10)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if ok, _, _ := l.Allow("shared"); ok {
					allowed.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != 10 {
		t.Errorf("allowed count = %d, want 10", got)
	}
}

func doReq(t *testing.T, h http.Handler, remote, method, target string, headers map[string]string) *httptest.ResponseRecorder {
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

func TestMiddlewareWithKeyFunc(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l, err := New(1, 2, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	e := echo.New()
	e.HTTPErrorHandler = func(c *echo.Context, err error) {
		servicekit.WriteError(c, err)
	}
	e.Use(l.Middleware(func(c *echo.Context) string {
		return c.Request().Header.Get("X-Install-ID")
	}))
	e.GET("/x", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	headers := map[string]string{"X-Install-ID": "install-1"}
	rec := doReq(t, e, "203.0.113.1:1", http.MethodGet, "/x", headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("first status = %d", rec.Code)
	}
	if got := rec.Header().Get(HeaderRateLimitRemaining); got != "1" {
		t.Errorf("first remaining = %q, want 1", got)
	}

	rec = doReq(t, e, "203.0.113.1:1", http.MethodGet, "/x", headers)
	if rec.Code != http.StatusOK || rec.Header().Get(HeaderRateLimitRemaining) != "0" {
		t.Fatalf("second status=%d remaining=%q", rec.Code, rec.Header().Get(HeaderRateLimitRemaining))
	}

	rec = doReq(t, e, "203.0.113.1:1", http.MethodGet, "/x", headers)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("third status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get(HeaderRetryAfter); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
	if got := rec.Header().Get(HeaderRateLimitRemaining); got != "" {
		t.Errorf("remaining header on denial = %q, want unset", got)
	}
	var env servicekit.ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if env.Error.Code != "rate_limited" || env.Error.Message == "" || env.Error.RequestID == "" {
		t.Errorf("error envelope = %+v", env.Error)
	}

	// Another install ID has its own bucket.
	rec = doReq(t, e, "203.0.113.1:1", http.MethodGet, "/x", map[string]string{"X-Install-ID": "install-2"})
	if rec.Code != http.StatusOK {
		t.Fatalf("other key status = %d", rec.Code)
	}

	// Refill after one second using the injected clock.
	now = now.Add(time.Second)
	rec = doReq(t, e, "203.0.113.1:1", http.MethodGet, "/x", headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("refilled status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get(HeaderRateLimitRemaining); got != "0" {
		t.Errorf("refilled remaining = %q, want 0", got)
	}
}

func TestMiddlewareDefaultsToRealIP(t *testing.T) {
	mw, err := Middleware(0.0001, 1, nil)
	if err != nil {
		t.Fatalf("Middleware: %v", err)
	}
	e := echo.New()
	e.HTTPErrorHandler = func(c *echo.Context, err error) {
		servicekit.WriteError(c, err)
	}
	e.Use(mw)
	e.GET("/x", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	rec := doReq(t, e, "203.0.113.7:1234", http.MethodGet, "/x", map[string]string{"X-Forwarded-For": "198.51.100.1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("first status = %d", rec.Code)
	}
	// The untrusted peer cannot rotate its bucket by spoofing X-Forwarded-For.
	rec = doReq(t, e, "203.0.113.7:5678", http.MethodGet, "/x", map[string]string{"X-Forwarded-For": "198.51.100.2"})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", rec.Code)
	}
	// Another real client IP gets its own bucket.
	rec = doReq(t, e, "203.0.113.8:1234", http.MethodGet, "/x", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP status = %d, want 200", rec.Code)
	}

	if _, err := Middleware(0, 1, nil); err == nil {
		t.Error("expected error for zero rate")
	}
	if _, err := Middleware(1, 0, nil); err == nil {
		t.Error("expected error for zero burst")
	}
}

func TestNilLimiterMiddleware(t *testing.T) {
	var l *Limiter
	e := echo.New()
	e.HTTPErrorHandler = func(c *echo.Context, err error) { servicekit.WriteError(c, err) }
	e.Use(l.Middleware(nil))
	e.GET("/x", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })
	rec := doReq(t, e, "203.0.113.1:1", http.MethodGet, "/x", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("nil limiter status = %d, want 500", rec.Code)
	}
}

func bucketKeys(l *Limiter) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	keys := make([]string, 0, len(l.buckets))
	for key := range l.buckets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
