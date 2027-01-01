// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP surface of the updates service: the /v1
// Project-Sundial update endpoints, the legacy Axolotl Launcher v1 endpoints,
// and the legacy and v1 administration APIs.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/publisher"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// DefaultPublicDistBaseURL is the default download origin. Artifact URLs are
// built as <base>/dist/<version>/<filename>; a base that already ends in
// "/dist" is used as-is to avoid a duplicated segment.
const DefaultPublicDistBaseURL = "https://dist.axlmc.org"

// DefaultGitHubRepo is the default repository used for GitHub download URLs.
const DefaultGitHubRepo = "Axolotl-Launcher/Axolotl"

// DefaultBetaTagPattern is the default prerelease tag pattern for beta.
const DefaultBetaTagPattern = `(?i)(^|[.-])beta([.-]|$)`

// DefaultCanaryTagPattern is the default prerelease tag pattern for canary.
const DefaultCanaryTagPattern = `(?i)(^|[.-])(canary|alpha|rc)([.-]|$)`

// DefaultWebhookMaxAge is the accepted clock skew for legacy webhook
// timestamps.
const DefaultWebhookMaxAge = 5 * time.Minute

// DefaultLatestCacheSeconds is the default legacy /latest CDN cache TTL.
const DefaultLatestCacheSeconds = 30

// Options configures the HTTP handler.
type Options struct {
	AdminToken string
	// Auth optionally supplies servicekit role-based admin authentication
	// (OIDC or static ADMIN_TOKEN fallback). When nil, AdminToken uses
	// servicekit.AdminAuth and OIDC is unavailable.
	Auth                    *servicekit.Server
	HelpURL                 string
	PublicDistBaseURL       string
	MirrorsPublicBaseURL    string
	LatestCacheSeconds      int
	LatestCDNHeaderCacheKey bool
	Now                     func() time.Time

	InternalServiceToken string
	AssetsClient         *assetsclient.Client
	AssetsInternalURL    string
	Worker               *publisher.Worker

	WebhookSecret       string
	LegacyWebhookSecret string
	WebhookMaxAge       time.Duration
	WebhookRepo         string
	GitHubRepo          string
	GitHubToken         string
	BetaTagPattern      string
	CanaryTagPattern    string
	ApprovedPrereleases []string
	HTTPClient          *http.Client
}

// Validate checks option values that cannot be compiled during Register.
func (o Options) Validate() error {
	beta := o.BetaTagPattern
	if beta == "" {
		beta = DefaultBetaTagPattern
	}
	canary := o.CanaryTagPattern
	if canary == "" {
		canary = DefaultCanaryTagPattern
	}
	if _, err := regexp.Compile(beta); err != nil {
		return fmt.Errorf("UPDATES_BETA_TAG_REGEX: %w", err)
	}
	if _, err := regexp.Compile(canary); err != nil {
		return fmt.Errorf("UPDATES_CANARY_TAG_REGEX: %w", err)
	}
	return nil
}

// Handler wires the store into Echo routes.
type Handler struct {
	store       store.Store
	opts        Options
	locks       *mutationLocks
	assets      *assetsclient.Client
	worker      *publisher.Worker
	ingest      ingestionConfig
	httpClient  *http.Client
	gitHubToken string
}

type mutationLocks struct {
	mu   sync.Mutex
	held map[string]bool
}

func newMutationLocks() *mutationLocks {
	return &mutationLocks{held: map[string]bool{}}
}

func (l *mutationLocks) tryLock(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[key] {
		return false
	}
	l.held[key] = true
	return true
}

func (l *mutationLocks) unlock(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, key)
}

// Register mounts every route of the updates service on e.
func Register(e *echo.Echo, st store.Store, opts Options) *Handler {
	if strings.TrimSpace(opts.PublicDistBaseURL) == "" {
		opts.PublicDistBaseURL = DefaultPublicDistBaseURL
	}
	opts.PublicDistBaseURL = strings.TrimRight(strings.TrimSpace(opts.PublicDistBaseURL), "/")
	opts.MirrorsPublicBaseURL = strings.TrimRight(strings.TrimSpace(opts.MirrorsPublicBaseURL), "/")
	if opts.LatestCacheSeconds < 0 {
		opts.LatestCacheSeconds = 0
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.WebhookMaxAge <= 0 {
		opts.WebhookMaxAge = DefaultWebhookMaxAge
	}
	if strings.TrimSpace(opts.GitHubRepo) == "" {
		opts.GitHubRepo = DefaultGitHubRepo
	}
	opts.GitHubRepo = strings.Trim(strings.TrimSpace(opts.GitHubRepo), "/")
	if strings.TrimSpace(opts.WebhookRepo) == "" {
		opts.WebhookRepo = DefaultGitHubRepo
	}
	opts.WebhookRepo = strings.Trim(strings.TrimSpace(opts.WebhookRepo), "/")
	if opts.WebhookSecret != "" && opts.LegacyWebhookSecret == "" {
		opts.LegacyWebhookSecret = opts.WebhookSecret
	}
	if opts.WebhookSecret == "" && opts.LegacyWebhookSecret != "" {
		opts.WebhookSecret = opts.LegacyWebhookSecret
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	assets := opts.AssetsClient
	if assets == nil {
		assets = assetsclient.New(opts.AssetsInternalURL, opts.InternalServiceToken, httpClient)
	}
	ingest := newIngestionConfig(opts.BetaTagPattern, opts.CanaryTagPattern)
	for _, approved := range opts.ApprovedPrereleases {
		if s := strings.TrimSpace(approved); s != "" {
			ingest.approved[s] = true
		}
	}
	h := &Handler{
		store:       st,
		opts:        opts,
		locks:       newMutationLocks(),
		assets:      assets,
		worker:      opts.Worker,
		ingest:      ingest,
		httpClient:  httpClient,
		gitHubToken: strings.TrimSpace(opts.GitHubToken),
	}

	// Legacy public routes (GET + HEAD).
	e.GET("/api/health", h.health)
	e.HEAD("/api/health", h.health)
	e.GET("/latest", h.legacyLatest, h.latestHeadersMiddleware)
	e.HEAD("/latest", h.legacyLatest, h.latestHeadersMiddleware)
	e.GET("/api/versions", h.legacyVersions)
	e.HEAD("/api/versions", h.legacyVersions)
	e.GET("/api/versions/:version", h.legacyVersion)
	e.HEAD("/api/versions/:version", h.legacyVersion)
	e.GET("/api/downloads/latest", h.legacyDownloadLatest, h.downloadHeaders)
	e.HEAD("/api/downloads/latest", h.legacyDownloadLatest, h.downloadHeaders)
	e.GET("/api/downloads/:version", h.legacyDownloadVersion, h.downloadHeaders)
	e.HEAD("/api/downloads/:version", h.legacyDownloadVersion, h.downloadHeaders)
	e.OPTIONS("/api/downloads/*", h.downloadOptions, h.downloadHeaders)

	// Legacy admin routes.
	e.POST("/api/admin/versions/:version/revoke", h.legacyRevoke, h.legacyAdminAuth)
	e.POST("/api/admin/versions/:version/restore", h.legacyRestore, h.legacyAdminAuth)
	e.PATCH("/api/admin/versions/:version/force-update", h.legacyForceUpdate, h.legacyAdminAuth)
	e.DELETE("/api/admin/versions/:version", h.legacyDelete, h.legacyAdminAuth)
	e.POST("/api/admin/versions/:version/cleanup", h.legacyCleanup, h.legacyAdminAuth)
	e.GET("/api/admin/audit-logs", h.legacyAuditLogs, h.legacyAdminAuth)
	e.HEAD("/api/admin/audit-logs", h.legacyAuditLogs, h.legacyAdminAuth)
	e.Any("/api/admin/stats", h.statsStub, h.legacyAdminAuth)
	e.Any("/api/admin/stats/*", h.statsStub, h.legacyAdminAuth)

	// Release webhooks.
	e.POST("/api/webhook/release", h.legacyWebhook)
	e.POST("/api/webhooks/github", h.githubWebhook)

	// Internal service endpoints (protected by INTERNAL_SERVICE_TOKEN; the
	// gateway blocks /internal/* publicly).
	serviceAuth := servicekit.ServiceAuth(h.opts.InternalServiceToken)
	e.POST("/internal/resolve", h.internalResolve, serviceAuth)
	e.GET("/internal/artifacts", h.internalArtifacts, serviceAuth)
	e.GET("/internal/artifacts/:id", h.internalArtifact, serviceAuth)

	// v1 public client routes.
	e.GET("/v1/updates/check", h.v1Check)
	e.POST("/v1/updates/recheck", h.v1Recheck)
	e.GET("/v1/updates/notices", h.v1Notices)

	// v1 admin routes require the release role via OIDC or the static
	// ADMIN_TOKEN break-glass fallback.
	adminAuth := servicekit.AdminAuth(h.opts.AdminToken)
	if h.opts.Auth != nil {
		adminAuth = h.opts.Auth.RequireRoles("release")
	}
	e.GET("/v1/admin/versions", h.v1AdminListVersions, adminAuth)
	e.POST("/v1/admin/versions", h.v1AdminCreateVersion, adminAuth)
	e.GET("/v1/admin/versions/:version", h.v1AdminGetVersion, adminAuth)
	e.PATCH("/v1/admin/versions/:version", h.v1AdminPatchVersion, adminAuth)
	e.POST("/v1/admin/versions/:version/revoke", h.v1AdminRevokeVersion, adminAuth)
	e.GET("/v1/admin/versions/:version/plans", h.v1AdminListPlans, adminAuth)
	e.PUT("/v1/admin/versions/:version/plans/:channel/:platform/:package_kind", h.v1AdminPutPlan, adminAuth)
	e.GET("/v1/admin/versions/:version/tasks", h.v1AdminListTasks, adminAuth)
	e.GET("/v1/admin/versions/:version/readiness", h.v1AdminReadiness, adminAuth)
	e.POST("/v1/admin/tasks/:id/retry", h.v1AdminRetryTask, adminAuth)
	e.PUT("/v1/admin/min-supported/:channel/:target", h.v1AdminPutMinSupported, adminAuth)
	e.PUT("/v1/admin/min-supported/:channel/:platform/:package_kind", h.v1AdminPutMinSupported3, adminAuth)
	e.GET("/v1/admin/min-supported", h.v1AdminListMinSupported, adminAuth)

	return h
}

func (h *Handler) now() time.Time { return h.opts.Now().UTC() }

func writeJSON(c *echo.Context, status int, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeRaw(c, status, "application/json; charset=utf-8", data)
}

func writeRaw(c *echo.Context, status int, contentType string, data []byte) error {
	hdr := c.Response().Header()
	if contentType != "" {
		hdr.Set("Content-Type", contentType)
	}
	hdr.Set("Content-Length", itoa(len(data)))
	c.Response().WriteHeader(status)
	if c.Request().Method == http.MethodHead || len(data) == 0 {
		return nil
	}
	_, err := c.Response().Write(data)
	return err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func errAPI(status int, code, message string) *servicekit.APIError {
	return servicekit.NewAPIError(status, code, message)
}

func errInternal(err error) error {
	if err == nil {
		return nil
	}
	return err
}

func readLimitedBody(c *echo.Context, max int64) ([]byte, *servicekit.APIError) {
	if c.Request().Body == nil {
		return nil, nil
	}
	reader := io.LimitReader(c.Request().Body, max+1)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, errAPI(http.StatusBadRequest, "invalid_request", "Could not read request body.")
	}
	if int64(len(data)) > max {
		return nil, errAPI(http.StatusRequestEntityTooLarge, "payload_too_large", "Request body is too large.")
	}
	return data, nil
}

func (h *Handler) appendAudit(c *echo.Context, operator, action, version, channel, reason string, before, after any) error {
	entry := domain.AuditLog{
		Operator:  operator,
		Action:    action,
		Version:   version,
		Channel:   channel,
		Reason:    reason,
		RequestID: servicekit.RequestID(c),
		IPAddress: c.RealIP(),
		CreatedAt: h.now(),
	}
	if before != nil {
		if raw, err := json.Marshal(before); err == nil {
			entry.Before = raw
		}
	}
	if after != nil {
		if raw, err := json.Marshal(after); err == nil {
			entry.After = raw
		}
	}
	_, err := h.store.AppendAudit(c.Request().Context(), entry)
	return err
}

func decodeJSONObject(data []byte) (map[string]json.RawMessage, bool) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return map[string]json.RawMessage{}, true
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func rawStringField(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// --- legacy admin auth ---

func (h *Handler) legacyAdminAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if err := h.requireLegacyAdmin(c); err != nil {
			return err
		}
		return next(c)
	}
}

func (h *Handler) requireLegacyAdmin(c *echo.Context) error {
	if h.opts.Auth != nil {
		apiErr := h.opts.Auth.AuthorizeRoles(c, "release")
		if apiErr == nil {
			return nil
		}
		switch apiErr.Status {
		case http.StatusServiceUnavailable:
			return errAPI(http.StatusServiceUnavailable, "auth_not_configured", "Admin authentication is not configured.")
		case http.StatusUnauthorized:
			return errAPI(http.StatusUnauthorized, "invalid_admin_token", "Invalid admin token.")
		case http.StatusForbidden:
			return errAPI(http.StatusForbidden, "forbidden", "insufficient role")
		default:
			return apiErr
		}
	}
	if h.opts.AdminToken == "" {
		return errAPI(http.StatusServiceUnavailable, "auth_not_configured", "Admin authentication is not configured.")
	}
	auth := c.Request().Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return errAPI(http.StatusUnauthorized, "invalid_admin_token", "Invalid admin token.")
	}
	token := auth[len(prefix):]
	if token == "" || !servicekit.ConstantTimeEqual(token, h.opts.AdminToken) {
		return errAPI(http.StatusUnauthorized, "invalid_admin_token", "Invalid admin token.")
	}
	return nil
}

// --- New admin operator ---

func (h *Handler) adminOperator(c *echo.Context) (string, *servicekit.APIError) {
	if op := strings.TrimSpace(servicekit.Operator(c)); op != "" {
		return op, nil
	}
	op := strings.TrimSpace(c.Request().Header.Get("X-Axl-Operator"))
	if op == "" {
		return "admin", nil
	}
	if utf8.RuneCountInString(op) > 128 {
		return "", errAPI(http.StatusBadRequest, "invalid_operator", "X-Axl-Operator must be at most 128 characters.")
	}
	return op, nil
}

// --- Stubs ---

func (h *Handler) statsStub(c *echo.Context) error {
	return errAPI(http.StatusNotImplemented, "not_implemented", "The stats API is not implemented in this milestone.")
}

// artifactURLFromBase builds <base>/dist/<version>/<filename> while accepting
// a base that already ends in "/dist" (backwards compatible configuration).
func artifactURLFromBase(base, version, filename string) string {
	root := strings.TrimRight(strings.TrimSpace(base), "/")
	if root == "" {
		root = DefaultPublicDistBaseURL
	}
	if strings.HasSuffix(root, "/dist") {
		return root + "/" + version + "/" + filename
	}
	return root + "/dist/" + version + "/" + filename
}

func (h *Handler) artifactURL(version, filename string) string {
	return artifactURLFromBase(h.opts.PublicDistBaseURL, version, filename)
}

// ProcessTasks runs one deterministic publisher task pass. It uses the
// configured worker when present and otherwise builds a transient worker with
// the handler's store and assets client.
func (h *Handler) ProcessTasks(ctx context.Context) error {
	if h.worker != nil {
		return h.worker.ProcessTasks(ctx)
	}
	w := publisher.New(h.store, publisher.Config{
		Assets: h.assets,
		Now:    h.opts.Now,
		Logger: slog.Default(),
	})
	return w.ProcessTasks(ctx)
}

// notifyAssets performs a best-effort assets service notification. Failures
// are logged and never fail the local admin operation.
func (h *Handler) notifyAssets(ctx context.Context, action, version string, fn func(context.Context, string) error) {
	if h.assets == nil || !h.assets.Configured() {
		return
	}
	if err := fn(ctx, version); err != nil {
		slog.Warn("assets notification failed", "action", action, "version", version, "error", err)
	}
}

// --- shared sort helpers ---

func sortVersionsDesc(versions []domain.Version) {
	sortVersionsDescFunc(versions, func(v *domain.Version) string { return v.Version })
}

func sortVersionsDescFunc[T any](items []T, versionOf func(*T) string) {
	sort.SliceStable(items, func(i, j int) bool {
		vi, ei := domain.ParseVersion(versionOf(&items[i]))
		vj, ej := domain.ParseVersion(versionOf(&items[j]))
		switch {
		case ei == nil && ej == nil:
			if cmp := vi.Compare(vj); cmp != 0 {
				return cmp > 0
			}
			return versionOf(&items[i]) > versionOf(&items[j])
		case ei == nil:
			return true
		case ej == nil:
			return false
		default:
			return versionOf(&items[i]) > versionOf(&items[j])
		}
	})
}
