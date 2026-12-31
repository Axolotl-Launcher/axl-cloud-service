// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package catalog is the read-only client for the updates service internal
// artifact catalog API. It caches the catalog snapshot for a short TTL and
// falls back to the last snapshot within a bounded stale window when the
// upstream is unavailable.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client defaults.
const (
	DefaultTimeout    = 2 * time.Second
	DefaultStaleGrace = 5 * time.Minute
	maxResponseBytes  = 8 << 20
	maxSingleEntries  = 1024
)

// Sentinel errors returned by Catalog implementations.
var (
	// ErrArtifactNotFound reports that the updates catalog does not contain
	// the requested artifact (an explicit 404 from upstream or absence from a
	// fresh snapshot).
	ErrArtifactNotFound = errors.New("artifact not found")
	// ErrUnavailable reports that the catalog could not be loaded from
	// upstream and no cached snapshot was usable.
	ErrUnavailable = errors.New("artifact catalog unavailable")
)

// Artifact is the mirror-facing view of an updates artifact returned by the
// internal artifact API.
type Artifact struct {
	ID              string     `json:"id"`
	Version         string     `json:"version"`
	Filename        string     `json:"filename"`
	SizeBytes       int64      `json:"size_bytes"`
	SHA256          string     `json:"sha256"`
	Signature       *string    `json:"signature,omitempty"`
	Platform        string     `json:"platform"`
	TargetPlatforms []string   `json:"target_platforms,omitempty"`
	Arch            string     `json:"arch"`
	PackageKind     string     `json:"package_kind"`
	Kind            string     `json:"kind"`
	Roles           []string   `json:"roles,omitempty"`
	Ready           bool       `json:"ready"`
	Revoked         bool       `json:"revoked"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	URLOrigin       string     `json:"url_origin"`
	URLGitHub       *string    `json:"url_github"`
}

// Catalog is the artifact metadata source consumed by the mirrors service.
type Catalog interface {
	ListArtifacts(ctx context.Context) ([]Artifact, error)
	GetArtifact(ctx context.Context, id string) (Artifact, error)
}

// ClientOptions configures the HTTP catalog client.
type ClientOptions struct {
	BaseURL      string
	ServiceToken string
	CacheTTL     time.Duration
	StaleGrace   time.Duration
	Timeout      time.Duration
	Now          func() time.Time
	HTTPClient   *http.Client
	UserAgent    string
}

type singleEntry struct {
	artifact Artifact
	at       time.Time
}

type listFlight struct {
	done chan struct{}
	res  []Artifact
	err  error
}

func (f *listFlight) wait(ctx context.Context) ([]Artifact, error) {
	select {
	case <-f.done:
		return cloneArtifacts(f.res), f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type getFlight struct {
	done chan struct{}
	res  Artifact
	err  error
}

func (f *getFlight) wait(ctx context.Context) (Artifact, error) {
	select {
	case <-f.done:
		return f.res, f.err
	case <-ctx.Done():
		return Artifact{}, ctx.Err()
	}
}

// HTTPClient fetches artifact metadata from the updates internal API with a
// TTL cache, per-key single-flight de-duplication and bounded stale fallback.
type HTTPClient struct {
	baseURL    string
	token      string
	ttl        time.Duration
	staleGrace time.Duration
	timeout    time.Duration
	now        func() time.Time
	http       *http.Client
	userAgent  string

	mu         sync.Mutex
	snapshot   []Artifact
	index      map[string]Artifact
	snapshotAt time.Time
	listFlight *listFlight
	single     map[string]singleEntry
	getFlights map[string]*getFlight
}

var _ Catalog = (*HTTPClient)(nil)

// NewHTTPClient validates opts and builds a cached catalog client.
func NewHTTPClient(opts ClientOptions) (*HTTPClient, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return nil, errors.New("catalog base URL is required")
	}
	u, err := url.Parse(base)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("catalog base URL %q must be an absolute http(s) URL", opts.BaseURL)
	}
	if opts.CacheTTL <= 0 {
		return nil, errors.New("catalog cache TTL must be positive")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	staleGrace := opts.StaleGrace
	if staleGrace <= 0 {
		staleGrace = DefaultStaleGrace
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	return &HTTPClient{
		baseURL:    base,
		token:      strings.TrimSpace(opts.ServiceToken),
		ttl:        opts.CacheTTL,
		staleGrace: staleGrace,
		timeout:    timeout,
		now:        now,
		http:       httpClient,
		userAgent:  strings.TrimSpace(opts.UserAgent),
		single:     map[string]singleEntry{},
		getFlights: map[string]*getFlight{},
	}, nil
}

// ListArtifacts returns the artifact catalog snapshot. A fresh cached snapshot
// is served without contacting upstream. Concurrent refreshes are coalesced.
// When upstream fails, the last snapshot is returned if it is still within the
// stale grace window; otherwise ErrUnavailable is returned.
func (c *HTTPClient) ListArtifacts(ctx context.Context) ([]Artifact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	if c.snapshot != nil && c.now().Sub(c.snapshotAt) < c.ttl {
		res := cloneArtifacts(c.snapshot)
		c.mu.Unlock()
		return res, nil
	}
	if f := c.listFlight; f != nil {
		c.mu.Unlock()
		return f.wait(ctx)
	}
	f := &listFlight{done: make(chan struct{})}
	c.listFlight = f
	staleSnap := c.snapshot
	staleAt := c.snapshotAt
	c.mu.Unlock()

	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	list, err := c.fetchList(fetchCtx)
	cancel()

	c.mu.Lock()
	var result []Artifact
	var resultErr error
	switch {
	case err == nil:
		c.snapshot = list
		c.snapshotAt = c.now()
		c.index = indexArtifacts(list)
		result = cloneArtifacts(list)
	case staleSnap != nil && c.now().Sub(staleAt) <= c.staleGrace:
		result = cloneArtifacts(staleSnap)
	default:
		resultErr = fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	f.res = result
	f.err = resultErr
	c.listFlight = nil
	close(f.done)
	c.mu.Unlock()
	return result, resultErr
}

// GetArtifact returns one artifact by id. A fresh full snapshot answers the
// lookup without an upstream call; otherwise the single-artifact endpoint is
// queried. Explicit upstream 404 responses yield ErrArtifactNotFound, while
// transport or 5xx failures fall back to a cached copy within the stale grace
// window or yield ErrUnavailable.
func (c *HTTPClient) GetArtifact(ctx context.Context, id string) (Artifact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(id) == "" {
		return Artifact{}, ErrArtifactNotFound
	}
	c.mu.Lock()
	now := c.now()
	if c.snapshot != nil && now.Sub(c.snapshotAt) < c.ttl {
		a, ok := c.index[id]
		c.mu.Unlock()
		if !ok {
			return Artifact{}, ErrArtifactNotFound
		}
		return a, nil
	}
	if entry, ok := c.single[id]; ok && now.Sub(entry.at) < c.ttl {
		c.mu.Unlock()
		return entry.artifact, nil
	}
	if f := c.getFlights[id]; f != nil {
		c.mu.Unlock()
		return f.wait(ctx)
	}
	f := &getFlight{done: make(chan struct{})}
	c.getFlights[id] = f
	staleSnap := c.snapshot
	staleAt := c.snapshotAt
	staleSingle, hasStaleSingle := c.single[id]
	c.mu.Unlock()

	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	artifact, err := c.fetchArtifact(fetchCtx, id)
	cancel()

	c.mu.Lock()
	var result Artifact
	var resultErr error
	switch {
	case err == nil:
		c.storeSingleLocked(id, artifact, c.now())
		result = artifact
	case errors.Is(err, ErrArtifactNotFound):
		resultErr = ErrArtifactNotFound
	case hasStaleSingle && c.now().Sub(staleSingle.at) <= c.staleGrace:
		result = staleSingle.artifact
	case staleSnap != nil && c.now().Sub(staleAt) <= c.staleGrace && c.index != nil:
		if a, ok := c.index[id]; ok {
			result = a
		} else {
			resultErr = fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	default:
		resultErr = fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	f.res = result
	f.err = resultErr
	delete(c.getFlights, id)
	close(f.done)
	c.mu.Unlock()
	return result, resultErr
}

func (c *HTTPClient) storeSingleLocked(id string, a Artifact, at time.Time) {
	if len(c.single) >= maxSingleEntries {
		for k, v := range c.single {
			if at.Sub(v.at) > c.staleGrace {
				delete(c.single, k)
			}
		}
	}
	c.single[id] = singleEntry{artifact: a, at: at}
}

func (c *HTTPClient) fetchList(ctx context.Context) ([]Artifact, error) {
	body, status, err := c.doGET(ctx, "/internal/artifacts")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("upstream returned status %d", status)
	}
	var payload struct {
		Artifacts []Artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode artifact catalog: %w", err)
	}
	if payload.Artifacts == nil {
		payload.Artifacts = []Artifact{}
	}
	return payload.Artifacts, nil
}

func (c *HTTPClient) fetchArtifact(ctx context.Context, id string) (Artifact, error) {
	body, status, err := c.doGET(ctx, "/internal/artifacts/"+url.PathEscape(id))
	if err != nil {
		return Artifact{}, err
	}
	if status == http.StatusNotFound {
		return Artifact{}, ErrArtifactNotFound
	}
	if status != http.StatusOK {
		return Artifact{}, fmt.Errorf("upstream returned status %d", status)
	}
	var payload struct {
		Artifact Artifact `json:"artifact"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Artifact{}, fmt.Errorf("decode artifact: %w", err)
	}
	if payload.Artifact.ID == "" {
		payload.Artifact.ID = id
	}
	return payload.Artifact, nil
}

func (c *HTTPClient) doGET(ctx context.Context, path string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read upstream response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, resp.StatusCode, errors.New("upstream response exceeds size limit")
	}
	return body, resp.StatusCode, nil
}

func indexArtifacts(list []Artifact) map[string]Artifact {
	idx := make(map[string]Artifact, len(list))
	for _, a := range list {
		idx[a.ID] = a
	}
	return idx
}

func cloneArtifacts(list []Artifact) []Artifact {
	if list == nil {
		return nil
	}
	out := make([]Artifact, len(list))
	for i, a := range list {
		if a.Signature != nil {
			sig := *a.Signature
			a.Signature = &sig
		}
		if a.PublishedAt != nil {
			t := *a.PublishedAt
			a.PublishedAt = &t
		}
		if a.URLGitHub != nil {
			gh := *a.URLGitHub
			a.URLGitHub = &gh
		}
		if a.TargetPlatforms != nil {
			a.TargetPlatforms = append([]string{}, a.TargetPlatforms...)
		}
		if a.Roles != nil {
			a.Roles = append([]string{}, a.Roles...)
		}
		out[i] = a
	}
	return out
}
