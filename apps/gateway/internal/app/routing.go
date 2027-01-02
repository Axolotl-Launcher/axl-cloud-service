// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/gateway/internal/routes"
)

// Prometheus metric names exposed by the routing manager.
const (
	MetricRoutingRevision = "gateway_routing_revision"
	MetricRoutingReloads  = "gateway_routing_reloads_total"
)

var profileNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// RoutingClassStatus describes how one route class currently resolves.
type RoutingClassStatus struct {
	Upstream string `json:"upstream"`
	Profile  string `json:"profile"`
	URL      string `json:"url"`
}

// RoutingStatus is the JSON status returned by GET /internal/routing.
type RoutingStatus struct {
	Enabled   bool                          `json:"enabled"`
	Source    string                        `json:"source"`
	Revision  int64                         `json:"revision"`
	LoadedAt  string                        `json:"loaded_at"`
	LastError string                        `json:"last_error"`
	Classes   map[string]RoutingClassStatus `json:"classes"`
}

type optionalRoutingRevision struct {
	set   bool
	value int64
}

func (r *optionalRoutingRevision) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		return errors.New("revision must be an integer >= 0")
	}
	var v int64
	if err := json.Unmarshal(data, &v); err != nil {
		return errors.New("revision must be an integer >= 0")
	}
	if v < 0 {
		return errors.New("revision must be >= 0")
	}
	r.set = true
	r.value = v
	return nil
}

type routingFileSpec struct {
	Revision optionalRoutingRevision      `json:"revision"`
	Profiles map[string]map[string]string `json:"profiles"`
	Classes  map[string]string            `json:"classes"`
}

type routingProfileTarget struct {
	rawURL string
	target *url.URL
}

type routingClassResolution struct {
	upstream routes.Upstream
	profile  string
	rawURL   string
	target   *url.URL
}

type validatedRoutingConfig struct {
	revision int64
	profiles map[routes.Upstream]map[string]routingProfileTarget
	classes  map[routes.RouteClass]routingClassResolution
}

type proxyKey struct {
	assets bool
	url    string
}

type routingClassTarget struct {
	upstream routes.Upstream
	profile  string
	rawURL   string
	target   *url.URL
	entry    *proxyEntry
}

type routingSnapshot struct {
	revision int64
	loadedAt time.Time
	classes  map[routes.RouteClass]routingClassTarget
	proxies  map[proxyKey]*proxyEntry
}

const (
	routingPollNone uint8 = iota
	routingPollValid
	routingPollInvalid
	routingPollReadError
)

type routingMetrics struct {
	revision prometheus.Gauge
	reloads  *prometheus.CounterVec
}

func newRoutingMetrics() *routingMetrics {
	m := &routingMetrics{
		revision: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: MetricRoutingRevision,
			Help: "Currently loaded gateway routing configuration revision.",
		}),
		reloads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: MetricRoutingReloads,
			Help: "Total routing file load attempts by result.",
		}, []string{"result"}),
	}
	// Materialize both label values so zero counters are exposed before the
	// first reload happens.
	m.reloads.WithLabelValues("success")
	m.reloads.WithLabelValues("error")
	return m
}

func (m *routingMetrics) Describe(ch chan<- *prometheus.Desc) {
	m.revision.Describe(ch)
	m.reloads.Describe(ch)
}

func (m *routingMetrics) Collect(ch chan<- prometheus.Metric) {
	m.revision.Collect(ch)
	m.reloads.Collect(ch)
}

// RoutingCollector returns the Prometheus collector for routing metrics. It
// may be registered with the servicekit metrics registry.
func (a *App) RoutingCollector() prometheus.Collector {
	if a == nil {
		return nil
	}
	return a.routingMetrics
}

// RoutingStatus returns the current routing file status and class resolution.
func (a *App) RoutingStatus() RoutingStatus {
	status := RoutingStatus{
		Classes: make(map[string]RoutingClassStatus),
	}
	if a == nil {
		return status
	}
	status.Enabled = a.routingEnabled
	if a.routingEnabled {
		status.Source = a.routingPath
	}

	a.routingMu.RLock()
	snapshot := a.routingSnapshot
	lastError := a.routingLastError
	a.routingMu.RUnlock()
	status.LastError = lastError

	if snapshot != nil {
		status.Revision = snapshot.revision
		if !snapshot.loadedAt.IsZero() {
			status.LoadedAt = snapshot.loadedAt.UTC().Format(time.RFC3339Nano)
		}
		for class, target := range snapshot.classes {
			status.Classes[string(class)] = RoutingClassStatus{
				Upstream: string(target.upstream),
				Profile:  target.profile,
				URL:      target.rawURL,
			}
		}
		return status
	}

	// Routing disabled or file not loaded yet: report the environment upstream
	// fallback so operators can see what is actually serving traffic.
	for _, class := range routes.AllClasses() {
		upstream, _ := routes.ClassUpstream(class)
		status.Classes[string(class)] = RoutingClassStatus{
			Upstream: string(upstream),
			URL:      a.cfg.Upstreams.URL(upstream),
		}
	}
	return status
}

func (a *App) initRouting() error {
	a.routingMetrics = newRoutingMetrics()
	if a.cfg.RoutingFile == "" {
		return nil
	}
	a.routingEnabled = true
	a.routingPath = a.cfg.RoutingFile
	a.routingPollInterval = a.cfg.RoutingPollInterval

	data, err := os.ReadFile(a.routingPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && a.cfg.ReadSlot == "" {
			a.logger.Warn("gateway: routing file not found at startup; using environment upstreams until it appears",
				"path", a.routingPath, "error", err)
			a.routingPollMu.Lock()
			a.routingPollKind = routingPollReadError
			a.routingPollErr = err.Error()
			a.routingPollMu.Unlock()
			a.setRoutingError(err.Error())
			a.startRoutingPoller()
			return nil
		}
		return fmt.Errorf("gateway: read routing file %s: %w", a.routingPath, err)
	}

	spec, err := parseRoutingConfig(data)
	if err != nil {
		return fmt.Errorf("gateway: routing file %s: %w", a.routingPath, err)
	}
	snapshot, err := a.buildRoutingSnapshot(spec, nil)
	if err != nil {
		return fmt.Errorf("gateway: routing file %s: %w", a.routingPath, err)
	}
	hash := sha256.Sum256(data)
	a.installRoutingSnapshot(snapshot)
	a.routingMetrics.reloads.WithLabelValues("success").Inc()
	a.routingPollMu.Lock()
	a.routingPollKind = routingPollValid
	a.routingPollHash = hash
	a.routingPollErr = ""
	a.routingPollMu.Unlock()
	a.logger.Info("gateway: routing file loaded", "path", a.routingPath, "revision", snapshot.revision)
	a.startRoutingPoller()
	return nil
}

func (a *App) startRoutingPoller() {
	ctx, cancel := context.WithCancel(context.Background())
	a.routingCancel = cancel
	a.routingDone = make(chan struct{})
	go func() {
		defer close(a.routingDone)
		ticker := time.NewTicker(a.routingPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.checkRoutingFile()
			}
		}
	}()
}

func (a *App) stopRoutingPoller() {
	if a.routingCancel == nil {
		return
	}
	cancel := a.routingCancel
	done := a.routingDone
	a.routingCancel = nil
	cancel()
	if done != nil {
		<-done
	}
}

func (a *App) setRoutingError(message string) {
	a.routingMu.Lock()
	a.routingLastError = message
	a.routingMu.Unlock()
}

func (a *App) installRoutingSnapshot(snapshot *routingSnapshot) {
	a.routingMu.Lock()
	a.routingSnapshot = snapshot
	a.routingLastError = ""
	a.routingMu.Unlock()
	if a.routingMetrics != nil && snapshot != nil {
		a.routingMetrics.revision.Set(float64(snapshot.revision))
	}
}

func (a *App) currentRoutingSnapshot() *routingSnapshot {
	a.routingMu.RLock()
	defer a.routingMu.RUnlock()
	return a.routingSnapshot
}

// checkRoutingFile reads the routing file once under the poll lock. It is
// called by the poller goroutine and directly by tests.
func (a *App) checkRoutingFile() {
	a.routingPollMu.Lock()
	defer a.routingPollMu.Unlock()

	data, err := os.ReadFile(a.routingPath)
	if err != nil {
		errKey := err.Error()
		if a.routingPollKind == routingPollReadError && a.routingPollErr == errKey {
			return
		}
		a.routingPollKind = routingPollReadError
		a.routingPollErr = errKey
		a.routingPollHash = [32]byte{}
		a.setRoutingError(errKey)
		if a.routingMetrics != nil {
			a.routingMetrics.reloads.WithLabelValues("error").Inc()
		}
		a.logger.Error("gateway: routing file reload failed; keeping last good configuration",
			"path", a.routingPath, "error", err)
		return
	}

	hash := sha256.Sum256(data)
	if (a.routingPollKind == routingPollValid || a.routingPollKind == routingPollInvalid) && a.routingPollHash == hash {
		return
	}

	spec, err := parseRoutingConfig(data)
	if err != nil {
		a.onRoutingReloadError(hash, err)
		return
	}
	old := a.currentRoutingSnapshot()
	snapshot, err := a.buildRoutingSnapshot(spec, old)
	if err != nil {
		a.onRoutingReloadError(hash, err)
		return
	}

	a.installRoutingSnapshot(snapshot)
	a.closeRemovedProxies(old, snapshot)
	a.routingPollKind = routingPollValid
	a.routingPollHash = hash
	a.routingPollErr = ""
	if a.routingMetrics != nil {
		a.routingMetrics.reloads.WithLabelValues("success").Inc()
	}
	oldRevision := int64(0)
	if old != nil {
		oldRevision = old.revision
	}
	a.logger.Info("gateway: routing file reloaded",
		"path", a.routingPath, "old_revision", oldRevision, "new_revision", snapshot.revision)
}

func (a *App) onRoutingReloadError(hash [32]byte, err error) {
	a.routingPollKind = routingPollInvalid
	a.routingPollHash = hash
	a.routingPollErr = ""
	a.setRoutingError(err.Error())
	if a.routingMetrics != nil {
		a.routingMetrics.reloads.WithLabelValues("error").Inc()
	}
	oldRevision := int64(0)
	if old := a.currentRoutingSnapshot(); old != nil {
		oldRevision = old.revision
	}
	a.logger.Error("gateway: routing file reload failed; keeping last good configuration",
		"path", a.routingPath, "revision", oldRevision, "error", err)
}

func usesAssetsTransport(class routes.RouteClass) bool {
	return class == routes.ClassAssetsDownload || class == routes.ClassDownloadsPublic
}

// Only the canonical new targets are local to the slot. Explicit routing
// changes and control-plane traffic retain their configured upstreams.
func (a *App) readSlotTarget(class routes.RouteClass, resolution routingClassResolution) routingClassResolution {
	if a.cfg.ReadSlot == "" || resolution.profile != "new" {
		return resolution
	}
	switch class {
	case routes.ClassAdminUI, routes.ClassAnnouncementsPublic, routes.ClassUpdatesPublic,
		routes.ClassAssetsDownload, routes.ClassDownloadsPublic, routes.ClassSecurityPublic, routes.ClassNewsPublic:
	default:
		return resolution
	}
	target := *resolution.target
	if target.Scheme != "http" || target.Hostname() != string(resolution.upstream) || target.Path != "" {
		return resolution
	}
	target.Host = a.cfg.ReadSlot + "-" + target.Host
	resolution.target = &target
	resolution.rawURL = target.String()
	return resolution
}

func (a *App) buildRoutingSnapshot(spec *validatedRoutingConfig, old *routingSnapshot) (*routingSnapshot, error) {
	snapshot := &routingSnapshot{
		revision: spec.revision,
		loadedAt: time.Now().UTC(),
		classes:  make(map[routes.RouteClass]routingClassTarget, len(spec.classes)),
		proxies:  make(map[proxyKey]*proxyEntry),
	}
	for _, class := range routes.AllClasses() {
		resolution, ok := spec.classes[class]
		if !ok {
			return nil, fmt.Errorf("routing: class %s has no resolution", class)
		}
		resolution = a.readSlotTarget(class, resolution)
		key := proxyKey{assets: usesAssetsTransport(class), url: resolution.rawURL}
		entry := snapshot.proxies[key]
		if entry == nil && old != nil {
			entry = old.proxies[key]
		}
		if entry == nil {
			timeout := a.cfg.Proxy.ResponseHeaderTimeout
			if key.assets {
				timeout = a.cfg.Proxy.AssetsResponseHeaderTimeout
			}
			transport := newUpstreamTransport(a.cfg.Proxy, timeout)
			entry = &proxyEntry{
				target:    resolution.target,
				transport: transport,
				proxy: &httputil.ReverseProxy{
					Rewrite:        a.rewriteProxyRequest(resolution.target),
					ModifyResponse: modifyProxyResponse,
					ErrorHandler:   a.handleProxyError,
					Transport:      transport,
					ErrorLog:       slog.NewLogLogger(a.logger.Handler(), slog.LevelWarn),
				},
			}
		}
		snapshot.proxies[key] = entry
		snapshot.classes[class] = routingClassTarget{
			upstream: resolution.upstream,
			profile:  resolution.profile,
			rawURL:   resolution.rawURL,
			target:   resolution.target,
			entry:    entry,
		}
	}
	return snapshot, nil
}

func (a *App) closeRemovedProxies(old, current *routingSnapshot) {
	if old == nil {
		return
	}
	for key, entry := range old.proxies {
		if entry == nil {
			continue
		}
		if current != nil && current.proxies[key] == entry {
			continue
		}
		if entry.transport != nil {
			entry.transport.CloseIdleConnections()
		}
	}
}

func (a *App) resolveProxy(result routes.Result) *proxyEntry {
	if a.routingEnabled {
		a.routingMu.RLock()
		snapshot := a.routingSnapshot
		a.routingMu.RUnlock()
		if snapshot != nil {
			target, ok := snapshot.classes[result.Class]
			if !ok {
				return nil
			}
			return target.entry
		}
	}
	return a.proxies[result.Upstream]
}

func (a *App) closeRoutingIdleConnections() {
	snapshot := a.currentRoutingSnapshot()
	if snapshot == nil {
		return
	}
	seen := make(map[*proxyEntry]struct{}, len(snapshot.proxies))
	for _, entry := range snapshot.proxies {
		if entry == nil || entry.transport == nil {
			continue
		}
		if _, ok := seen[entry]; ok {
			continue
		}
		seen[entry] = struct{}{}
		entry.transport.CloseIdleConnections()
	}
}

// parseRoutingConfig strictly parses and validates a routing file document.
func parseRoutingConfig(data []byte) (*validatedRoutingConfig, error) {
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var spec routingFileSpec
	if err := dec.Decode(&spec); err != nil {
		return nil, fmt.Errorf("invalid routing JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("invalid routing JSON: unexpected trailing data")
		}
		return nil, fmt.Errorf("invalid routing JSON: %w", err)
	}
	revision := int64(0)
	if spec.Revision.set {
		revision = spec.Revision.value
	}
	if spec.Profiles == nil {
		return nil, errors.New("routing profiles object is required")
	}

	profiles := make(map[routes.Upstream]map[string]routingProfileTarget, len(spec.Profiles))
	for upstreamName, entries := range spec.Profiles {
		upstream := routes.Upstream(upstreamName)
		if !routes.IsUpstream(upstream) {
			return nil, fmt.Errorf("profiles: unknown upstream %q", upstreamName)
		}
		if entries == nil {
			return nil, fmt.Errorf("profiles.%s must be an object", upstreamName)
		}
		parsed := make(map[string]routingProfileTarget, len(entries))
		for profile, rawURL := range entries {
			if !profileNamePattern.MatchString(profile) {
				return nil, fmt.Errorf("profiles.%s: invalid profile name %q", upstreamName, profile)
			}
			target, err := parseRoutingURL(rawURL)
			if err != nil {
				return nil, fmt.Errorf("profiles.%s.%s: %w", upstreamName, profile, err)
			}
			parsed[profile] = routingProfileTarget{rawURL: rawURL, target: target}
		}
		profiles[upstream] = parsed
	}

	explicit := make(map[routes.RouteClass]string, len(spec.Classes))
	for className, profile := range spec.Classes {
		class := routes.RouteClass(className)
		upstream, ok := routes.ClassUpstream(class)
		if !ok {
			return nil, fmt.Errorf("classes: unknown route class %q", className)
		}
		if !profileNamePattern.MatchString(profile) {
			return nil, fmt.Errorf("classes.%s: invalid profile name %q", className, profile)
		}
		if _, exists := profiles[upstream][profile]; !exists {
			return nil, fmt.Errorf("classes.%s: profile %q is not defined for upstream %s", className, profile, upstream)
		}
		explicit[class] = profile
	}

	classes := make(map[routes.RouteClass]routingClassResolution, len(routes.AllClasses()))
	for _, class := range routes.AllClasses() {
		upstream, _ := routes.ClassUpstream(class)
		profile, ok := explicit[class]
		if !ok {
			profile = "new"
		}
		target, exists := profiles[upstream][profile]
		if !exists {
			return nil, fmt.Errorf("classes.%s: profile %q is not defined for upstream %s", class, profile, upstream)
		}
		classes[class] = routingClassResolution{
			upstream: upstream,
			profile:  profile,
			rawURL:   target.rawURL,
			target:   target.target,
		}
	}

	return &validatedRoutingConfig{
		revision: revision,
		profiles: profiles,
		classes:  classes,
	}, nil
}

func parseRoutingURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("URL must not be empty")
	}
	if strings.TrimSpace(raw) != raw {
		return nil, errors.New("URL must not have leading or trailing whitespace")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("URL is invalid")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("URL must use http or https")
	}
	if u.Opaque != "" || u.Host == "" {
		return nil, errors.New("URL must include a host")
	}
	if u.User != nil {
		return nil, errors.New("URL must not include credentials")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("URL must not include a query or fragment")
	}
	return u, nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := checkJSONValue(dec, "$"); err != nil {
		return fmt.Errorf("invalid routing JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return errors.New("invalid routing JSON: unexpected trailing data")
		}
		return fmt.Errorf("invalid routing JSON: %w", err)
	}
	return nil
}

func checkJSONValue(dec *json.Decoder, path string) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("invalid object key at %s", path)
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate key %q at %s", key, path)
			}
			seen[key] = struct{}{}
			if err := checkJSONValue(dec, path+"."+key); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := checkJSONValue(dec, path+"[]"); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	}
	return nil
}
