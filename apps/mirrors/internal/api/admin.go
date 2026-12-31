// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

type mirrorView struct {
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	PublicBaseURL  string                `json:"public_base_url"`
	Regions        []string              `json:"regions"`
	ASNs           []int64               `json:"asns"`
	ISPs           []string              `json:"isps"`
	Weight         int                   `json:"weight"`
	Enabled        bool                  `json:"enabled"`
	Kind           string                `json:"kind"`
	Healthy        bool                  `json:"healthy"`
	LastSeenAt     *time.Time            `json:"last_seen_at"`
	AgentVersion   *string               `json:"agent_version"`
	CapacityBytes  *int64                `json:"capacity_bytes"`
	UsedBytes      *int64                `json:"used_bytes"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
	Revision       int                   `json:"revision"`
	ArtifactCounts domain.ArtifactCounts `json:"artifact_counts"`
}

type mirrorResponse struct {
	Mirror mirrorView `json:"mirror"`
	Token  string     `json:"token,omitempty"`
}

type mirrorListResponse struct {
	Mirrors []mirrorView `json:"mirrors"`
}

type createMirrorRequest struct {
	Name          string   `json:"name"`
	PublicBaseURL string   `json:"public_base_url"`
	Regions       []string `json:"regions"`
	ASNs          []int64  `json:"asns"`
	ISPs          []string `json:"isps"`
	Weight        *int     `json:"weight"`
	Enabled       *bool    `json:"enabled"`
	Kind          *string  `json:"kind"`
}

type patchMirrorRequest struct {
	Name          *string   `json:"name"`
	PublicBaseURL *string   `json:"public_base_url"`
	Regions       *[]string `json:"regions"`
	ASNs          *[]int64  `json:"asns"`
	ISPs          *[]string `json:"isps"`
	Weight        *int      `json:"weight"`
	Enabled       *bool     `json:"enabled"`
	Kind          *string   `json:"kind"`
	RotateToken   *bool     `json:"rotate_token"`
}

type mirrorArtifactView struct {
	ArtifactID       string     `json:"artifact_id"`
	Version          string     `json:"version"`
	Filename         string     `json:"filename"`
	State            string     `json:"state"`
	ReportedAt       time.Time  `json:"reported_at"`
	PurgeRequestedAt *time.Time `json:"purge_requested_at"`
	PurgedAt         *time.Time `json:"purged_at"`
}

type mirrorArtifactsResponse struct {
	MirrorID  string               `json:"mirror_id"`
	Artifacts []mirrorArtifactView `json:"artifacts"`
}

type pendingPurgeListResponse struct {
	Items []domain.PendingPurge `json:"items"`
}

type auditListResponse struct {
	Items []domain.AuditEntry `json:"items"`
}

func (h *Handler) mirrorView(m domain.Mirror, counts domain.ArtifactCounts) mirrorView {
	now := h.now()
	healthy := m.LastSeenAt != nil && now.Sub(*m.LastSeenAt) <= h.opts.HeartbeatTTL
	regions := append([]string{}, m.Regions...)
	if regions == nil {
		regions = []string{}
	}
	asns := append([]int64{}, m.ASNs...)
	if asns == nil {
		asns = []int64{}
	}
	isps := append([]string{}, m.ISPs...)
	if isps == nil {
		isps = []string{}
	}
	view := mirrorView{
		ID:             m.ID,
		Name:           m.Name,
		PublicBaseURL:  m.PublicBaseURL,
		Regions:        regions,
		ASNs:           asns,
		ISPs:           isps,
		Weight:         m.Weight,
		Enabled:        m.Enabled,
		Kind:           m.Kind,
		Healthy:        healthy,
		CreatedAt:      m.CreatedAt.UTC(),
		UpdatedAt:      m.UpdatedAt.UTC(),
		Revision:       m.Revision,
		ArtifactCounts: counts,
	}
	if m.LastSeenAt != nil {
		t := m.LastSeenAt.UTC()
		view.LastSeenAt = &t
	}
	if m.AgentVersion != nil {
		v := *m.AgentVersion
		view.AgentVersion = &v
	}
	if m.CapacityBytes != nil {
		v := *m.CapacityBytes
		view.CapacityBytes = &v
	}
	if m.UsedBytes != nil {
		v := *m.UsedBytes
		view.UsedBytes = &v
	}
	return view
}

func marshalView(view mirrorView) json.RawMessage {
	b, err := json.Marshal(view)
	if err != nil {
		return nil
	}
	return b
}

func revisionETag(revision int) string {
	return `"` + strconv.Itoa(revision) + `"`
}

func revisionConflictError(current int) *servicekit.APIError {
	return servicekit.Conflict("revision_conflict", "Revision does not match the current revision.").
		WithDetails(map[string]any{"current_revision": current})
}

func mirrorValidationError(err error) *servicekit.APIError {
	return servicekit.BadRequest("invalid_mirror", err.Error())
}

func (h *Handler) artifactCounts(ctx context.Context) (map[string]domain.ArtifactCounts, error) {
	return h.store.ListArtifactCounts(ctx)
}

func (h *Handler) adminListMirrors(c *echo.Context) error {
	ctx := c.Request().Context()
	mirrors, err := h.store.ListMirrors(ctx)
	if err != nil {
		return fmt.Errorf("list mirrors: %w", err)
	}
	counts, err := h.artifactCounts(ctx)
	if err != nil {
		return fmt.Errorf("list artifact counts: %w", err)
	}
	views := make([]mirrorView, 0, len(mirrors))
	for _, m := range mirrors {
		views = append(views, h.mirrorView(m, counts[m.ID]))
	}
	return writeJSON(c, http.StatusOK, mirrorListResponse{Mirrors: views})
}

func (h *Handler) adminCreateMirror(c *echo.Context) error {
	body, err := readBody(c)
	if err != nil {
		return servicekit.BadRequest("invalid_json", "request body is required")
	}
	var req createMirrorRequest
	if err := decodeStrict(body, &req); err != nil {
		return servicekit.BadRequest("invalid_json", "request body is not valid JSON for the schema")
	}
	name, err := domain.NormalizeName(req.Name)
	if err != nil {
		return mirrorValidationError(err)
	}
	baseURL, err := domain.NormalizePublicBaseURL(req.PublicBaseURL)
	if err != nil {
		return mirrorValidationError(err)
	}
	regions, err := domain.NormalizeRegions(req.Regions)
	if err != nil {
		return mirrorValidationError(err)
	}
	asns, err := domain.NormalizeASNs(req.ASNs)
	if err != nil {
		return mirrorValidationError(err)
	}
	isps, err := domain.NormalizeISPs(req.ISPs)
	if err != nil {
		return mirrorValidationError(err)
	}
	weight := domain.DefaultWeight
	if req.Weight != nil {
		if *req.Weight < 0 || *req.Weight > domain.MaxWeight {
			return mirrorValidationError(fmt.Errorf("weight must be between 0 and %d", domain.MaxWeight))
		}
		weight = *req.Weight
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	kind := domain.KindManaged
	if req.Kind != nil {
		kind = strings.TrimSpace(*req.Kind)
		if !domain.ValidKind(kind) {
			return mirrorValidationError(errors.New("kind must be managed or static"))
		}
	}
	token, err := domain.NewMirrorToken()
	if err != nil {
		return fmt.Errorf("generate mirror token: %w", err)
	}
	tokenHash := domain.HashToken(token)
	now := h.now().UTC()
	ctx := c.Request().Context()
	actor := actorFromRequest(c)

	var created domain.Mirror
	for attempt := 0; attempt < 3; attempt++ {
		id, err := domain.NewMirrorID()
		if err != nil {
			return fmt.Errorf("generate mirror id: %w", err)
		}
		candidate := domain.Mirror{
			ID:            id,
			Name:          name,
			PublicBaseURL: baseURL,
			Regions:       regions,
			ASNs:          asns,
			ISPs:          isps,
			Weight:        weight,
			Enabled:       enabled,
			TokenHash:     tokenHash,
			Kind:          kind,
			CreatedAt:     now,
			UpdatedAt:     now,
			Revision:      1,
		}
		after := marshalView(h.mirrorView(candidate, domain.ArtifactCounts{}))
		audit := domain.AuditEntry{
			Actor:     actor,
			Action:    "create_mirror",
			MirrorID:  id,
			After:     after,
			CreatedAt: now,
		}
		created, err = h.store.CreateMirror(ctx, candidate, audit)
		if errors.Is(err, store.ErrAlreadyExists) {
			continue
		}
		if err != nil {
			return fmt.Errorf("create mirror: %w", err)
		}
		break
	}
	if created.ID == "" {
		return errors.New("could not allocate a unique mirror id")
	}
	c.Response().Header().Set("ETag", revisionETag(created.Revision))
	return writeJSON(c, http.StatusCreated, mirrorResponse{
		Mirror: h.mirrorView(created, domain.ArtifactCounts{}),
		Token:  token,
	})
}

func (h *Handler) adminGetMirror(c *echo.Context) error {
	ctx := c.Request().Context()
	id := c.Param("id")
	m, err := h.store.GetMirror(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return servicekit.NotFound("mirror_not_found", "mirror not found")
	}
	if err != nil {
		return fmt.Errorf("get mirror: %w", err)
	}
	counts, err := h.artifactCounts(ctx)
	if err != nil {
		return fmt.Errorf("list artifact counts: %w", err)
	}
	c.Response().Header().Set("ETag", revisionETag(m.Revision))
	return writeJSON(c, http.StatusOK, mirrorResponse{Mirror: h.mirrorView(m, counts[m.ID])})
}

func (h *Handler) adminPatchMirror(c *echo.Context) error {
	ctx := c.Request().Context()
	id := c.Param("id")
	m, err := h.store.GetMirror(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return servicekit.NotFound("mirror_not_found", "mirror not found")
	}
	if err != nil {
		return fmt.Errorf("get mirror: %w", err)
	}
	body, err := readBody(c)
	if err != nil {
		return servicekit.BadRequest("invalid_json", "request body is required")
	}
	var req patchMirrorRequest
	if err := decodeStrict(body, &req); err != nil {
		return servicekit.BadRequest("invalid_json", "request body is not valid JSON for the schema")
	}
	if err := validatePatchWeight(req.Weight); err != nil {
		return err
	}
	patch, rotate, validationErr := buildMirrorPatch(req)
	if validationErr != nil {
		return validationErr
	}
	expectedRevision, ifMatchErr := parseOptionalIfMatch(c)
	if ifMatchErr != nil {
		return ifMatchErr
	}
	if expectedRevision != nil && *expectedRevision != m.Revision {
		return revisionConflictError(m.Revision)
	}
	if !patchHasChanges(patch) && !rotate {
		return servicekit.BadRequest("invalid_mirror_update", "at least one mirror field or rotate_token is required")
	}
	var token string
	if rotate {
		token, err = domain.NewMirrorToken()
		if err != nil {
			return fmt.Errorf("generate mirror token: %w", err)
		}
		hash := domain.HashToken(token)
		patch.TokenHash = &hash
	}
	now := h.now().UTC()
	preview := domain.ApplyMirrorPatch(m, patch, now)
	counts, err := h.artifactCounts(ctx)
	if err != nil {
		return fmt.Errorf("list artifact counts: %w", err)
	}
	audit := domain.AuditEntry{
		Actor:     actorFromRequest(c),
		Action:    "update_mirror",
		MirrorID:  id,
		Before:    marshalView(h.mirrorView(m, counts[id])),
		After:     marshalView(h.mirrorView(preview, counts[id])),
		CreatedAt: now,
	}
	updated, err := h.store.UpdateMirror(ctx, id, expectedRevision, patch, audit, now)
	if err != nil {
		var conflict *store.RevisionConflict
		switch {
		case errors.Is(err, store.ErrNotFound):
			return servicekit.NotFound("mirror_not_found", "mirror not found")
		case errors.As(err, &conflict):
			return revisionConflictError(conflict.Current)
		default:
			return fmt.Errorf("update mirror: %w", err)
		}
	}
	c.Response().Header().Set("ETag", revisionETag(updated.Revision))
	return writeJSON(c, http.StatusOK, mirrorResponse{
		Mirror: h.mirrorView(updated, counts[id]),
		Token:  token,
	})
}

func validatePatchWeight(weight *int) *servicekit.APIError {
	if weight == nil {
		return nil
	}
	if *weight < 0 || *weight > domain.MaxWeight {
		return mirrorValidationError(fmt.Errorf("weight must be between 0 and %d", domain.MaxWeight))
	}
	return nil
}

func buildMirrorPatch(req patchMirrorRequest) (domain.MirrorPatch, bool, *servicekit.APIError) {
	var patch domain.MirrorPatch
	if req.Name != nil {
		name, err := domain.NormalizeName(*req.Name)
		if err != nil {
			return patch, false, mirrorValidationError(err)
		}
		patch.Name = &name
	}
	if req.PublicBaseURL != nil {
		baseURL, err := domain.NormalizePublicBaseURL(*req.PublicBaseURL)
		if err != nil {
			return patch, false, mirrorValidationError(err)
		}
		patch.PublicBaseURL = &baseURL
	}
	if req.Regions != nil {
		regions, err := domain.NormalizeRegions(*req.Regions)
		if err != nil {
			return patch, false, mirrorValidationError(err)
		}
		patch.Regions = &regions
	}
	if req.ASNs != nil {
		asns, err := domain.NormalizeASNs(*req.ASNs)
		if err != nil {
			return patch, false, mirrorValidationError(err)
		}
		patch.ASNs = &asns
	}
	if req.ISPs != nil {
		isps, err := domain.NormalizeISPs(*req.ISPs)
		if err != nil {
			return patch, false, mirrorValidationError(err)
		}
		patch.ISPs = &isps
	}
	if req.Weight != nil {
		weight := *req.Weight
		patch.Weight = &weight
	}
	if req.Enabled != nil {
		enabled := *req.Enabled
		patch.Enabled = &enabled
	}
	if req.Kind != nil {
		kind := strings.TrimSpace(*req.Kind)
		if !domain.ValidKind(kind) {
			return patch, false, mirrorValidationError(errors.New("kind must be managed or static"))
		}
		patch.Kind = &kind
	}
	rotate := req.RotateToken != nil && *req.RotateToken
	return patch, rotate, nil
}

func patchHasChanges(patch domain.MirrorPatch) bool {
	return patch.Name != nil || patch.PublicBaseURL != nil || patch.Regions != nil ||
		patch.ASNs != nil || patch.ISPs != nil || patch.Weight != nil ||
		patch.Enabled != nil || patch.Kind != nil || patch.TokenHash != nil
}

func (h *Handler) adminRotateToken(c *echo.Context) error {
	ctx := c.Request().Context()
	id := c.Param("id")
	m, err := h.store.GetMirror(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return servicekit.NotFound("mirror_not_found", "mirror not found")
	}
	if err != nil {
		return fmt.Errorf("get mirror: %w", err)
	}
	token, err := domain.NewMirrorToken()
	if err != nil {
		return fmt.Errorf("generate mirror token: %w", err)
	}
	hash := domain.HashToken(token)
	patch := domain.MirrorPatch{TokenHash: &hash}
	now := h.now().UTC()
	preview := domain.ApplyMirrorPatch(m, patch, now)
	counts, err := h.artifactCounts(ctx)
	if err != nil {
		return fmt.Errorf("list artifact counts: %w", err)
	}
	audit := domain.AuditEntry{
		Actor:     actorFromRequest(c),
		Action:    "rotate_token",
		MirrorID:  id,
		Before:    marshalView(h.mirrorView(m, counts[id])),
		After:     marshalView(h.mirrorView(preview, counts[id])),
		CreatedAt: now,
	}
	updated, err := h.store.UpdateMirror(ctx, id, nil, patch, audit, now)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.NotFound("mirror_not_found", "mirror not found")
		}
		return fmt.Errorf("rotate mirror token: %w", err)
	}
	c.Response().Header().Set("ETag", revisionETag(updated.Revision))
	return writeJSON(c, http.StatusOK, mirrorResponse{
		Mirror: h.mirrorView(updated, counts[id]),
		Token:  token,
	})
}

func (h *Handler) adminDeleteMirror(c *echo.Context) error {
	ctx := c.Request().Context()
	id := c.Param("id")
	m, err := h.store.GetMirror(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return servicekit.NotFound("mirror_not_found", "mirror not found")
	}
	if err != nil {
		return fmt.Errorf("get mirror: %w", err)
	}
	counts, err := h.artifactCounts(ctx)
	if err != nil {
		return fmt.Errorf("list artifact counts: %w", err)
	}
	audit := domain.AuditEntry{
		Actor:     actorFromRequest(c),
		Action:    "delete_mirror",
		MirrorID:  id,
		Before:    marshalView(h.mirrorView(m, counts[id])),
		CreatedAt: h.now().UTC(),
	}
	if err := h.store.DeleteMirror(ctx, id, audit); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.NotFound("mirror_not_found", "mirror not found")
		}
		return fmt.Errorf("delete mirror: %w", err)
	}
	c.Response().WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) adminListMirrorArtifacts(c *echo.Context) error {
	ctx := c.Request().Context()
	id := c.Param("id")
	if _, err := h.store.GetMirror(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.NotFound("mirror_not_found", "mirror not found")
		}
		return fmt.Errorf("get mirror: %w", err)
	}
	rows, err := h.store.ListMirrorArtifacts(ctx, id)
	if err != nil {
		return fmt.Errorf("list mirror artifacts: %w", err)
	}
	views := make([]mirrorArtifactView, 0, len(rows))
	for _, row := range rows {
		view := mirrorArtifactView{
			ArtifactID: row.ArtifactID,
			Version:    row.Version,
			Filename:   row.Filename,
			State:      row.State,
			ReportedAt: row.ReportedAt.UTC(),
		}
		if row.PurgeRequestedAt != nil {
			t := row.PurgeRequestedAt.UTC()
			view.PurgeRequestedAt = &t
		}
		if row.PurgedAt != nil {
			t := row.PurgedAt.UTC()
			view.PurgedAt = &t
		}
		views = append(views, view)
	}
	return writeJSON(c, http.StatusOK, mirrorArtifactsResponse{MirrorID: id, Artifacts: views})
}

func (h *Handler) adminListPurges(c *echo.Context) error {
	ctx := c.Request().Context()
	items, err := h.store.ListPendingPurges(ctx)
	if err != nil {
		return fmt.Errorf("list pending purges: %w", err)
	}
	if items == nil {
		items = []domain.PendingPurge{}
	}
	for i := range items {
		items[i].PurgeRequestedAt = items[i].PurgeRequestedAt.UTC()
		items[i].ReportedAt = items[i].ReportedAt.UTC()
	}
	return writeJSON(c, http.StatusOK, pendingPurgeListResponse{Items: items})
}

func (h *Handler) adminListAudit(c *echo.Context) error {
	ctx := c.Request().Context()
	mirrorID := strings.TrimSpace(c.QueryParam("mirror_id"))
	limit := 100
	if raw := strings.TrimSpace(c.QueryParam("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			return servicekit.BadRequest("invalid_limit", "limit must be an integer between 1 and 500")
		}
		limit = n
	}
	entries, err := h.store.ListAudit(ctx, mirrorID, limit)
	if err != nil {
		return fmt.Errorf("list audit entries: %w", err)
	}
	items := make([]domain.AuditEntry, 0, len(entries))
	for _, entry := range entries {
		entry.CreatedAt = entry.CreatedAt.UTC()
		items = append(items, entry)
	}
	return writeJSON(c, http.StatusOK, auditListResponse{Items: items})
}
