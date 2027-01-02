// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package app wires the gateway route classifier, per-class gates and rate
// limiters, and the reverse proxies to the owning services. It contains no
// business logic and performs no response caching.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/gateway/internal/routes"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/ratelimit"
)

const (
	ctxKeyRouteResult = "gateway.route_result"

	headerInstallID = "X-Axl-Install-Id"

	defaultPreflightAllowHeaders = "X-Axl-*, Accept-Language, Content-Type, Authorization, If-None-Match"
	preflightMaxAge              = "86400"
	preflightAllowMethods        = "GET, HEAD, OPTIONS"

	maxInstallIDKeyLen = 256
)

// options holds overrides applied on top of a Config.
type options struct {
	logger                  *slog.Logger
	rateLimits              *RateLimits
	proxy                   *ProxyConfig
	clock                   func() time.Time
	analyticsWorkerDisabled bool
}

// Option customizes App construction.
type Option func(*options) error

// WithLogger sets the logger used for upstream proxy error diagnostics.
func WithLogger(logger *slog.Logger) Option {
	return func(o *options) error {
		if logger == nil {
			return errors.New("logger must not be nil")
		}
		o.logger = logger
		return nil
	}
}

// WithRateLimits overrides the configured rate limits.
func WithRateLimits(limits RateLimits) Option {
	return func(o *options) error {
		o.rateLimits = &limits
		return nil
	}
}

// WithProxyConfig overrides the upstream transport configuration.
func WithProxyConfig(proxy ProxyConfig) Option {
	return func(o *options) error {
		o.proxy = &proxy
		return nil
	}
}

// WithoutAnalyticsWorker disables the background analytics emitter goroutine.
// Events still enqueue (and drop when the queue is full) but are only
// delivered by FlushAnalytics or Close. Intended for deterministic tests.
func WithoutAnalyticsWorker() Option {
	return func(o *options) error {
		o.analyticsWorkerDisabled = true
		return nil
	}
}

// WithRateLimitClock injects the clock used by the token-bucket limiters. It
// is primarily intended for deterministic tests.
func WithRateLimitClock(now func() time.Time) Option {
	return func(o *options) error {
		if now == nil {
			return errors.New("rate limit clock must not be nil")
		}
		o.clock = now
		return nil
	}
}

type proxyEntry struct {
	target    *url.URL
	proxy     *httputil.ReverseProxy
	transport *http.Transport // owned transport for routing-snapshot proxies
}

// App is the gateway request handler.
type App struct {
	cfg               Config
	logger            *slog.Logger
	classifier        *routes.Classifier
	trustedProxies    []*net.IPNet
	proxies           map[routes.Upstream]*proxyEntry
	generalTransport  *http.Transport
	assetsTransport   *http.Transport
	rateLimitDisabled bool
	rateLimited       map[string]echo.HandlerFunc
	cloudflareGuarded echo.HandlerFunc
	analytics         *analyticsEmitter
	closeOnce         sync.Once

	routingMetrics      *routingMetrics
	routingEnabled      bool
	routingPath         string
	routingPollInterval time.Duration
	routingMu           sync.RWMutex
	routingSnapshot     *routingSnapshot
	routingLastError    string
	routingPollMu       sync.Mutex
	routingPollKind     uint8
	routingPollHash     [32]byte
	routingPollErr      string
	routingCancel       context.CancelFunc
	routingDone         chan struct{}
}

// New validates cfg, applies opts and builds the per-upstream reverse proxies
// and per-class rate limiters.
func New(cfg Config, opts ...Option) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("gateway: invalid config: %w", err)
	}

	var o options
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&o); err != nil {
			return nil, fmt.Errorf("gateway: %w", err)
		}
	}
	if o.rateLimits != nil {
		if err := o.rateLimits.Validate(); err != nil {
			return nil, fmt.Errorf("gateway: %w", err)
		}
		cfg.RateLimits = *o.rateLimits
	}
	if o.proxy != nil {
		if err := o.proxy.Validate(); err != nil {
			return nil, fmt.Errorf("gateway: %w", err)
		}
		cfg.Proxy = *o.proxy
	}

	logger := o.logger
	if logger == nil {
		logger = slog.Default()
	}

	classifier, err := routes.NewClassifier(cfg.AdminHosts)
	if err != nil {
		return nil, fmt.Errorf("gateway: classifier: %w", err)
	}
	trustedProxies, err := servicekit.ParseCIDRs(cfg.ServiceKit.TrustedProxyCIDRs)
	if err != nil {
		return nil, fmt.Errorf("gateway: trusted proxies: %w", err)
	}

	a := &App{
		cfg:               cfg,
		logger:            logger,
		classifier:        classifier,
		trustedProxies:    trustedProxies,
		proxies:           make(map[routes.Upstream]*proxyEntry),
		rateLimitDisabled: cfg.RateLimitDisabled,
		rateLimited:       make(map[string]echo.HandlerFunc),
	}

	a.generalTransport = newUpstreamTransport(cfg.Proxy, cfg.Proxy.ResponseHeaderTimeout)
	a.assetsTransport = newUpstreamTransport(cfg.Proxy, cfg.Proxy.AssetsResponseHeaderTimeout)

	for _, entry := range cfg.Upstreams.entries() {
		target, err := parseUpstreamURL(entry.name, entry.url)
		if err != nil {
			return nil, fmt.Errorf("gateway: %w", err)
		}
		if target == nil {
			// Explicitly disabled upstream: never construct a proxy or dial an
			// empty URL. Classes targeting it return 503 upstream_unconfigured.
			continue
		}
		var transport http.RoundTripper = a.generalTransport
		if entry.name == routes.UpstreamAssets {
			transport = a.assetsTransport
		}
		a.proxies[entry.name] = &proxyEntry{
			target: target,
			proxy: &httputil.ReverseProxy{
				Rewrite:        a.rewriteProxyRequest(target),
				ModifyResponse: modifyProxyResponse,
				ErrorHandler:   a.handleProxyError,
				Transport:      transport,
				ErrorLog:       slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
			},
		}
	}

	if cfg.CloudflareOnly {
		gate, err := servicekit.CloudflareOnly()
		if err != nil {
			return nil, fmt.Errorf("gateway: cloudflare gate: %w", err)
		}
		a.cloudflareGuarded = gate(a.rateLimitAndForward)
	}

	if !cfg.RateLimitDisabled {
		for _, quota := range rateLimitQuotas() {
			limit, ok := cfg.RateLimits.ForQuota(quota)
			if !ok {
				return nil, fmt.Errorf("gateway: missing rate limit for quota %s", quota)
			}
			var limiterOpts []ratelimit.Option
			if o.clock != nil {
				limiterOpts = append(limiterOpts, ratelimit.WithClock(o.clock))
			}
			limiter, err := ratelimit.New(limit.RPS, limit.Burst, limiterOpts...)
			if err != nil {
				return nil, fmt.Errorf("gateway: rate limiter %s: %w", quota, err)
			}
			keyFn := ipRateLimitKey
			if quota == routes.QuotaUpdatesCheck {
				keyFn = checkRateLimitKey
			}
			middleware := limiter.Middleware(keyFn)
			a.rateLimited[quota] = middleware(a.afterRateLimit)
		}
	}

	analyticsToken := strings.TrimSpace(cfg.Analytics.ServiceToken)
	if analyticsToken == "" {
		analyticsToken = strings.TrimSpace(cfg.ServiceKit.ServiceToken)
	}
	if strings.TrimSpace(cfg.Analytics.InternalURL) != "" {
		if analyticsToken == "" {
			logger.Warn("gateway analytics emitter disabled: ANALYTICS_INTERNAL_URL is set but INTERNAL_SERVICE_TOKEN is empty",
				"analytics_internal_url", strings.TrimSpace(cfg.Analytics.InternalURL),
			)
		} else {
			emitter, err := newAnalyticsEmitter(cfg.Analytics, analyticsToken, logger, o.analyticsWorkerDisabled)
			if err != nil {
				return nil, fmt.Errorf("gateway: analytics emitter: %w", err)
			}
			a.analytics = emitter
		}
	}

	if err := a.initRouting(); err != nil {
		if a.analytics != nil {
			a.analytics.close()
		}
		if a.generalTransport != nil {
			a.generalTransport.CloseIdleConnections()
		}
		if a.assetsTransport != nil {
			a.assetsTransport.CloseIdleConnections()
		}
		return nil, err
	}

	return a, nil
}

// Mount registers the gateway fallback handler on an Echo instance. The
// wildcard route sits behind servicekit's concrete /healthz and /readyz
// routes, which Echo's router resolves first because static nodes win over
// wildcard nodes.
func (a *App) Mount(e *echo.Echo) error {
	if a == nil {
		return errors.New("gateway: app is nil")
	}
	if e == nil {
		return errors.New("gateway: echo instance is nil")
	}
	e.Any("/*", a.Handle)
	return nil
}

// CloseIdleConnections closes idle connections held by the upstream
// transports, including transports owned by the active routing snapshot.
func (a *App) CloseIdleConnections() {
	if a == nil {
		return
	}
	if a.generalTransport != nil {
		a.generalTransport.CloseIdleConnections()
	}
	if a.assetsTransport != nil {
		a.assetsTransport.CloseIdleConnections()
	}
	a.closeRoutingIdleConnections()
}

// Close stops the analytics worker, flushes pending events with the configured
// analytics timeout, and closes idle upstream connections. It is idempotent
// and best-effort; analytics delivery failures are logged and counted but do
// not fail shutdown.
func (a *App) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		a.stopRoutingPoller()
		if a.analytics != nil {
			a.analytics.close()
		}
		a.CloseIdleConnections()
	})
	return nil
}

// AnalyticsStats returns the current analytics emitter counters.
func (a *App) AnalyticsStats() AnalyticsStats {
	if a == nil {
		return AnalyticsStats{}
	}
	return a.analytics.stats()
}

// FlushAnalytics sends all currently queued analytics events. When the
// background worker is enabled the request is handled by the worker; with
// WithoutAnalyticsWorker it drains the queue synchronously.
func (a *App) FlushAnalytics(ctx context.Context) error {
	if a == nil || a.analytics == nil {
		return nil
	}
	return a.analytics.flush(ctx)
}

// RouteClassResolver derives the gateway route class from the request method,
// host and path for servicekit access logs and metrics using the default
// classifier. App.RouteClassResolver uses the app-specific admin hosts.
func RouteClassResolver(c *echo.Context) string {
	return routeClassResolver(c, routes.Classify)
}

// RouteClassResolver derives the gateway route class using the app's
// configured admin hosts.
func (a *App) RouteClassResolver(c *echo.Context) string {
	classify := routes.Classify
	if a != nil && a.classifier != nil {
		classify = a.classifier.Classify
	}
	return routeClassResolver(c, classify)
}

func routeClassResolver(c *echo.Context, classify func(method, host, path string) routes.Result) string {
	if c == nil {
		return ""
	}
	req := c.Request()
	if req == nil || req.URL == nil {
		return ""
	}
	result := classify(req.Method, req.Host, req.URL.Path)
	if result.Outcome != routes.OutcomeMatched {
		return ""
	}
	return string(result.Class)
}

func (a *App) classify(req *http.Request) routes.Result {
	if req == nil || req.URL == nil {
		return routes.Result{Outcome: routes.OutcomeNotFound}
	}
	if a == nil || a.classifier == nil {
		return routes.Classify(req.Method, req.Host, req.URL.Path)
	}
	return a.classifier.Classify(req.Method, req.Host, req.URL.Path)
}

// Handle classifies the request, applies the per-class request timeout and
// gates, proxies to the owning upstream, and emits one analytics access event
// when analytics emission is enabled. Streaming classes (assets.download and
// downloads.public) never receive a request-context deadline; every other
// path, including 404/405 handling, is bounded by cfg.RequestTimeout.
func (a *App) Handle(c *echo.Context) error {
	if a.analytics == nil {
		return a.handle(c)
	}
	return a.handleWithAnalytics(c)
}

func (a *App) handleWithAnalytics(c *echo.Context) error {
	start := time.Now()
	req := c.Request()
	var result routes.Result
	if req != nil && req.URL != nil {
		result = a.classify(req)
	}
	event := buildAnalyticsEvent(c, req, result, start)

	original := c.Response()
	counter := &countingResponseWriter{ResponseWriter: original}
	c.SetResponse(counter)
	defer c.SetResponse(original)

	err := a.handle(c)
	if err != nil {
		servicekit.WriteError(c, err)
	}

	status := counter.statusCode()
	event.Status = status
	event.Bytes = counter.bytes
	event.LatencyMS = elapsedMillis(start)
	event.Outcome = analyticsOutcome(status)
	event.ErrorCode = truncateUTF8(servicekit.ErrorCode(c), maxErrorCodeLen)
	a.analytics.enqueue(event)
	return nil
}

func (a *App) handle(c *echo.Context) error {
	req := c.Request()
	if req == nil || req.URL == nil {
		return servicekit.NotFound("not_found", "route not found")
	}

	result := a.classify(req)
	streaming := result.Outcome == routes.OutcomeMatched && isStreamingClass(result.Class)
	if !streaming {
		ctx, cancel := context.WithTimeout(req.Context(), a.cfg.RequestTimeout)
		defer cancel()
		req = req.WithContext(ctx)
		c.SetRequest(req)
	}

	err := a.dispatch(c, req, result)
	if !streaming && !responseCommitted(c) && errors.Is(c.Request().Context().Err(), context.DeadlineExceeded) {
		return servicekit.GatewayTimeout("upstream_timeout", "upstream request timed out")
	}
	return err
}

func isStreamingClass(class routes.RouteClass) bool {
	return class == routes.ClassAssetsDownload || class == routes.ClassDownloadsPublic
}

func responseCommitted(c *echo.Context) bool {
	if c == nil {
		return false
	}
	resp, err := echo.UnwrapResponse(c.Response())
	return err == nil && resp != nil && resp.Committed
}

func (a *App) dispatch(c *echo.Context, req *http.Request, result routes.Result) error {
	switch result.Outcome {
	case routes.OutcomeNotFound:
		return servicekit.NotFound("not_found", "route not found")
	case routes.OutcomeMethodNotAllowed:
		if result.Flags.Has(routes.FlagCORS) {
			c.Response().Header().Set("Access-Control-Allow-Origin", "*")
		}
		if len(result.Allow) > 0 {
			c.Response().Header().Set("Allow", strings.Join(result.Allow, ", "))
		}
		return servicekit.MethodNotAllowed("method_not_allowed", "method not allowed")
	case routes.OutcomeMatched:
	default:
		return servicekit.NotFound("not_found", "route not found")
	}

	if result.Flags.Has(routes.FlagCORS) {
		c.Response().Header().Set("Access-Control-Allow-Origin", "*")
	}
	c.Set(ctxKeyRouteResult, result)

	if result.Flags.Has(routes.FlagCloudflareOnly) && a.cloudflareGuarded != nil {
		return a.cloudflareGuarded(c)
	}
	return a.rateLimitAndForward(c)
}

func (a *App) rateLimitAndForward(c *echo.Context) error {
	result := routeResult(c)
	if !a.rateLimitDisabled {
		if handler, ok := a.rateLimited[result.Quota()]; ok {
			return handler(c)
		}
	}
	return a.afterRateLimit(c)
}

func (a *App) afterRateLimit(c *echo.Context) error {
	result := routeResult(c)
	req := c.Request()

	if result.Flags.Has(routes.FlagAdminRequired) {
		if !hasBearerAuthorization(req.Header.Get(servicekit.HeaderAuthorization)) {
			c.Response().Header().Set("WWW-Authenticate", `Bearer realm="admin"`)
			return servicekit.Unauthorized("unauthorized", "missing or invalid bearer token")
		}
	}

	entry := a.resolveProxy(result)
	if entry == nil || entry.proxy == nil || entry.target == nil {
		return servicekit.ServiceUnavailable("upstream_unconfigured", "upstream is not configured")
	}

	if result.Flags.Has(routes.FlagCORS) &&
		req.Method == http.MethodOptions &&
		strings.TrimSpace(req.Header.Get("Access-Control-Request-Method")) != "" {
		return writePreflight(c, req)
	}

	return a.proxy(c, result, entry)
}

func routeResult(c *echo.Context) routes.Result {
	if value, ok := c.Get(ctxKeyRouteResult).(routes.Result); ok {
		return value
	}
	req := c.Request()
	if req == nil || req.URL == nil {
		return routes.Result{Outcome: routes.OutcomeNotFound}
	}
	return routes.Classify(req.Method, req.Host, req.URL.Path)
}

func hasBearerAuthorization(header string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	return strings.TrimSpace(token) != ""
}

func writePreflight(c *echo.Context, req *http.Request) error {
	header := c.Response().Header()
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Access-Control-Allow-Methods", preflightAllowMethods)
	header.Set("Access-Control-Allow-Headers", preflightAllowHeaders(req))
	header.Set("Access-Control-Max-Age", preflightMaxAge)
	return c.NoContent(http.StatusNoContent)
}

func preflightAllowHeaders(req *http.Request) string {
	requested := strings.TrimSpace(req.Header.Get("Access-Control-Request-Headers"))
	if isSafeHeaderList(requested) {
		return requested
	}
	return defaultPreflightAllowHeaders
}

func isSafeHeaderList(value string) bool {
	if value == "" || len(value) > 2048 {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] > 0x7E {
			return false
		}
	}
	return true
}

func ipRateLimitKey(c *echo.Context) string {
	return "ip:" + resolvedIP(c)
}

func checkRateLimitKey(c *echo.Context) string {
	if req := c.Request(); req != nil {
		if id := strings.TrimSpace(req.Header.Get(headerInstallID)); id != "" {
			if len(id) > maxInstallIDKeyLen {
				sum := sha256.Sum256([]byte(id))
				id = hex.EncodeToString(sum[:])
			}
			return "install:" + id
		}
	}
	return "ip:" + resolvedIP(c)
}

func resolvedIP(c *echo.Context) string {
	ip := strings.TrimSpace(servicekit.RealIP(c))
	if ip == "" {
		return "unknown"
	}
	return ip
}

type proxyRequestState struct {
	c         *echo.Context
	requestID string
	class     routes.RouteClass
	upstream  routes.Upstream
	cors      bool
}

type proxyStateKey struct{}

func (a *App) proxy(c *echo.Context, result routes.Result, entry *proxyEntry) error {
	req := c.Request()
	requestID := servicekit.RequestID(c)
	if requestID == "" {
		requestID = req.Header.Get(servicekit.HeaderRequestID)
	}
	state := &proxyRequestState{
		c:         c,
		requestID: requestID,
		class:     result.Class,
		upstream:  result.Upstream,
		cors:      result.Flags.Has(routes.FlagCORS),
	}
	// ReverseProxy appends headers. modifyProxyResponse supplies the single
	// request ID on success and the error handler sets it on failure.
	c.Response().Header().Del(servicekit.HeaderRequestID)
	if state.cors {
		// The proxied response gets its single CORS header from
		// modifyProxyResponse; reverse proxies append response headers, so
		// drop the early error-path header before handing off.
		c.Response().Header().Del("Access-Control-Allow-Origin")
	}
	ctx := context.WithValue(req.Context(), proxyStateKey{}, state)
	entry.proxy.ServeHTTP(c.Response(), req.WithContext(ctx))
	return nil
}

// Only the direct proxy can attest that it terminated TLS. A chain of values
// is ambiguous, so keep SetXForwarded's transport-derived scheme in that case.
func (a *App) forwardedHTTPS(req *http.Request) bool {
	values := req.Header.Values("X-Forwarded-Proto")
	if len(values) != 1 || !strings.EqualFold(strings.TrimSpace(values[0]), "https") {
		return false
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	peer := net.ParseIP(host)
	for _, network := range a.trustedProxies {
		if network.Contains(peer) {
			return true
		}
	}
	return false
}

func (a *App) rewriteProxyRequest(target *url.URL) func(*httputil.ProxyRequest) {
	return func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		// ReverseProxy sanitizes unparsable query parameters before Rewrite;
		// restore the inbound raw query verbatim.
		pr.Out.URL.RawQuery = pr.In.URL.RawQuery
		pr.SetXForwarded()
		state, _ := pr.In.Context().Value(proxyStateKey{}).(*proxyRequestState)
		if state == nil {
			return
		}
		if state.class == routes.ClassAdminUI {
			// AxoAdmin compares Origin with the public host and scheme. Use the
			// host matched by the classifier, never an inbound X-Forwarded-Host.
			pr.Out.Host = pr.In.Host
			if a.forwardedHTTPS(pr.In) {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
		}
		// Rewrite strips inbound forwarding headers before this callback, so
		// SetXForwarded would only see the direct peer. Forward the resolved
		// client IP instead so downstream gates (e.g. assets' Cloudflare-only
		// check behind this trusted gateway hop) see the real origin.
		if ip := strings.TrimSpace(servicekit.RealIP(state.c)); ip != "" {
			pr.Out.Header.Set("X-Forwarded-For", ip)
		}
		if state.requestID != "" {
			pr.Out.Header.Set(servicekit.HeaderRequestID, state.requestID)
		}
	}
}

func modifyProxyResponse(resp *http.Response) error {
	if resp == nil || resp.Request == nil {
		return nil
	}
	state, ok := resp.Request.Context().Value(proxyStateKey{}).(*proxyRequestState)
	if !ok || state == nil {
		return nil
	}
	if state.requestID != "" {
		resp.Header.Set(servicekit.HeaderRequestID, state.requestID)
	}
	if state.cors {
		resp.Header.Set("Access-Control-Allow-Origin", "*")
	}
	return nil
}

func (a *App) handleProxyError(rw http.ResponseWriter, req *http.Request, err error) {
	state, _ := req.Context().Value(proxyStateKey{}).(*proxyRequestState)
	requestID := ""
	if state != nil {
		requestID = state.requestID
	}
	if requestID == "" && req != nil {
		requestID = req.Header.Get(servicekit.HeaderRequestID)
	}

	failure := classifyProxyFailure(req, err)
	attrs := []any{"request_id", requestID, "error", err.Error(), "failure", failure}
	if state != nil {
		attrs = append(attrs, "route_class", string(state.class), "upstream", string(state.upstream))
	}
	logCtx := context.Background()
	if req != nil {
		logCtx = req.Context()
		if req.URL != nil {
			attrs = append(attrs, "method", req.Method, "path", req.URL.Path)
		} else {
			attrs = append(attrs, "method", req.Method)
		}
	}
	a.logger.ErrorContext(logCtx, "gateway: upstream proxy error", attrs...)

	status := http.StatusBadGateway
	code := "upstream_unavailable"
	message := "upstream service unavailable"
	if failure == "context_deadline" || failure == "transport_timeout" {
		status = http.StatusGatewayTimeout
		code = "upstream_timeout"
		message = "upstream request timed out"
	}
	apiErr := servicekit.NewAPIError(status, code, message)

	if state != nil && state.c != nil {
		if state.cors {
			state.c.Response().Header().Set("Access-Control-Allow-Origin", "*")
		}
		servicekit.WriteError(state.c, apiErr)
		return
	}

	// Defensive fallback if a proxy error ever occurs outside the gateway
	// handler state (for example, in an isolated test of the proxy handler).
	rw.Header().Set(servicekit.HeaderRequestID, requestID)
	rw.Header().Set(echo.HeaderContentType, echo.MIMEApplicationJSONCharsetUTF8)
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(servicekit.ErrorEnvelope{
		Error: servicekit.ErrorDetail{
			Code:      code,
			Message:   message,
			RequestID: requestID,
		},
	})
}

// classifyProxyFailure distinguishes a request-context deadline (gateway
// per-class timeout), an upstream transport timeout (for example the response
// header timeout), an explicit cancellation (client disconnect), and other
// transport failures.
func classifyProxyFailure(req *http.Request, err error) string {
	var reqErr error
	if req != nil {
		reqErr = req.Context().Err()
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(reqErr, context.DeadlineExceeded):
		return "context_deadline"
	case errors.Is(err, context.Canceled) || errors.Is(reqErr, context.Canceled):
		return "canceled"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "transport_timeout"
	}
	return "transport_error"
}

func isUpstreamTimeout(req *http.Request, err error) bool {
	failure := classifyProxyFailure(req, err)
	return failure == "context_deadline" || failure == "transport_timeout"
}

func newUpstreamTransport(cfg ProxyConfig, responseHeaderTimeout time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: cfg.DialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          cfg.MaxIdleConns,
		MaxIdleConnsPerHost:   cfg.MaxIdleConnsPerHost,
		IdleConnTimeout:       cfg.IdleConnTimeout,
		TLSHandshakeTimeout:   cfg.TLSHandshakeTimeout,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: responseHeaderTimeout,
		DisableCompression:    true,
	}
}
