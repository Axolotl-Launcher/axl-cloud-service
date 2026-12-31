// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

const (
	maxReportsPerRequest = 1000
	maxReportErrorLength = 1024
)

// artifactReportInput is one per-artifact state report. It is accepted both
// inside the additive `artifacts` extension of the heartbeat request and in
// the dedicated POST /v1/mirror-agent/artifacts extension endpoint.
type artifactReportInput struct {
	ArtifactID string `json:"artifact_id"`
	State      string `json:"state"`
	Version    string `json:"version,omitempty"`
	Filename   string `json:"filename,omitempty"`
	SizeBytes  *int64 `json:"size_bytes,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Error      string `json:"error,omitempty"`
}

type reportOutcome struct {
	catalog   []catalog.Artifact
	catalogOK bool
	reports   []domain.ArtifactReport
}

func (h *Handler) mirrorAgentManifest(c *echo.Context) error {
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")
	mirror, apiErr := mirrorFromContext(c)
	if apiErr != nil {
		return apiErr
	}
	ctx := c.Request().Context()
	now := h.now().UTC()
	if err := h.store.TouchMirrorSeen(ctx, mirror.ID, now); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		return fmt.Errorf("touch mirror last_seen: %w", err)
	}
	artifacts, err := h.opts.Catalog.ListArtifacts(ctx)
	if err != nil {
		hdr.Set("Retry-After", itoa(h.opts.RetryAfterSeconds))
		return servicekit.ServiceUnavailable("artifact_catalog_unavailable", "artifact catalog is temporarily unavailable")
	}
	desired, desiredIDs := buildDesiredArtifacts(artifacts)
	rows, err := h.store.ListMirrorArtifacts(ctx, mirror.ID)
	if err != nil {
		return fmt.Errorf("list mirror artifacts: %w", err)
	}
	purgeIDs, toMark := purgeCandidates(rows, desiredIDs)
	if len(toMark) > 0 {
		if err := h.store.RequestPurge(ctx, mirror.ID, toMark, now); err != nil {
			return fmt.Errorf("request purge: %w", err)
		}
	}
	manifest, err := signMirrorManifest(h.opts.ManifestKey, h.opts.ManifestKeyID, now, desired, purgeIDs)
	if err != nil {
		return fmt.Errorf("sign mirror manifest: %w", err)
	}
	return writeJSON(c, http.StatusOK, manifest)
}

type heartbeatRequest struct {
	AgentVersion    string                `json:"agent_version"`
	CapacityBytes   *int64                `json:"capacity_bytes"`
	UsedBytes       *int64                `json:"used_bytes"`
	ArtifactsSynced *int                  `json:"artifacts_synced"`
	Artifacts       []artifactReportInput `json:"artifacts"`
}

type heartbeatResponse struct {
	ServerTime               time.Time `json:"server_time"`
	Acknowledged             bool      `json:"acknowledged"`
	HeartbeatIntervalSeconds int       `json:"heartbeat_interval_seconds"`
	DesiredRevision          string    `json:"desired_revision,omitempty"`
}

func (h *Handler) mirrorAgentHeartbeat(c *echo.Context) error {
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")
	mirror, apiErr := mirrorFromContext(c)
	if apiErr != nil {
		return apiErr
	}
	body, err := readBody(c)
	if err != nil {
		return servicekit.BadRequest("invalid_heartbeat", "request body is required")
	}
	var req heartbeatRequest
	if err := decodeStrict(body, &req); err != nil {
		return servicekit.BadRequest("invalid_heartbeat", "heartbeat body is not valid JSON for the schema")
	}
	agentVersion := strings.TrimSpace(req.AgentVersion)
	if agentVersion == "" || utf8.RuneCountInString(agentVersion) > 64 {
		return servicekit.BadRequest("invalid_heartbeat", "agent_version is required and must be at most 64 characters")
	}
	if req.CapacityBytes != nil && *req.CapacityBytes < 0 {
		return servicekit.BadRequest("invalid_heartbeat", "capacity_bytes must be non-negative")
	}
	if req.UsedBytes != nil && *req.UsedBytes < 0 {
		return servicekit.BadRequest("invalid_heartbeat", "used_bytes must be non-negative")
	}
	if req.ArtifactsSynced != nil && *req.ArtifactsSynced < 0 {
		return servicekit.BadRequest("invalid_heartbeat", "artifacts_synced must be non-negative")
	}
	var reports []artifactReportInput
	if req.Artifacts != nil {
		var reportErr *servicekit.APIError
		reports, reportErr = validateArtifactReports(req.Artifacts)
		if reportErr != nil {
			return reportErr
		}
	}

	ctx := c.Request().Context()
	now := h.now().UTC()
	if _, err := h.store.RecordHeartbeat(ctx, mirror.ID, now, agentVersion, req.CapacityBytes, req.UsedBytes); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		return fmt.Errorf("record heartbeat: %w", err)
	}

	catalogAll, catErr := h.opts.Catalog.ListArtifacts(ctx)
	catOK := catErr == nil
	if len(reports) > 0 {
		if _, err := h.applyArtifactReports(ctx, mirror.ID, reports, catalogAll, catOK, now); err != nil {
			return err
		}
	}
	resp := heartbeatResponse{
		ServerTime:               now,
		Acknowledged:             true,
		HeartbeatIntervalSeconds: h.opts.HeartbeatIntervalSeconds,
	}
	if catOK {
		rows, err := h.store.ListMirrorArtifacts(ctx, mirror.ID)
		if err != nil {
			return fmt.Errorf("list mirror artifacts: %w", err)
		}
		desired, desiredIDs := buildDesiredArtifacts(catalogAll)
		purgeIDs, _ := purgeCandidates(rows, desiredIDs)
		revision, err := manifestRevision(desired, purgeIDs)
		if err == nil {
			resp.DesiredRevision = revision
		}
	}
	return writeJSON(c, http.StatusOK, resp)
}

type artifactsReportRequest struct {
	Artifacts []artifactReportInput `json:"artifacts"`
}

type artifactsReportResponse struct {
	ServerTime   time.Time `json:"server_time"`
	Acknowledged bool      `json:"acknowledged"`
	Reported     int       `json:"reported"`
}

// mirrorAgentArtifacts records per-artifact availability independently of the
// contract heartbeat document. It is an additive extension endpoint.
func (h *Handler) mirrorAgentArtifacts(c *echo.Context) error {
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")
	mirror, apiErr := mirrorFromContext(c)
	if apiErr != nil {
		return apiErr
	}
	body, err := readBody(c)
	if err != nil {
		return servicekit.BadRequest("invalid_artifact_report", "request body is required")
	}
	var req artifactsReportRequest
	if err := decodeStrict(body, &req); err != nil {
		return servicekit.BadRequest("invalid_artifact_report", "artifact report body is not valid JSON for the schema")
	}
	if req.Artifacts == nil {
		return servicekit.BadRequest("invalid_artifact_report", "artifacts is required")
	}
	reports, reportErr := validateArtifactReports(req.Artifacts)
	if reportErr != nil {
		return reportErr
	}
	ctx := c.Request().Context()
	now := h.now().UTC()
	if err := h.store.TouchMirrorSeen(ctx, mirror.ID, now); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return servicekit.Unauthorized("unauthorized", "missing or invalid mirror token")
		}
		return fmt.Errorf("touch mirror last_seen: %w", err)
	}
	catalogAll, catErr := h.opts.Catalog.ListArtifacts(ctx)
	if _, err := h.applyArtifactReports(ctx, mirror.ID, reports, catalogAll, catErr == nil, now); err != nil {
		return err
	}
	return writeJSON(c, http.StatusOK, artifactsReportResponse{
		ServerTime:   now,
		Acknowledged: true,
		Reported:     len(reports),
	})
}

func (h *Handler) applyArtifactReports(ctx context.Context, mirrorID string, reports []artifactReportInput, catalogAll []catalog.Artifact, catOK bool, now time.Time) ([]domain.ArtifactReport, error) {
	existing, err := h.store.ListMirrorArtifacts(ctx, mirrorID)
	if err != nil {
		return nil, fmt.Errorf("list mirror artifacts: %w", err)
	}
	resolved := resolveArtifactReports(reports, existing, catalogAll, catOK)
	if err := h.store.UpsertMirrorArtifacts(ctx, mirrorID, resolved, now); err != nil {
		return nil, fmt.Errorf("upsert mirror artifacts: %w", err)
	}
	return resolved, nil
}

func resolveArtifactReports(inputs []artifactReportInput, existing []domain.MirrorArtifact, catalogAll []catalog.Artifact, catOK bool) []domain.ArtifactReport {
	catByID := make(map[string]catalog.Artifact, len(catalogAll))
	desiredIDs := map[string]bool{}
	if catOK {
		for _, a := range catalogAll {
			catByID[a.ID] = a
			if a.Ready && !a.Revoked {
				desiredIDs[a.ID] = true
			}
		}
	}
	existingByID := make(map[string]domain.MirrorArtifact, len(existing))
	for _, row := range existing {
		existingByID[row.ArtifactID] = row
	}
	out := make([]domain.ArtifactReport, 0, len(inputs))
	for _, in := range inputs {
		version, filename := in.Version, in.Filename
		if a, ok := catByID[in.ArtifactID]; ok {
			version = a.Version
			filename = a.Filename
		} else if ex, ok := existingByID[in.ArtifactID]; ok {
			if version == "" {
				version = ex.Version
			}
			if filename == "" {
				filename = ex.Filename
			}
		}
		out = append(out, domain.ArtifactReport{
			ArtifactID: in.ArtifactID,
			State:      in.State,
			Version:    version,
			Filename:   filename,
			ClearPurge: catOK && desiredIDs[in.ArtifactID] && in.State != domain.StatePurged,
		})
	}
	return out
}

func validateArtifactReports(in []artifactReportInput) ([]artifactReportInput, *servicekit.APIError) {
	if len(in) > maxReportsPerRequest {
		return nil, servicekit.BadRequest("invalid_artifact_report", fmt.Sprintf("at most %d artifact reports are allowed per request", maxReportsPerRequest))
	}
	out := make([]artifactReportInput, 0, len(in))
	index := map[string]int{}
	for _, raw := range in {
		id := strings.TrimSpace(raw.ArtifactID)
		if id == "" || len(id) > 128 {
			return nil, servicekit.BadRequest("invalid_artifact_report", "each report requires an artifact_id of at most 128 characters")
		}
		state := strings.TrimSpace(raw.State)
		if !domain.ValidState(state) {
			return nil, servicekit.BadRequest("invalid_artifact_report", "artifact state must be one of available, pending, failed or purged")
		}
		version := strings.TrimSpace(raw.Version)
		filename := strings.TrimSpace(raw.Filename)
		if len(version) > 128 || len(filename) > 255 {
			return nil, servicekit.BadRequest("invalid_artifact_report", "artifact version or filename is too long")
		}
		if raw.SizeBytes != nil && *raw.SizeBytes < 0 {
			return nil, servicekit.BadRequest("invalid_artifact_report", "size_bytes must be non-negative")
		}
		sha := strings.TrimSpace(raw.SHA256)
		if sha != "" && !validSHA256Hex(sha) {
			return nil, servicekit.BadRequest("invalid_artifact_report", "sha256 must be 64 lowercase hexadecimal characters")
		}
		if utf8.RuneCountInString(raw.Error) > maxReportErrorLength {
			return nil, servicekit.BadRequest("invalid_artifact_report", "error must be at most 1024 characters")
		}
		item := artifactReportInput{
			ArtifactID: id,
			State:      state,
			Version:    version,
			Filename:   filename,
			SizeBytes:  raw.SizeBytes,
			SHA256:     sha,
			Error:      raw.Error,
		}
		if idx, ok := index[id]; ok {
			out[idx] = item
			continue
		}
		index[id] = len(out)
		out = append(out, item)
	}
	return out, nil
}

func validSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}

type purgeAckRequest struct {
	ArtifactIDs []string   `json:"artifact_ids"`
	CompletedAt *time.Time `json:"completed_at"`
}

type purgeAckResponse struct {
	Acknowledged bool      `json:"acknowledged"`
	ServerTime   time.Time `json:"server_time"`
}

func (h *Handler) mirrorAgentPurgeAck(c *echo.Context) error {
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")
	mirror, apiErr := mirrorFromContext(c)
	if apiErr != nil {
		return apiErr
	}
	body, err := readBody(c)
	if err != nil {
		return servicekit.BadRequest("invalid_purge_ack", "request body is required")
	}
	var req purgeAckRequest
	if err := decodeStrict(body, &req); err != nil {
		return servicekit.BadRequest("invalid_purge_ack", "purge acknowledgement body is not valid JSON for the schema")
	}
	if req.ArtifactIDs == nil {
		return servicekit.BadRequest("invalid_purge_ack", "artifact_ids is required")
	}
	if len(req.ArtifactIDs) > maxReportsPerRequest {
		return servicekit.BadRequest("invalid_purge_ack", fmt.Sprintf("at most %d artifact ids are allowed per request", maxReportsPerRequest))
	}
	ids := make([]string, 0, len(req.ArtifactIDs))
	seen := map[string]bool{}
	for _, raw := range req.ArtifactIDs {
		id := strings.TrimSpace(raw)
		if id == "" || len(id) > 128 {
			return servicekit.BadRequest("invalid_purge_ack", "artifact_ids must contain non-empty identifiers of at most 128 characters")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	now := h.now().UTC()
	completedAt := now
	if req.CompletedAt != nil && !req.CompletedAt.IsZero() {
		completedAt = req.CompletedAt.UTC()
	}
	ctx := c.Request().Context()
	if err := h.store.PurgeAck(ctx, mirror.ID, ids, completedAt); err != nil {
		return fmt.Errorf("record purge acknowledgement: %w", err)
	}
	return writeJSON(c, http.StatusOK, purgeAckResponse{
		Acknowledged: true,
		ServerTime:   now,
	})
}
