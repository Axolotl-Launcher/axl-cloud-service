// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/rollout"
	"github.com/labstack/echo/v5"
)

type updateArtifact struct {
	ID                 string `json:"id"`
	Kind               string `json:"kind"`
	Platform           string `json:"platform"`
	Arch               string `json:"arch"`
	Filename           string `json:"filename"`
	SizeBytes          int64  `json:"size_bytes"`
	SHA256             string `json:"sha256"`
	Signature          string `json:"signature,omitempty"`
	URL                string `json:"url"`
	DownloadResolveURL string `json:"download_resolve_url,omitempty"`
}

type updateRecommendation struct {
	Version         string           `json:"version"`
	Title           string           `json:"title"`
	Notes           string           `json:"notes"`
	SizeBytes       int64            `json:"size_bytes"`
	UpgradeMethod   string           `json:"upgrade_method"`
	InstructionsURL string           `json:"instructions_url,omitempty"`
	UpgradeHint     string           `json:"upgrade_hint,omitempty"`
	Artifacts       []updateArtifact `json:"artifacts"`
	PublishedAt     string           `json:"published_at"`
}

type repairBlock struct {
	Available         bool   `json:"available"`
	Message           string `json:"message"`
	HelpURL           string `json:"help_url,omitempty"`
	ManualDownloadURL string `json:"manual_download_url,omitempty"`
}

type updateCheckResponse struct {
	CurrentVersion string                    `json:"current_version"`
	Channel        string                    `json:"channel"`
	Recommended    *updateRecommendation     `json:"recommended"`
	ForceUpdate    bool                      `json:"force_update"`
	Repair         *repairBlock              `json:"repair"`
	Notices        []domain.RevocationNotice `json:"notices"`
	Revision       string                    `json:"revision"`
	CheckedAt      string                    `json:"checked_at"`
}

type recheckResponse struct {
	Installable    bool                      `json:"installable"`
	Reason         string                    `json:"reason,omitempty"`
	Recommendation *updateRecommendation     `json:"recommendation"`
	Notices        []domain.RevocationNotice `json:"notices"`
	CheckedAt      string                    `json:"checked_at"`
}

type noticesResponse struct {
	Notices []domain.RevocationNotice `json:"notices"`
}

func (h *Handler) loadCatalog(ctx context.Context) (rollout.Catalog, error) {
	channels, err := h.store.ListChannels(ctx)
	if err != nil {
		return rollout.Catalog{}, err
	}
	versions, err := h.store.ListVersions(ctx)
	if err != nil {
		return rollout.Catalog{}, err
	}
	plans, err := h.store.ListAllPlans(ctx)
	if err != nil {
		return rollout.Catalog{}, err
	}
	mins, err := h.store.ListMinSupported(ctx)
	if err != nil {
		return rollout.Catalog{}, err
	}
	return rollout.NewCatalog(channels, versions, plans, mins), nil
}

func (h *Handler) artifactURL(version, filename string) string {
	return h.opts.PublicDistBaseURL + "/" + version + "/" + filename
}

func (h *Handler) toUpdateArtifact(ctx rollout.ClientContext, version string, a domain.Artifact) updateArtifact {
	platform := a.Platform
	if !domain.ValidPlatform(platform) {
		platform = ctx.Platform
	}
	arch := a.Architecture
	if !domain.ValidArch(arch) {
		arch = ctx.Arch
	}
	out := updateArtifact{
		ID:        a.ID,
		Kind:      a.Kind,
		Platform:  platform,
		Arch:      arch,
		Filename:  a.Filename,
		SizeBytes: a.SizeBytes,
		SHA256:    a.SHA256,
		URL:       h.artifactURL(version, a.Filename),
	}
	if a.Signature != nil {
		out.Signature = *a.Signature
	}
	if h.opts.MirrorsPublicBaseURL != "" {
		out.DownloadResolveURL = h.opts.MirrorsPublicBaseURL + "/v1/downloads/resolve?artifact_id=" + url.QueryEscape(a.ID)
	}
	return out
}

func (h *Handler) toUpdateRecommendation(ctx rollout.ClientContext, rec *rollout.Recommendation) *updateRecommendation {
	if rec == nil {
		return nil
	}
	out := &updateRecommendation{
		Version:         rec.Version,
		Title:           rec.Title,
		Notes:           rec.Notes,
		SizeBytes:       rec.SizeBytes,
		UpgradeMethod:   rec.UpgradeMethod,
		InstructionsURL: rec.InstructionsURL,
		UpgradeHint:     rec.UpgradeHint,
		Artifacts:       make([]updateArtifact, 0, len(rec.Artifacts)),
		PublishedAt:     rec.PublishedAt.UTC().Format(time.RFC3339Nano),
	}
	for _, a := range rec.Artifacts {
		out.Artifacts = append(out.Artifacts, h.toUpdateArtifact(ctx, rec.Version, a))
	}
	return out
}

func toRepairBlock(r *rollout.RepairBlock) *repairBlock {
	if r == nil {
		return nil
	}
	return &repairBlock{
		Available:         r.Available,
		Message:           r.Message,
		HelpURL:           r.HelpURL,
		ManualDownloadURL: r.ManualDownloadURL,
	}
}

func (h *Handler) v1Check(c *echo.Context) error {
	cat, err := h.loadCatalog(c.Request().Context())
	if err != nil {
		return err
	}
	val := validateFullContext(c.Request().Header, cat.Channels)
	if !val.ok() {
		return writeClientContextError(c, val.missing, val.invalid)
	}
	res, err := rollout.Resolve(val.ctx, cat, h.now(), h.opts.HelpURL)
	if err != nil {
		if errors.Is(err, rollout.ErrUnknownChannel) {
			return writeClientContextError(c, []string{}, []InvalidField{{Field: HeaderChannel, Reason: "unknown channel"}})
		}
		if errors.Is(err, rollout.ErrInvalidVersion) {
			return writeClientContextError(c, []string{}, []InvalidField{{Field: HeaderVersion, Reason: "must be a strict SemVer 2.0.0 version"}})
		}
		return err
	}
	body := updateCheckResponse{
		CurrentVersion: val.ctx.CurrentVersion,
		Channel:        res.Channel,
		Recommended:    h.toUpdateRecommendation(val.ctx, res.Recommended),
		ForceUpdate:    res.ForceUpdate,
		Repair:         toRepairBlock(res.Repair),
		Notices:        res.Notices,
		Revision:       res.Revision,
		CheckedAt:      res.CheckedAt.UTC().Format(time.RFC3339Nano),
	}
	if body.Notices == nil {
		body.Notices = []domain.RevocationNotice{}
	}
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Vary", "X-Axl-Source, X-Axl-Version, X-Axl-Channel, X-Axl-Platform, X-Axl-Arch, X-Axl-Package-Kind, X-Axl-Install-Id, X-Axl-Priority, Accept-Language")
	return writeJSON(c, http.StatusOK, body)
}

type recheckRequest struct {
	TargetVersion  string
	ArtifactSHA256 string
}

func parseRecheckBody(data []byte, val *contextValidation) recheckRequest {
	var req recheckRequest
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		val.addMissing("target_version")
		val.addMissing("artifact_sha256")
		return req
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		val.addInvalid("body", "request body must be a JSON object")
		return req
	}
	if raw, ok := obj["target_version"]; !ok || strings.TrimSpace(string(raw)) == "null" {
		val.addMissing("target_version")
	} else {
		if s, ok := rawStringField(raw); !ok || strings.TrimSpace(s) == "" {
			if !ok {
				val.addInvalid("target_version", "must be a string")
			} else {
				val.addMissing("target_version")
			}
		} else {
			s = strings.TrimSpace(s)
			if len(s) > 64 || !domain.ValidVersion(s) {
				val.addInvalid("target_version", "must be a strict SemVer 2.0.0 version")
			} else {
				req.TargetVersion = s
			}
		}
	}
	if raw, ok := obj["artifact_sha256"]; !ok || strings.TrimSpace(string(raw)) == "null" {
		val.addMissing("artifact_sha256")
	} else if s, ok := rawStringField(raw); !ok {
		val.addInvalid("artifact_sha256", "must be a string")
	} else if strings.TrimSpace(s) == "" {
		val.addMissing("artifact_sha256")
	} else if !domain.LowerHashValid(strings.TrimSpace(s)) {
		val.addInvalid("artifact_sha256", "must be a lowercase 64-character SHA-256 hex digest")
	} else {
		req.ArtifactSHA256 = strings.TrimSpace(s)
	}
	return req
}

func (h *Handler) v1Recheck(c *echo.Context) error {
	cat, err := h.loadCatalog(c.Request().Context())
	if err != nil {
		return err
	}
	val := validateFullContext(c.Request().Header, cat.Channels)
	data, bodyErr := readLimitedBody(c, 64*1024)
	if bodyErr != nil {
		return bodyErr
	}
	req := parseRecheckBody(data, &val)
	if len(val.missing) > 0 || len(val.invalid) > 0 {
		return writeClientContextError(c, val.missing, val.invalid)
	}
	res, err := rollout.Resolve(val.ctx, cat, h.now(), h.opts.HelpURL)
	if err != nil {
		return err
	}
	installable, reason := rollout.Recheck(res, val.ctx, cat, req.TargetVersion, req.ArtifactSHA256)
	body := recheckResponse{
		Installable:    installable,
		Reason:         reason,
		Recommendation: h.toUpdateRecommendation(val.ctx, res.Recommended),
		Notices:        res.Notices,
		CheckedAt:      res.CheckedAt.UTC().Format(time.RFC3339Nano),
	}
	if body.Notices == nil {
		body.Notices = []domain.RevocationNotice{}
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, body)
}

func (h *Handler) v1Notices(c *echo.Context) error {
	cat, err := h.loadCatalog(c.Request().Context())
	if err != nil {
		return err
	}
	val := validateNoticesContext(c.Request().Header, cat.Channels)
	if !val.ok() {
		return writeClientContextError(c, val.missing, val.invalid)
	}
	notices := []domain.RevocationNotice{}
	if v, ok := cat.Versions[val.ctx.CurrentVersion]; ok {
		if notice, ok := domain.RevocationNoticeFor(v); ok {
			notices = append(notices, notice)
		}
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, noticesResponse{Notices: notices})
}
