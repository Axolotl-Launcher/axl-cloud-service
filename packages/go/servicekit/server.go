// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package servicekit provides the shared HTTP runtime for Axolotl Cloud Go
// services: configuration loading, an Echo v5 server wrapper with graceful
// shutdown, request IDs, structured JSON access logs, a unified error
// envelope, health/readiness endpoints, Prometheus metrics on an internal
// listener, trusted-proxy client IP resolution, optional Cloudflare origin
// gating, security headers, CORS, authentication middleware (static tokens and
// optional OIDC role-based authorization) and GitHub webhook signature
// verification.
package servicekit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

// Default option values for New.
const (
	DefaultReadinessTimeout = 3 * time.Second
	DefaultShutdownTimeout  = 10 * time.Second
)

// Option customizes a Server created by New. Options return an error instead
// of panicking so configuration mistakes surface at startup.
type Option func(*serverOptions) error

type serverOptions struct {
	logger             *slog.Logger
	logWriter          io.Writer
	readinessChecks    []readinessEntry
	readinessTimeout   time.Duration
	routeClassResolver RouteClassResolver
	cloudflareOnly     bool
	cloudflareCIDRs    []string
	metricsRegistry    *prometheus.Registry
	extraCollectors    []prometheus.Collector
	healthRoutes       bool
	securityHeaders    bool
	cors               bool
	corsConfig         *CORSConfig
	accessLog          bool
	metrics            bool
	timeoutMiddleware  bool
	shutdownTimeout    time.Duration
	now                func() time.Time

	// listeners, when set, replaces the TCP listeners created from
	// cfg.HTTPAddr and cfg.InternalAddr. Intended for tests and embedding.
	listeners *listenerPair
}

type listenerPair struct {
	public   net.Listener
	internal net.Listener
}

func defaultServerOptions() serverOptions {
	return serverOptions{
		logWriter:         os.Stdout,
		readinessTimeout:  DefaultReadinessTimeout,
		healthRoutes:      true,
		securityHeaders:   true,
		accessLog:         true,
		metrics:           true,
		timeoutMiddleware: true,
		shutdownTimeout:   DefaultShutdownTimeout,
		now:               time.Now,
	}
}

// WithLogger uses a caller-supplied slog logger for the server and all
// access/error logs. When set, cfg.LogLevel and WithLogWriter are ignored.
func WithLogger(logger *slog.Logger) Option {
	return func(o *serverOptions) error {
		if logger == nil {
			return errors.New("logger must not be nil")
		}
		o.logger = logger
		return nil
	}
}

// WithLogWriter writes the default JSON logger to w instead of os.Stdout.
// Useful for tests or when logs are collected in-process.
func WithLogWriter(w io.Writer) Option {
	return func(o *serverOptions) error {
		if w == nil {
			return errors.New("log writer must not be nil")
		}
		o.logWriter = w
		return nil
	}
}

// WithReadinessCheck registers a named readiness check exposed by /readyz.
// Checks run in parallel on every readiness probe, bounded by the readiness
// timeout. Names must be non-empty and unique.
func WithReadinessCheck(name string, check ReadinessCheck) Option {
	return func(o *serverOptions) error {
		name = strings.TrimSpace(name)
		if name == "" {
			return errors.New("readiness check name must not be empty")
		}
		if check == nil {
			return fmt.Errorf("readiness check %q must not be nil", name)
		}
		for _, existing := range o.readinessChecks {
			if existing.name == name {
				return fmt.Errorf("duplicate readiness check %q", name)
			}
		}
		o.readinessChecks = append(o.readinessChecks, readinessEntry{name: name, check: check})
		return nil
	}
}

// WithReadinessTimeout bounds how long /readyz waits for checks. It must be
// positive.
func WithReadinessTimeout(timeout time.Duration) Option {
	return func(o *serverOptions) error {
		if timeout <= 0 {
			return fmt.Errorf("readiness timeout must be positive, got %s", timeout)
		}
		o.readinessTimeout = timeout
		return nil
	}
}

// WithRouteClassResolver sets a function that derives route classes for
// access logs and metrics. Returning "" falls back to SetRouteClass.
func WithRouteClassResolver(resolver RouteClassResolver) Option {
	return func(o *serverOptions) error {
		o.routeClassResolver = resolver
		return nil
	}
}

// WithCloudflareOnly enables or disables the Cloudflare-only origin gate. When
// enabled, requests whose resolved client IP is not inside the Cloudflare
// ranges are rejected with a 403 cloudflare_only envelope.
func WithCloudflareOnly(enabled bool) Option {
	return func(o *serverOptions) error {
		o.cloudflareOnly = enabled
		return nil
	}
}

// WithCloudflareCIDRs replaces the embedded official Cloudflare IP ranges used
// by the Cloudflare-only gate. Passing no values restores the embedded ranges.
func WithCloudflareCIDRs(cidrs ...string) Option {
	return func(o *serverOptions) error {
		o.cloudflareCIDRs = append([]string(nil), cidrs...)
		return nil
	}
}

// WithMetricsRegistry uses a caller-supplied Prometheus registry instead of a
// fresh per-server registry. Go/process collectors and HTTP metrics are
// registered on it (existing registrations of the same collectors are reused).
func WithMetricsRegistry(registry *prometheus.Registry) Option {
	return func(o *serverOptions) error {
		if registry == nil {
			return errors.New("metrics registry must not be nil")
		}
		o.metricsRegistry = registry
		return nil
	}
}

// WithCollectors registers additional Prometheus collectors during New.
func WithCollectors(collectors ...prometheus.Collector) Option {
	return func(o *serverOptions) error {
		for _, collector := range collectors {
			if collector == nil {
				return errors.New("collector must not be nil")
			}
			o.extraCollectors = append(o.extraCollectors, collector)
		}
		return nil
	}
}

// WithHealthRoutes controls automatic registration of GET /healthz and GET
// /readyz on the public router (enabled by default).
func WithHealthRoutes(enabled bool) Option {
	return func(o *serverOptions) error {
		o.healthRoutes = enabled
		return nil
	}
}

// WithSecurityHeaders controls the default security headers middleware on the
// public router (enabled by default).
func WithSecurityHeaders(enabled bool) Option {
	return func(o *serverOptions) error {
		o.securityHeaders = enabled
		return nil
	}
}

// WithCORS enables the default CORS middleware (for public GET routes)
// globally on the public router and switches Cross-Origin-Resource-Policy to
// cross-origin.
func WithCORS(enabled bool) Option {
	return func(o *serverOptions) error {
		o.cors = enabled
		return nil
	}
}

// WithCORSConfig enables CORS globally with a custom policy.
func WithCORSConfig(cfg CORSConfig) Option {
	return func(o *serverOptions) error {
		o.cors = true
		copyCfg := cfg
		o.corsConfig = &copyCfg
		return nil
	}
}

// WithAccessLog controls the structured JSON access log middleware (enabled by
// default).
func WithAccessLog(enabled bool) Option {
	return func(o *serverOptions) error {
		o.accessLog = enabled
		return nil
	}
}

// WithMetrics controls Prometheus metrics setup and the internal /metrics
// endpoint (enabled by default).
func WithMetrics(enabled bool) Option {
	return func(o *serverOptions) error {
		o.metrics = enabled
		return nil
	}
}

// WithTimeoutMiddleware enables or disables the global request timeout
// middleware (enabled by default). Disable it when the service applies
// per-route timeouts itself, for example a gateway that streams long-lived
// asset downloads while keeping short timeouts on metadata routes.
func WithTimeoutMiddleware(enabled bool) Option {
	return func(o *serverOptions) error {
		o.timeoutMiddleware = enabled
		return nil
	}
}

// WithShutdownTimeout bounds graceful shutdown draining in Start/Run. It must
// be positive.
func WithShutdownTimeout(timeout time.Duration) Option {
	return func(o *serverOptions) error {
		if timeout <= 0 {
			return fmt.Errorf("shutdown timeout must be positive, got %s", timeout)
		}
		o.shutdownTimeout = timeout
		return nil
	}
}

// withListeners injects pre-bound listeners (tests and embedders that manage
// their own sockets).
func withListeners(public, internal net.Listener) Option {
	return func(o *serverOptions) error {
		o.listeners = &listenerPair{public: public, internal: internal}
		return nil
	}
}

// withClock injects the clock used for access log latency and metrics.
func withClock(now func() time.Time) Option {
	return func(o *serverOptions) error {
		if now == nil {
			return errors.New("clock must not be nil")
		}
		o.now = now
		return nil
	}
}

// Server wraps the public Echo instance, the optional internal Echo instance
// that serves /metrics, and the lifecycle of both HTTP servers.
type Server struct {
	cfg    Config
	opts   serverOptions
	logger *slog.Logger

	// Echo is the public Echo instance. Services mount their routes on it
	// after New returns and before Start is called.
	Echo *echo.Echo
	// Internal is the internal Echo instance serving /metrics. It is nil when
	// cfg.InternalAddr is empty.
	Internal *echo.Echo

	trustedProxies     []*net.IPNet
	cloudflareCIDRs    []*net.IPNet
	readinessChecks    []readinessEntry
	readinessTimeout   time.Duration
	routeClassResolver RouteClassResolver

	registry       *prometheus.Registry
	metrics        *httpMetrics
	metricsHandler http.Handler

	now             func() time.Time
	shutdownTimeout time.Duration
	oidc            *oidcVerifier

	startMu          sync.Mutex
	started          bool
	publicServer     *http.Server
	internalServer   *http.Server
	publicListener   net.Listener
	internalListener net.Listener
}

// New validates cfg, applies opts and builds a Server with the default
// middleware stack, health endpoints and Prometheus metrics. Routes are not
// served until Start or Run is called; mount service routes on Server.Echo
// before starting.
func New(cfg Config, opts ...Option) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("servicekit: invalid config: %w", err)
	}
	cfg.LogLevel = strings.ToLower(strings.TrimSpace(cfg.LogLevel))

	options := defaultServerOptions()
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&options); err != nil {
			return nil, fmt.Errorf("servicekit: %w", err)
		}
	}

	trustedProxies, err := ParseCIDRs(cfg.TrustedProxyCIDRs)
	if err != nil {
		return nil, fmt.Errorf("servicekit: invalid TrustedProxyCIDRs: %w", err)
	}

	var cloudflareCIDRs []*net.IPNet
	if options.cloudflareOnly {
		cloudflareCIDRs, err = ParseCloudflareCIDRs(options.cloudflareCIDRs)
		if err != nil {
			return nil, fmt.Errorf("servicekit: %w", err)
		}
	}

	logger := options.logger
	if logger == nil {
		logger = newJSONLogger(cfg, options.logWriter)
	}

	s := &Server{
		cfg:                cfg,
		opts:               options,
		logger:             logger,
		trustedProxies:     trustedProxies,
		cloudflareCIDRs:    cloudflareCIDRs,
		readinessChecks:    options.readinessChecks,
		readinessTimeout:   options.readinessTimeout,
		routeClassResolver: options.routeClassResolver,
		now:                options.now,
		shutdownTimeout:    options.shutdownTimeout,
	}
	if cfg.OIDCEnabled() {
		s.oidc = newOIDCVerifier(cfg, s.now, s.logger)
	}

	if options.metrics {
		registry := options.metricsRegistry
		if registry == nil {
			registry = prometheus.NewRegistry()
		}
		s.registry = registry
		if err := s.setupMetrics(registry, options.extraCollectors); err != nil {
			return nil, fmt.Errorf("servicekit: metrics: %w", err)
		}
	}

	s.Echo = echo.New()
	s.Echo.Logger = logger
	s.Echo.IPExtractor = func(r *http.Request) string {
		return ResolveClientIP(r, s.trustedProxies)
	}
	s.configureEcho(s.Echo, true)

	if cfg.InternalAddr != "" {
		s.Internal = echo.New()
		s.Internal.Logger = logger
		s.configureEcho(s.Internal, false)
		if s.metricsHandler != nil {
			s.Internal.GET("/metrics", echo.WrapHandler(s.metricsHandler))
		}
	}

	return s, nil
}

// configureEcho installs the shared middleware stack and error handler on an
// Echo instance. The public instance gets the full request pipeline; the
// internal instance gets request IDs, logging and panic recovery only.
func (s *Server) configureEcho(e *echo.Echo, public bool) {
	e.HTTPErrorHandler = func(c *echo.Context, err error) {
		WriteError(c, err)
	}

	chain := []echo.MiddlewareFunc{
		s.contextMiddleware,
		RequestIDMiddleware(),
	}
	if public {
		chain = append(chain, RealIPMiddleware(s.trustedProxies))
	}
	if s.metrics != nil && public {
		// Metrics sit outside the access log so they observe the final status
		// written by the access log's error handling.
		chain = append(chain, s.metricsMiddleware)
	}
	if s.opts.accessLog {
		chain = append(chain, s.accessLogMiddleware)
	}
	chain = append(chain, middleware.Recover())

	if public {
		if s.opts.securityHeaders {
			securityCfg := DefaultSecurityHeadersConfig()
			if s.opts.cors {
				securityCfg.CrossOriginResourcePolicy = "cross-origin"
			}
			chain = append(chain, SecurityHeadersWithConfig(securityCfg))
		}
		if s.opts.cors {
			corsCfg := DefaultCORSConfig()
			if s.opts.corsConfig != nil {
				corsCfg = *s.opts.corsConfig
			}
			chain = append(chain, CORSWithConfig(corsCfg))
		}
		if s.opts.cloudflareOnly {
			chain = append(chain, cloudflareOnlyMiddleware(s.cloudflareCIDRs))
		}
		if s.opts.timeoutMiddleware {
			chain = append(chain, TimeoutMiddleware(s.cfg.RequestTimeout))
		}
		chain = append(chain, middleware.BodyLimit(s.cfg.MaxBodyBytes))
	}
	e.Use(chain...)

	if public && s.opts.healthRoutes {
		e.GET("/healthz", s.handleHealth)
		e.GET("/readyz", s.handleReady)
	}
}

// Handler returns the public HTTP handler (the Echo instance), suitable for
// httptest or embedding in another server.
func (s *Server) Handler() http.Handler {
	return s.Echo
}

// InternalHandler returns the internal HTTP handler serving /metrics, or nil
// when the internal listener is disabled.
func (s *Server) InternalHandler() http.Handler {
	if s.Internal == nil {
		return nil
	}
	return s.Internal
}

// Config returns a copy of the configuration the server was created with.
func (s *Server) Config() Config {
	return s.cfg
}

// Logger returns the structured logger used by the server.
func (s *Server) Logger() *slog.Logger {
	return s.logger
}

// Start binds the public listener and, when configured, the internal /metrics
// listener, then serves until ctx is canceled or a listener fails. On
// cancellation both servers are drained gracefully within the shutdown
// timeout; a clean shutdown returns nil. Start returns an error if called more
// than once.
//
// Use Run when the process should also react to SIGINT and SIGTERM.
func (s *Server) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.startMu.Lock()
	if s.started {
		s.startMu.Unlock()
		return errors.New("servicekit: server already started")
	}
	needInternal := s.Internal != nil

	var publicLn, internalLn net.Listener
	if s.opts.listeners != nil {
		publicLn = s.opts.listeners.public
		if publicLn == nil {
			s.startMu.Unlock()
			return errors.New("servicekit: public listener is required")
		}
		if needInternal {
			internalLn = s.opts.listeners.internal
			if internalLn == nil {
				s.startMu.Unlock()
				return errors.New("servicekit: internal listener is required")
			}
		}
	} else {
		var err error
		publicLn, err = net.Listen("tcp", s.cfg.HTTPAddr)
		if err != nil {
			s.startMu.Unlock()
			return fmt.Errorf("servicekit: listen %s: %w", s.cfg.HTTPAddr, err)
		}
		if needInternal {
			internalLn, err = net.Listen("tcp", s.cfg.InternalAddr)
			if err != nil {
				_ = publicLn.Close()
				s.startMu.Unlock()
				return fmt.Errorf("servicekit: listen internal %s: %w", s.cfg.InternalAddr, err)
			}
		}
	}

	publicSrv := &http.Server{
		Handler:           s.Echo,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	var internalSrv *http.Server
	if needInternal {
		internalSrv = &http.Server{
			Handler:           s.Internal,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}
	s.publicServer = publicSrv
	s.publicListener = publicLn
	s.internalServer = internalSrv
	s.internalListener = internalLn
	s.started = true
	s.startMu.Unlock()

	// Each serve goroutine reports nil after a clean shutdown (or an external
	// Shutdown call) and a wrapped error if Serve fails unexpectedly.
	resultCh := make(chan error, 2)
	serveCount := 1
	go func() {
		err := publicSrv.Serve(publicLn)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		} else if err != nil {
			err = fmt.Errorf("servicekit: public server: %w", err)
		}
		resultCh <- err
	}()
	if internalSrv != nil {
		serveCount++
		go func() {
			err := internalSrv.Serve(internalLn)
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			} else if err != nil {
				err = fmt.Errorf("servicekit: internal server: %w", err)
			}
			resultCh <- err
		}()
	}

	var runErr error
	remaining := serveCount
	select {
	case <-ctx.Done():
	case err := <-resultCh:
		remaining--
		runErr = err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	if err := s.Shutdown(shutdownCtx); err != nil {
		// Force-close any connections that did not drain in time.
		_ = publicSrv.Close()
		if internalSrv != nil {
			_ = internalSrv.Close()
		}
		if runErr == nil {
			runErr = fmt.Errorf("servicekit: shutdown: %w", err)
		}
	}
	for i := 0; i < remaining; i++ {
		if err := <-resultCh; err != nil && runErr == nil {
			runErr = err
		}
	}
	return runErr
}

// Run is like Start but also cancels the server on SIGINT or SIGTERM, draining
// in-flight requests gracefully.
func (s *Server) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return s.Start(sigCtx)
}

// Shutdown gracefully stops the public and internal HTTP servers, waiting for
// in-flight requests to finish until ctx expires. It is safe to call before
// Start or more than once.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.startMu.Lock()
	publicSrv := s.publicServer
	internalSrv := s.internalServer
	s.startMu.Unlock()

	var (
		wg                sync.WaitGroup
		publicErr, intErr error
	)
	if publicSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			publicErr = publicSrv.Shutdown(ctx)
		}()
	}
	if internalSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			intErr = internalSrv.Shutdown(ctx)
		}()
	}
	wg.Wait()
	return errors.Join(publicErr, intErr)
}

// PublicAddr returns the bound public listener address, or nil before Start.
func (s *Server) PublicAddr() net.Addr {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.publicListener == nil {
		return nil
	}
	return s.publicListener.Addr()
}

// InternalAddr returns the bound internal listener address, or nil when the
// internal listener is disabled or the server has not started.
func (s *Server) InternalAddr() net.Addr {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.internalListener == nil {
		return nil
	}
	return s.internalListener.Addr()
}
