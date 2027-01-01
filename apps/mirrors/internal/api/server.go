// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP surface of the mirrors service: public
// download source resolution, the mirror agent protocol, administrative mirror
// management and the internal event extension endpoints.
package api

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/geo"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// Protocol headers and defaults.
const (
	HeaderMirrorToken = "X-Mirror-Token"
	HeaderOperator    = "X-Axl-Operator"
	HeaderCountry     = "CF-IPCountry"

	DefaultHeartbeatTTL       = 10 * time.Minute
	DefaultResolveTTL         = 5 * time.Minute
	DefaultResolveCacheMaxAge = 30
	DefaultHeartbeatInterval  = 60
	DefaultRetryAfterSeconds  = 30
	DefaultManifestKeyID      = "mirrors-v1"
)

const (
	ctxKeyMirror = "mirrors.mirror"
)

// Options configures the HTTP handler.
type Options struct {
	AdminToken     string
	Catalog        catalog.Catalog
	HeartbeatTTL   time.Duration
	DefaultRegion  string
	GeoRules       *geo.RuleSet
	TrustedProxies []*net.IPNet
	// Auth optionally supplies servicekit role-based admin authentication
	// (OIDC or static ADMIN_TOKEN fallback). When nil, AdminToken uses
	// servicekit.AdminAuth and OIDC is unavailable.
	Auth                      *servicekit.Server
	ManifestKey               ed25519.PrivateKey
	ManifestKeyID             string
	Now                       func() time.Time
	ResolveTTL                time.Duration
	ResolveCacheMaxAgeSeconds int
	HeartbeatIntervalSeconds  int
	RetryAfterSeconds         int
}

// Handler wires the store and catalog into Echo routes.
type Handler struct {
	store store.Store
	opts  Options
	now   func() time.Time
}

var (
	cloudflareOnce sync.Once
	cloudflareNets []*net.IPNet
)

func defaultCloudflareNets() []*net.IPNet {
	cloudflareOnce.Do(func() {
		nets, err := servicekit.ParseCloudflareCIDRs(nil)
		if err == nil {
			cloudflareNets = nets
		}
	})
	return cloudflareNets
}

// Register mounts every route of the mirrors service on e.
func Register(e *echo.Echo, st store.Store, opts Options) *Handler {
	if opts.HeartbeatTTL <= 0 {
		opts.HeartbeatTTL = DefaultHeartbeatTTL
	}
	if opts.ResolveTTL <= 0 {
		opts.ResolveTTL = DefaultResolveTTL
	}
	if opts.ResolveCacheMaxAgeSeconds <= 0 {
		opts.ResolveCacheMaxAgeSeconds = DefaultResolveCacheMaxAge
	}
	if opts.HeartbeatIntervalSeconds <= 0 {
		opts.HeartbeatIntervalSeconds = DefaultHeartbeatInterval
	}
	if opts.RetryAfterSeconds <= 0 {
		opts.RetryAfterSeconds = DefaultRetryAfterSeconds
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if len(opts.ManifestKey) == 0 {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err == nil {
			opts.ManifestKey = key
		}
	}
	if opts.ManifestKeyID == "" {
		opts.ManifestKeyID = DefaultManifestKeyID
	}
	if opts.DefaultRegion != "" {
		opts.DefaultRegion = domain.NormalizeCountry(opts.DefaultRegion)
	}
	h := &Handler{store: st, opts: opts, now: opts.Now}

	// Public download endpoints (GET + HEAD).
	e.GET("/v1/downloads/resolve", h.resolveDownload)
	e.HEAD("/v1/downloads/resolve", h.resolveDownload)
	e.GET("/dl/:artifact_id", h.downloadPermalink)
	e.HEAD("/dl/:artifact_id", h.downloadPermalink)

	// Mirror agent protocol.
	agent := h.mirrorAgentAuth
	e.GET("/v1/mirror-agent/manifest", h.mirrorAgentManifest, agent)
	e.POST("/v1/mirror-agent/heartbeat", h.mirrorAgentHeartbeat, agent)
	e.POST("/v1/mirror-agent/purge-ack", h.mirrorAgentPurgeAck, agent)
	e.POST("/v1/mirror-agent/artifacts", h.mirrorAgentArtifacts, agent)

	// Admin API.
	admin := servicekit.AdminAuth(opts.AdminToken)
	if opts.Auth != nil {
		admin = opts.Auth.RequireRoles("mirrors")
	}
	e.GET("/v1/admin/mirrors", h.adminListMirrors, admin)
	e.POST("/v1/admin/mirrors", h.adminCreateMirror, admin)
	e.GET("/v1/admin/mirrors/:id", h.adminGetMirror, admin)
	e.PATCH("/v1/admin/mirrors/:id", h.adminPatchMirror, admin)
	e.DELETE("/v1/admin/mirrors/:id", h.adminDeleteMirror, admin)
	e.POST("/v1/admin/mirrors/:id/token/rotate", h.adminRotateToken, admin)
	e.GET("/v1/admin/mirrors/:id/artifacts", h.adminListMirrorArtifacts, admin)
	e.GET("/v1/admin/purges", h.adminListPurges, admin)
	e.GET("/v1/admin/revocations", h.adminListPurges, admin)
	e.GET("/v1/admin/audit", h.adminListAudit, admin)

	return h
}

// mirrorAgentAuth authenticates the X-Mirror-Token header against stored
// SHA-256 token hashes. Unknown or disabled mirrors both yield 401 so token
// validity is not disclosed.
func (h *Handler) mirrorAgentAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		raw := c.Request().Header.Get(HeaderMirrorToken)
		token := strings.TrimSpace(raw)
		if token == "" || len(token) > 512 {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		presentedHash := domain.HashToken(token)
		m, err := h.store.GetMirrorByTokenHash(c.Request().Context(), presentedHash)
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		if err != nil {
			return fmt.Errorf("look up mirror by token: %w", err)
		}
		// Defense in depth: compare the stored hash in constant time.
		if subtle.ConstantTimeCompare([]byte(m.TokenHash), []byte(presentedHash)) != 1 {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		if !m.Enabled {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		c.Set(ctxKeyMirror, m)
		return next(c)
	}
}

func mirrorFromContext(c *echo.Context) (domain.Mirror, *servicekit.APIError) {
	if c == nil {
		return domain.Mirror{}, servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
	}
	m, ok := c.Get(ctxKeyMirror).(domain.Mirror)
	if !ok || m.ID == "" {
		return domain.Mirror{}, servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
	}
	return m, nil
}

// errAPI constructs an APIError with the shared error envelope.
func errAPI(status int, code, message string) *servicekit.APIError {
	return servicekit.NewAPIError(status, code, message)
}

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
	hdr.Set("Content-Length", strconv.Itoa(len(data)))
	c.Response().WriteHeader(status)
	if c.Request() != nil && c.Request().Method == http.MethodHead {
		return nil
	}
	_, err := c.Response().Write(data)
	return err
}

func decodeStrict(data []byte, dst any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func readBody(c *echo.Context) ([]byte, error) {
	if c.Request() == nil || c.Request().Body == nil {
		return nil, errors.New("request body is required")
	}
	body, err := io.ReadAll(c.Request().Body)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func actorFromRequest(c *echo.Context) string {
	actor := strings.TrimSpace(servicekit.Operator(c))
	if actor == "" {
		actor = strings.TrimSpace(c.Request().Header.Get(HeaderOperator))
	}
	if actor == "" {
		return "admin"
	}
	if !utf8.ValidString(actor) {
		return "admin"
	}
	if utf8.RuneCountInString(actor) > 100 {
		runes := []rune(actor)
		actor = string(runes[:100])
	}
	return actor
}

func itoa(n int) string { return strconv.Itoa(n) }

func parseOptionalIfMatch(c *echo.Context) (*int, *servicekit.APIError) {
	raw := strings.TrimSpace(c.Request().Header.Get("If-Match"))
	if raw == "" || raw == "*" {
		return nil, nil
	}
	s := raw
	if strings.HasPrefix(s, "W/") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "W/"))
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return nil, errAPI(http.StatusBadRequest, "if_match_invalid", "If-Match header must carry a numeric revision")
	}
	return &n, nil
}
