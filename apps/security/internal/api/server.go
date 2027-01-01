// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP surface of the security service: the
// public signed feed, the admin advisory and rule APIs, and the additive
// evaluation and rule revocation endpoints.
package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/signing"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// Request headers used by the security service.
const (
	HeaderSource          = "X-Axl-Source"
	HeaderLauncherVersion = "X-Axl-Launcher-Version"
	HeaderOperator        = "X-Axl-Operator"
)

// Defaults and limits for the HTTP API.
const (
	DefaultOperator    = "admin"
	maxOperatorLen     = 128
	defaultListLimit   = 20
	maxListLimit       = 100
	maxCursorLen       = 512
	maxJSONBodyBytes   = 1 << 20
	feedRouteClass     = "security_feed"
	adminRouteClass    = "security_admin"
	feedCacheDirective = "public"
)

// Options configures the HTTP handler.
type Options struct {
	AdminToken string
	FeedMaxAge time.Duration
	Now        func() time.Time
	// Auth optionally supplies servicekit role-based admin authentication
	// (OIDC or static ADMIN_TOKEN fallback). When nil, AdminToken uses
	// servicekit.AdminAuth and OIDC is unavailable.
	Auth *servicekit.Server
}

// Handler wires the store and signer into Echo routes.
type Handler struct {
	store  store.Store
	signer *signing.Signer
	opts   Options
}

// Register mounts every route of the security service on e.
func Register(e *echo.Echo, st store.Store, signer *signing.Signer, opts Options) (*Handler, error) {
	if e == nil {
		return nil, errors.New("api: echo instance is required")
	}
	if st == nil {
		return nil, errors.New("api: store is required")
	}
	if signer == nil {
		return nil, errors.New("api: signer is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.FeedMaxAge <= 0 {
		opts.FeedMaxAge = time.Hour
	}
	h := &Handler{store: st, signer: signer, opts: opts}

	cors := servicekit.CORS()
	e.GET("/v1/security/feed", h.getFeed, cors)
	e.HEAD("/v1/security/feed", h.getFeed, cors)
	e.OPTIONS("/v1/security/feed", h.feedOptions, cors)

	adminAuth := servicekit.AdminAuth(opts.AdminToken)
	if opts.Auth != nil {
		adminAuth = opts.Auth.RequireRoles("security")
	}
	admin := e.Group("/v1/admin/security", adminAuth, h.adminMiddleware)
	admin.GET("/advisories", h.adminListAdvisories)
	admin.POST("/advisories", h.adminCreateAdvisory)
	admin.PATCH("/advisories/:id", h.adminUpdateAdvisory)
	admin.POST("/advisories/:id/revoke", h.adminRevokeAdvisory)
	admin.GET("/rules", h.adminListRules)
	admin.POST("/rules", h.adminCreateRule)
	admin.PATCH("/rules/:id", h.adminUpdateRule)
	admin.POST("/rules/:id/revoke", h.adminRevokeRule)
	admin.POST("/evaluate", h.adminEvaluate)
	return h, nil
}

func (h *Handler) feedOptions(c *echo.Context) error {
	servicekit.SetRouteClass(c, feedRouteClass)
	return c.NoContent(http.StatusNoContent)
}

func (h *Handler) adminMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		servicekit.SetRouteClass(c, adminRouteClass)
		c.Response().Header().Set("Cache-Control", "no-store")
		return next(c)
	}
}

func (h *Handler) now() time.Time {
	return h.opts.Now().UTC().Truncate(time.Second)
}

func (h *Handler) adminOperator(c *echo.Context) (string, *servicekit.APIError) {
	if operator := strings.TrimSpace(servicekit.Operator(c)); operator != "" {
		return operator, nil
	}
	operator := strings.TrimSpace(c.Request().Header.Get(HeaderOperator))
	if operator == "" {
		return DefaultOperator, nil
	}
	if utf8.RuneCountInString(operator) > maxOperatorLen {
		return "", servicekit.BadRequest("invalid_operator", "X-Axl-Operator must be at most 128 characters.")
	}
	return operator, nil
}

func (h *Handler) mutationMeta(c *echo.Context, actor string) store.MutationMeta {
	return store.MutationMeta{
		Actor:     actor,
		RequestID: servicekit.RequestID(c),
		Now:       h.now(),
	}
}

func writeJSON(c *echo.Context, status int, value any) error {
	data, err := json.Marshal(value)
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
	if c.Request().Method == http.MethodHead || len(data) == 0 {
		return nil
	}
	_, err := c.Response().Write(data)
	return err
}

func readLimitedBody(c *echo.Context) ([]byte, *servicekit.APIError) {
	if c.Request().Body == nil {
		return nil, nil
	}
	reader := io.LimitReader(c.Request().Body, maxJSONBodyBytes+1)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, servicekit.BadRequest("validation_failed", "Could not read request body.")
	}
	if len(data) > maxJSONBodyBytes {
		return nil, servicekit.PayloadTooLarge("payload_too_large", "Request body is too large.")
	}
	return data, nil
}

func decodeStrictBody(c *echo.Context, dst any) *servicekit.APIError {
	body, apiErr := readLimitedBody(c)
	if apiErr != nil {
		return apiErr
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return validationFailed("body", "required", "Request body is required.")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		reason := "invalid_json"
		if strings.Contains(err.Error(), "unknown field") {
			reason = "unknown_field"
		}
		return validationFailed("body", reason, "Invalid request body: "+err.Error())
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return validationFailed("body", "invalid_json", "Request body must contain a single JSON value.")
	}
	return nil
}

func revisionTag(revision int) string {
	return `"` + strconv.Itoa(revision) + `"`
}

func parseIfMatch(c *echo.Context) (int, *servicekit.APIError) {
	raw := strings.TrimSpace(c.Request().Header.Get("If-Match"))
	if raw == "" {
		return 0, servicekit.BadRequest("if_match_required", "If-Match header is required.")
	}
	value := raw
	if strings.HasPrefix(value, "W/") {
		value = strings.TrimSpace(strings.TrimPrefix(value, "W/"))
	}
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	revision, err := strconv.Atoi(value)
	if err != nil || revision < 0 {
		return 0, servicekit.BadRequest("if_match_invalid", "If-Match header must carry a numeric revision.")
	}
	return revision, nil
}

func revisionConflictError(current int, message string) *servicekit.APIError {
	return servicekit.Conflict("revision_conflict", message).
		WithDetails(struct {
			CurrentRevision int `json:"current_revision"`
		}{CurrentRevision: current})
}

func mapStoreError(err error, ruleWrite bool) error {
	if err == nil {
		return nil
	}
	var conflict *store.RevisionConflict
	switch {
	case errors.Is(err, store.ErrAdvisoryNotFound):
		if ruleWrite {
			return servicekit.Conflict("advisory_not_found", "Referenced advisory does not exist.")
		}
		return servicekit.NotFound("advisory_not_found", "Advisory does not exist.")
	case errors.Is(err, store.ErrRuleNotFound):
		return servicekit.NotFound("rule_not_found", "Rule does not exist.")
	case errors.As(err, &conflict):
		message := "Revision does not match the current revision."
		if conflict.Revoked {
			if ruleWrite {
				message = "Rule is revoked and cannot be modified."
			} else {
				message = "Advisory is revoked and cannot be modified."
			}
		}
		return revisionConflictError(conflict.Current, message)
	case errors.Is(err, store.ErrAdvisoryRevoked):
		return servicekit.Conflict("advisory_revoked", "Referenced advisory is revoked.")
	case errors.Is(err, store.ErrRulesLimitExceeded):
		return validationFailed("advisory_id", "rules_limit_exceeded", "An advisory may have at most 50 active rules.")
	default:
		return err
	}
}

type listParams struct {
	limit  int
	after  string
	hasCur bool
}

func parseListParams(c *echo.Context) (listParams, *servicekit.APIError) {
	query := c.Request().URL.Query()
	params := listParams{limit: defaultListLimit}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxListLimit {
			return listParams{}, servicekit.BadRequest("invalid_query", "limit must be an integer between 1 and 100.")
		}
		params.limit = n
	}
	if raw := strings.TrimSpace(query.Get("cursor")); raw != "" {
		if len(raw) > maxCursorLen {
			return listParams{}, servicekit.BadRequest("invalid_cursor", "cursor is invalid.")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || len(decoded) == 0 || utf8.RuneCountInString(string(decoded)) > domain.MaxAdvisoryIDLen {
			return listParams{}, servicekit.BadRequest("invalid_cursor", "cursor is invalid.")
		}
		params.after = string(decoded)
		params.hasCur = true
	}
	return params, nil
}

func encodeCursor(lastID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(lastID))
}

func applyPage[T any](items []T, limit int, idOf func(T) string) ([]T, *string) {
	if len(items) <= limit {
		return items, nil
	}
	page := items[:limit]
	cursor := encodeCursor(idOf(page[len(page)-1]))
	return page, &cursor
}
