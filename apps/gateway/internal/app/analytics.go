// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/gateway/internal/routes"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Field length limits from the analytics event contract.
const (
	maxSourceLen          = 64
	maxLauncherVersionLen = 64
	maxChannelLen         = 32
	maxPlatformLen        = 32
	maxArchLen            = 32
	maxPackageKindLen     = 64
	maxUserAgentLen       = 512
	maxClientIPLen        = 64
	maxInstallIDLen       = 128
	maxRequestIDLen       = 128
	maxUpstreamLen        = 64
	maxErrorCodeLen       = 64

	analyticsDropWarnInterval = 5 * time.Second
)

// AnalyticsEvent is one whitelisted gateway access event accepted by the
// analytics ingest endpoint. It never carries request bodies, query strings,
// Authorization or Cookie headers.
type AnalyticsEvent struct {
	OccurredAt      string  `json:"occurred_at"`
	Service         string  `json:"service"`
	RouteClass      string  `json:"route_class"`
	Outcome         string  `json:"outcome"`
	Status          int     `json:"status"`
	LatencyMS       float64 `json:"latency_ms"`
	Bytes           int64   `json:"bytes"`
	Source          string  `json:"source"`
	LauncherVersion string  `json:"launcher_version"`
	Channel         string  `json:"channel"`
	Platform        string  `json:"platform"`
	Arch            string  `json:"arch"`
	PackageKind     string  `json:"package_kind"`
	Priority        bool    `json:"priority"`
	UserAgent       string  `json:"user_agent"`
	ClientIP        string  `json:"client_ip"`
	InstallID       string  `json:"install_id"`
	RequestID       string  `json:"request_id"`
	Upstream        string  `json:"upstream"`
	ErrorCode       string  `json:"error_code"`
}

// AnalyticsStats exposes emitter counters. Enqueued, Sent, Dropped and Failed
// count events (Failed counts events in batches that could not be delivered).
type AnalyticsStats struct {
	Enqueued uint64
	Sent     uint64
	Dropped  uint64
	Failed   uint64
}

type analyticsEnvelope struct {
	Events []AnalyticsEvent `json:"events"`
}

type analyticsFlushRequest struct {
	ctx  context.Context
	done chan error
}

type analyticsEmitter struct {
	endpoint       string
	token          string
	batchSize      int
	flushInterval  time.Duration
	timeout        time.Duration
	logger         *slog.Logger
	client         *http.Client
	workerDisabled bool

	queue   chan AnalyticsEvent
	flushCh chan analyticsFlushRequest
	stopCh  chan context.Context
	doneCh  chan struct{}

	closeOnce sync.Once
	closed    atomic.Bool
	directMu  sync.Mutex

	enqueued     atomic.Uint64
	sent         atomic.Uint64
	dropped      atomic.Uint64
	failed       atomic.Uint64
	lastDropWarn atomic.Int64
}

func newAnalyticsEmitter(cfg AnalyticsConfig, token string, logger *slog.Logger, workerDisabled bool) (*analyticsEmitter, error) {
	if _, err := parseAnalyticsBaseURL(cfg.InternalURL); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.InternalURL), "/")
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: cfg.Timeout,
		DisableCompression:    true,
	}
	emitter := &analyticsEmitter{
		endpoint:       base + "/internal/events",
		token:          token,
		batchSize:      cfg.BatchSize,
		flushInterval:  cfg.FlushInterval,
		timeout:        cfg.Timeout,
		logger:         logger,
		workerDisabled: workerDisabled,
		queue:          make(chan AnalyticsEvent, cfg.QueueSize),
		flushCh:        make(chan analyticsFlushRequest),
		stopCh:         make(chan context.Context, 1),
		doneCh:         make(chan struct{}),
		client: &http.Client{
			Timeout:   cfg.Timeout,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if !workerDisabled {
		go emitter.run()
	}
	return emitter, nil
}

func (e *analyticsEmitter) enqueue(event AnalyticsEvent) {
	if e == nil {
		return
	}
	if e.closed.Load() {
		return
	}
	select {
	case e.queue <- event:
		e.enqueued.Add(1)
	default:
		dropped := e.dropped.Add(1)
		e.warnQueueFull(dropped)
	}
}

func (e *analyticsEmitter) warnQueueFull(dropped uint64) {
	now := time.Now().UnixNano()
	last := e.lastDropWarn.Load()
	if last != 0 && now-last < int64(analyticsDropWarnInterval) {
		return
	}
	if e.lastDropWarn.CompareAndSwap(last, now) {
		e.logger.Warn("gateway analytics queue full; dropping events",
			"dropped_total", dropped,
			"queue_size", cap(e.queue),
		)
	}
}

func (e *analyticsEmitter) stats() AnalyticsStats {
	if e == nil {
		return AnalyticsStats{}
	}
	return AnalyticsStats{
		Enqueued: e.enqueued.Load(),
		Sent:     e.sent.Load(),
		Dropped:  e.dropped.Load(),
		Failed:   e.failed.Load(),
	}
}

func (e *analyticsEmitter) run() {
	defer close(e.doneCh)
	ticker := time.NewTicker(e.flushInterval)
	defer ticker.Stop()

	pending := make([]AnalyticsEvent, 0, e.batchSize)
	flushPending := func(ctx context.Context) error {
		var firstErr error
		if len(pending) > 0 {
			if err := e.sendBatch(ctx, pending); err != nil {
				firstErr = err
			}
			pending = pending[:0]
		}
		for ctx.Err() == nil {
			batch := make([]AnalyticsEvent, 0, e.batchSize)
		drain:
			for len(batch) < e.batchSize {
				select {
				case event := <-e.queue:
					batch = append(batch, event)
				default:
					break drain
				}
			}
			if len(batch) == 0 {
				break
			}
			if err := e.sendBatch(ctx, batch); err != nil && firstErr == nil {
				firstErr = err
			}
			if len(batch) < e.batchSize {
				break
			}
		}
		if firstErr == nil && ctx.Err() != nil {
			firstErr = ctx.Err()
		}
		return firstErr
	}

	for {
		select {
		case event := <-e.queue:
			pending = append(pending, event)
			if len(pending) >= e.batchSize {
				_ = e.sendBatch(context.Background(), pending)
				pending = pending[:0]
			}
		case <-ticker.C:
			if len(pending) > 0 || len(e.queue) > 0 {
				_ = flushPending(context.Background())
			}
		case req := <-e.flushCh:
			req.done <- flushPending(req.ctx)
		case ctx := <-e.stopCh:
			_ = flushPending(ctx)
			return
		}
	}
}

func (e *analyticsEmitter) flush(ctx context.Context) error {
	if e == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if e.workerDisabled {
		return e.flushDirect(ctx)
	}
	req := analyticsFlushRequest{ctx: ctx, done: make(chan error, 1)}
	select {
	case e.flushCh <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-e.doneCh:
		return nil
	}
	select {
	case err := <-req.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *analyticsEmitter) flushDirect(ctx context.Context) error {
	if e == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.directMu.Lock()
	defer e.directMu.Unlock()

	var firstErr error
	for ctx.Err() == nil {
		batch := make([]AnalyticsEvent, 0, e.batchSize)
	drain:
		for len(batch) < e.batchSize {
			select {
			case event := <-e.queue:
				batch = append(batch, event)
			default:
				break drain
			}
		}
		if len(batch) == 0 {
			break
		}
		if err := e.sendBatch(ctx, batch); err != nil && firstErr == nil {
			firstErr = err
		}
		if len(batch) < e.batchSize {
			break
		}
	}
	if firstErr == nil && ctx.Err() != nil {
		firstErr = ctx.Err()
	}
	return firstErr
}

func (e *analyticsEmitter) sendBatch(ctx context.Context, batch []AnalyticsEvent) error {
	if len(batch) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := json.Marshal(analyticsEnvelope{Events: batch})
	if err != nil {
		e.failed.Add(uint64(len(batch)))
		e.logger.Error("gateway analytics batch encode failed", "event_count", len(batch), "error", err.Error())
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, e.endpoint, bytes.NewReader(payload))
	if err != nil {
		e.failed.Add(uint64(len(batch)))
		e.logger.Warn("gateway analytics batch request failed", "event_count", len(batch), "error", err.Error())
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.token)

	resp, err := e.client.Do(req)
	if err != nil {
		e.failed.Add(uint64(len(batch)))
		e.logger.Warn("gateway analytics batch failed", "event_count", len(batch), "error", err.Error())
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := fmt.Errorf("analytics ingest returned status %d", resp.StatusCode)
		e.failed.Add(uint64(len(batch)))
		e.logger.Warn("gateway analytics batch rejected", "event_count", len(batch), "status", resp.StatusCode)
		return err
	}
	e.sent.Add(uint64(len(batch)))
	return nil
}

func (e *analyticsEmitter) close() {
	if e == nil {
		return
	}
	e.closeOnce.Do(func() {
		e.closed.Store(true)
		timeout := e.timeout
		if timeout <= 0 {
			timeout = DefaultAnalyticsTimeout
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		if e.workerDisabled {
			_ = e.flushDirect(ctx)
		} else {
			select {
			case e.stopCh <- ctx:
			default:
			}
			select {
			case <-e.doneCh:
			case <-ctx.Done():
			}
		}
		e.client.CloseIdleConnections()
	})
}

// buildAnalyticsEvent collects the whitelisted request metadata at request
// start. Status, bytes, latency, outcome and error_code are filled in after
// the response has been written.
func buildAnalyticsEvent(c *echo.Context, req *http.Request, result routes.Result, start time.Time) AnalyticsEvent {
	event := AnalyticsEvent{
		OccurredAt: start.UTC().Format(time.RFC3339Nano),
		Service:    "gateway",
		RouteClass: "other",
	}
	if req == nil {
		return event
	}
	path := ""
	if req.URL != nil {
		path = req.URL.Path
	}
	event.RouteClass = analyticsRouteClass(result, path)
	event.Upstream = truncateUTF8(string(result.Upstream), maxUpstreamLen)

	header := req.Header
	var query map[string][]string
	if req.URL != nil {
		query = req.URL.Query()
	}
	queryGet := func(key string) string {
		if values, ok := query[key]; ok && len(values) > 0 {
			return values[0]
		}
		return ""
	}

	event.Source = truncateUTF8(firstNonEmpty(
		header.Get("X-Axl-Source"),
		queryGet("source"),
		header.Get("X-Axolotl-Client"),
	), maxSourceLen)
	event.LauncherVersion = truncateUTF8(firstNonEmpty(
		header.Get("X-Axl-Version"),
		header.Get("X-Axl-Launcher-Version"),
		header.Get("X-Axolotl-Version"),
		queryGet("current_version"),
		queryGet("version"),
	), maxLauncherVersionLen)
	event.Channel = truncateUTF8(firstNonEmpty(
		header.Get("X-Axl-Channel"),
		header.Get("X-Axolotl-Channel"),
		queryGet("channel"),
	), maxChannelLen)
	event.Platform = truncateUTF8(firstNonEmpty(
		header.Get("X-Axl-Platform"),
		header.Get("X-Axolotl-Platform"),
		queryGet("platform"),
	), maxPlatformLen)
	event.Arch = truncateUTF8(strings.TrimSpace(header.Get("X-Axl-Arch")), maxArchLen)
	event.PackageKind = truncateUTF8(strings.TrimSpace(header.Get("X-Axl-Package-Kind")), maxPackageKindLen)
	event.Priority = parsePriority(header.Get("X-Axl-Priority"))

	if id := header.Get("X-Axl-Install-Id"); strings.TrimSpace(id) != "" {
		event.InstallID = truncateUTF8(id, maxInstallIDLen)
	}
	event.UserAgent = truncateUTF8(req.UserAgent(), maxUserAgentLen)
	event.ClientIP = truncateUTF8(strings.TrimSpace(servicekit.RealIP(c)), maxClientIPLen)
	requestID := servicekit.RequestID(c)
	if requestID == "" {
		requestID = header.Get(servicekit.HeaderRequestID)
	}
	event.RequestID = truncateUTF8(requestID, maxRequestIDLen)
	return event
}

func analyticsRouteClass(result routes.Result, path string) string {
	if result.Outcome != routes.OutcomeMatched {
		return "other"
	}
	switch result.Class {
	case routes.ClassUpdatesPublic:
		switch {
		case path == "/v1/updates/check" || path == "/v1/updates/recheck" || path == "/latest":
			return "update_check"
		case strings.HasPrefix(path, "/api/downloads/"):
			return "download_resolve"
		default:
			return "other"
		}
	case routes.ClassAssetsDownload:
		return "download_fetch"
	case routes.ClassDownloadsPublic:
		switch {
		case strings.HasPrefix(path, "/dl/"):
			return "download_fetch"
		case path == "/v1/downloads/resolve":
			return "download_resolve"
		default:
			return "other"
		}
	case routes.ClassSecurityPublic:
		return "security_fetch"
	case routes.ClassNewsPublic:
		return "news_fetch"
	case routes.ClassAnnouncementsPublic:
		return "announcement_fetch"
	case routes.ClassAnnouncementsAdmin,
		routes.ClassUpdatesAdmin,
		routes.ClassMirrorsAdmin,
		routes.ClassSecurityAdmin,
		routes.ClassAnalyticsAdmin,
		routes.ClassAdminUI:
		return "admin"
	case routes.ClassUpdatesWebhook:
		return "webhook"
	default:
		return "other"
	}
}

func analyticsOutcome(status int) string {
	switch {
	case status == http.StatusNotModified:
		return "not_modified"
	case status >= 200 && status < 400:
		return "ok"
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound:
		return "rejected"
	case status == http.StatusTooManyRequests:
		return "rate_limited"
	case status >= 500:
		return "error"
	case status >= 400:
		return "invalid"
	default:
		return "ok"
	}
}

func parsePriority(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value == "true" || value == "1"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateUTF8(value string, maxBytes int) string {
	if maxBytes <= 0 || len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

func elapsedMillis(start time.Time) float64 {
	elapsed := time.Since(start)
	if elapsed < 0 {
		elapsed = 0
	}
	return float64(elapsed) / float64(time.Millisecond)
}

// countingResponseWriter tracks the final status code and number of body
// bytes written while preserving the optional interfaces used by Echo and
// httputil.ReverseProxy.
type countingResponseWriter struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (w *countingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *countingResponseWriter) WriteHeader(code int) {
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *countingResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *countingResponseWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *countingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hijacker, ok := w.ResponseWriter.(http.Hijacker); ok {
		return hijacker.Hijack()
	}
	return nil, nil, errors.New("hijacking not supported")
}

func (w *countingResponseWriter) statusCode() int {
	if w.status >= 100 && w.status <= 599 {
		return w.status
	}
	return http.StatusOK
}
