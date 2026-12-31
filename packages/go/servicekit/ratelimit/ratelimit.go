// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ratelimit implements an in-memory token-bucket rate limiter and an
// Echo middleware that renders denials with the servicekit error envelope.
//
// Buckets are refilled lazily on access and evicted when idle or when the
// configured maximum number of keys is reached, so no background goroutines
// are needed.
package ratelimit

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Default limiter bounds.
const (
	DefaultIdleTTL       = 10 * time.Minute
	DefaultMaxKeys       = 100_000
	DefaultSweepInterval = time.Minute
)

// Response headers set by the middleware.
const (
	HeaderRetryAfter         = "Retry-After"
	HeaderRateLimitRemaining = "X-RateLimit-Remaining"
)

// KeyFunc derives the rate-limit bucket key for a request. Typical choices
// are a launcher install ID or the resolved client IP.
type KeyFunc func(c *echo.Context) string

type options struct {
	idleTTL       time.Duration
	maxKeys       int
	sweepInterval time.Duration
	now           func() time.Time
}

// Option configures a Limiter.
type Option func(*options) error

// WithIdleTTL sets how long an unused bucket is kept before lazy eviction.
// It must be positive.
func WithIdleTTL(ttl time.Duration) Option {
	return func(o *options) error {
		if ttl <= 0 {
			return fmt.Errorf("ratelimit: idle TTL must be positive, got %s", ttl)
		}
		o.idleTTL = ttl
		return nil
	}
}

// WithMaxKeys bounds the number of tracked buckets. When the limit is reached
// the least-recently-seen bucket is evicted to make room. It must be at least 1.
func WithMaxKeys(n int) Option {
	return func(o *options) error {
		if n < 1 {
			return fmt.Errorf("ratelimit: max keys must be at least 1, got %d", n)
		}
		o.maxKeys = n
		return nil
	}
}

// WithSweepInterval sets how often Allow performs a full idle-bucket sweep.
// It must be positive.
func WithSweepInterval(interval time.Duration) Option {
	return func(o *options) error {
		if interval <= 0 {
			return fmt.Errorf("ratelimit: sweep interval must be positive, got %s", interval)
		}
		o.sweepInterval = interval
		return nil
	}
}

// WithClock injects the time source used for refill and eviction. It is
// primarily intended for deterministic tests.
func WithClock(now func() time.Time) Option {
	return func(o *options) error {
		if now == nil {
			return errors.New("ratelimit: clock must not be nil")
		}
		o.now = now
		return nil
	}
}

type bucket struct {
	tokens   float64
	last     time.Time
	lastSeen time.Time
}

// Limiter is a thread-safe in-memory token-bucket limiter keyed by an
// arbitrary string.
type Limiter struct {
	mu            sync.Mutex
	rate          float64
	burst         float64
	idleTTL       time.Duration
	maxKeys       int
	sweepInterval time.Duration
	now           func() time.Time
	buckets       map[string]*bucket
	lastSweep     time.Time
}

// New constructs a Limiter that replenishes rate tokens per second up to a
// maximum burst of burst tokens. Each key starts with a full burst.
func New(rate float64, burst int, opts ...Option) (*Limiter, error) {
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 {
		return nil, errors.New("ratelimit: rate must be positive and finite")
	}
	if burst < 1 {
		return nil, errors.New("ratelimit: burst must be at least 1")
	}
	cfg := options{
		idleTTL:       DefaultIdleTTL,
		maxKeys:       DefaultMaxKeys,
		sweepInterval: DefaultSweepInterval,
		now:           time.Now,
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}
	return &Limiter{
		rate:          rate,
		burst:         float64(burst),
		idleTTL:       cfg.idleTTL,
		maxKeys:       cfg.maxKeys,
		sweepInterval: cfg.sweepInterval,
		now:           cfg.now,
		buckets:       make(map[string]*bucket),
		lastSweep:     cfg.now(),
	}, nil
}

// Allow consumes one token from the bucket identified by key.
//
// When allowed is true, retryAfter is zero and remaining is the number of
// whole tokens left in the bucket after this request. When allowed is false,
// retryAfter is the time until the bucket holds a full token again and
// remaining is zero.
func (l *Limiter) Allow(key string) (allowed bool, retryAfter time.Duration, remaining int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if l.lastSweep.IsZero() {
		l.lastSweep = now
	}
	if now.After(l.lastSweep) && now.Sub(l.lastSweep) >= l.sweepInterval {
		l.sweepLocked(now)
		l.lastSweep = now
	}

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			l.makeRoomLocked()
		}
		b = &bucket{tokens: l.burst, last: now, lastSeen: now}
		l.buckets[key] = b
	}

	if elapsed := now.Sub(b.last); elapsed > 0 {
		if b.tokens < l.burst {
			b.tokens += elapsed.Seconds() * l.rate
			if b.tokens > l.burst {
				b.tokens = l.burst
			}
		}
		b.last = now
	}
	if b.lastSeen.Before(now) {
		b.lastSeen = now
	}

	if b.tokens >= 1 {
		b.tokens--
		remaining = int(math.Floor(b.tokens + 1e-9))
		if remaining < 0 {
			remaining = 0
		}
		return true, 0, remaining
	}

	needed := (1 - b.tokens) / l.rate
	retryAfter = time.Duration(math.Ceil(needed * float64(time.Second)))
	if retryAfter < time.Nanosecond {
		retryAfter = time.Nanosecond
	}
	return false, retryAfter, 0
}

// Len returns the number of buckets currently tracked by the limiter.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// sweepLocked deletes buckets that have not been seen for at least idleTTL.
func (l *Limiter) sweepLocked(now time.Time) {
	for key, b := range l.buckets {
		if now.Sub(b.lastSeen) >= l.idleTTL {
			delete(l.buckets, key)
		}
	}
}

// makeRoomLocked evicts least-recently-seen buckets until the map has room for
// one more key.
func (l *Limiter) makeRoomLocked() {
	for len(l.buckets) >= l.maxKeys {
		var (
			oldestKey  string
			oldestTime time.Time
			found      bool
		)
		for key, b := range l.buckets {
			if !found || b.lastSeen.Before(oldestTime) {
				oldestKey, oldestTime, found = key, b.lastSeen, true
			}
		}
		if !found {
			return
		}
		delete(l.buckets, oldestKey)
	}
}

// Middleware returns Echo middleware backed by this limiter. When keyFunc is
// nil, servicekit.RealIP is used.
//
// Allowed requests receive an X-RateLimit-Remaining header. Denied requests
// receive a 429 rate_limited API error (rendered as the shared envelope) and a
// Retry-After header with the integer number of seconds to wait.
func (l *Limiter) Middleware(keyFunc KeyFunc) echo.MiddlewareFunc {
	if keyFunc == nil {
		keyFunc = servicekit.RealIP
	}
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		if l == nil {
			return func(c *echo.Context) error {
				return servicekit.Internal("internal_error", "internal server error")
			}
		}
		return func(c *echo.Context) error {
			allowed, retryAfter, remaining := l.Allow(keyFunc(c))
			if !allowed {
				seconds := int(math.Ceil(retryAfter.Seconds()))
				if seconds < 1 {
					seconds = 1
				}
				c.Response().Header().Set(HeaderRetryAfter, strconv.Itoa(seconds))
				return servicekit.TooManyRequests("rate_limited", "rate limit exceeded")
			}
			c.Response().Header().Set(HeaderRateLimitRemaining, strconv.Itoa(remaining))
			return next(c)
		}
	}
}

// Middleware creates a new Limiter with the given rate (requests per second)
// and burst, and returns Echo middleware backed by it. When keyFunc is nil,
// servicekit.RealIP is used.
func Middleware(rate float64, burst int, keyFunc KeyFunc, opts ...Option) (echo.MiddlewareFunc, error) {
	limiter, err := New(rate, burst, opts...)
	if err != nil {
		return nil, err
	}
	return limiter.Middleware(keyFunc), nil
}
