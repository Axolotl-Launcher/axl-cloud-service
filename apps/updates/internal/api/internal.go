// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/rollout"
	"github.com/labstack/echo/v5"
)

type internalResolveRequest struct {
	Version     *string `json:"version"`
	Channel     *string `json:"channel"`
	Platform    *string `json:"platform"`
	Arch        *string `json:"arch"`
	PackageKind *string `json:"package_kind"`
	InstallID   *string `json:"install_id"`
	Priority    *bool   `json:"priority"`
	Source      *string `json:"source"`
}

type internalResolveResponse struct {
	Channel     string                    `json:"channel"`
	Recommended *updateRecommendation     `json:"recommended"`
	ForceUpdate bool                      `json:"force_update"`
	Repair      *repairBlock              `json:"repair"`
	Notices     []domain.RevocationNotice `json:"notices"`
	Revision    string                    `json:"revision"`
	CheckedAt   string                    `json:"checked_at"`
}

func (h *Handler) internalResolve(c *echo.Context) error {
	data, apiErr := readLimitedBody(c, 64*1024)
	if apiErr != nil {
		return apiErr
	}
	var req internalResolveRequest
	if len(strings.TrimSpace(string(data))) == 0 {
		return errAPI(http.StatusBadRequest, "invalid_request", "Request body is required.")
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_request", "Request body must be a JSON object.")
	}
	cat, err := h.loadCatalog(c.Request().Context())
	if err != nil {
		return err
	}
	missing := []string{}
	invalid := []InvalidField{}
	ctx := rollout.ClientContext{Source: "internal", Priority: false}
	reqStr := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	if v := reqStr(req.Version); v == "" {
		missing = append(missing, "version")
	} else if utf8.RuneCountInString(v) > 64 || !domain.ValidVersion(v) {
		invalid = append(invalid, InvalidField{Field: "version", Reason: "must be a strict SemVer 2.0.0 version"})
	} else {
		ctx.CurrentVersion = v
	}
	if ch := reqStr(req.Channel); ch == "" {
		missing = append(missing, "channel")
	} else {
		canonical := domain.NormalizeChannel(ch)
		if _, ok := cat.Channels[canonical]; !ok {
			invalid = append(invalid, InvalidField{Field: "channel", Reason: "unknown channel"})
		} else {
			ctx.Channel = canonical
		}
	}
	if p := reqStr(req.Platform); p == "" {
		missing = append(missing, "platform")
	} else if !domain.ValidPlatform(p) {
		invalid = append(invalid, InvalidField{Field: "platform", Reason: "must be one of windows, linux, darwin"})
	} else {
		ctx.Platform = p
	}
	if req.Arch != nil {
		a := strings.TrimSpace(*req.Arch)
		if a != "" {
			if !domain.ValidArch(a) {
				invalid = append(invalid, InvalidField{Field: "arch", Reason: "must be one of x86_64, aarch64"})
			} else {
				ctx.Arch = a
			}
		}
	}
	if pk := reqStr(req.PackageKind); pk == "" {
		missing = append(missing, "package_kind")
	} else if utf8.RuneCountInString(pk) > 64 {
		invalid = append(invalid, InvalidField{Field: "package_kind", Reason: "must be at most 64 characters"})
	} else {
		ctx.PackageKind = pk
	}
	if id := reqStr(req.InstallID); id == "" {
		missing = append(missing, "install_id")
	} else if !validInstallID(id) {
		invalid = append(invalid, InvalidField{Field: "install_id", Reason: "must be 1-128 characters drawn from letters, digits, '.', '_', ':' or '-'"})
	} else {
		ctx.InstallID = id
	}
	if req.Priority != nil {
		ctx.Priority = *req.Priority
	}
	if req.Source != nil {
		src := strings.TrimSpace(*req.Source)
		if src != "" {
			if utf8.RuneCountInString(src) > 64 {
				invalid = append(invalid, InvalidField{Field: "source", Reason: "must be at most 64 characters"})
			} else {
				ctx.Source = src
			}
		}
	}
	if len(missing) > 0 || len(invalid) > 0 {
		return writeClientContextError(c, missing, invalid)
	}
	res, err := rollout.Resolve(ctx, cat, h.now(), h.opts.HelpURL)
	if err != nil {
		return err
	}
	body := internalResolveResponse{
		Channel:     res.Channel,
		Recommended: h.toUpdateRecommendation(ctx, res.Recommended),
		ForceUpdate: res.ForceUpdate,
		Repair:      toRepairBlock(res.Repair),
		Notices:     res.Notices,
		Revision:    res.Revision,
		CheckedAt:   res.CheckedAt.UTC().Format(time.RFC3339Nano),
	}
	if body.Notices == nil {
		body.Notices = []domain.RevocationNotice{}
	}
	return writeJSON(c, http.StatusOK, body)
}

type internalArtifact struct {
	ID              string     `json:"id"`
	Version         string     `json:"version"`
	Filename        string     `json:"filename"`
	SizeBytes       int64      `json:"size_bytes"`
	SHA256          string     `json:"sha256"`
	Signature       string     `json:"signature,omitempty"`
	Platform        string     `json:"platform"`
	TargetPlatforms []string   `json:"target_platforms,omitempty"`
	Arch            string     `json:"arch"`
	PackageKind     string     `json:"package_kind"`
	Kind            string     `json:"kind"`
	Roles           []string   `json:"roles"`
	Ready           bool       `json:"ready"`
	Revoked         bool       `json:"revoked"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	URLOrigin       string     `json:"url_origin"`
	URLGitHub       *string    `json:"url_github"`
}

func escapePathSegment(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func (h *Handler) toInternalArtifact(v domain.Version, a domain.Artifact) internalArtifact {
	out := internalArtifact{
		ID:          a.ID,
		Version:     v.Version,
		Filename:    a.Filename,
		SizeBytes:   a.SizeBytes,
		SHA256:      a.SHA256,
		Platform:    a.Platform,
		Arch:        a.Architecture,
		PackageKind: a.Kind,
		Kind:        a.Kind,
		Roles:       append([]string(nil), a.Roles...),
		Ready:       a.Ready,
		Revoked:     v.Status == domain.StatusRevoked,
		URLOrigin:   h.artifactURL(v.Version, a.Filename),
	}
	if a.Signature != nil && strings.TrimSpace(*a.Signature) != "" {
		out.Signature = *a.Signature
	}
	if len(a.TargetPlatforms) > 0 {
		out.TargetPlatforms = append([]string(nil), a.TargetPlatforms...)
	}
	if out.Roles == nil {
		out.Roles = []string{}
	}
	if v.PublishedAt != nil {
		t := v.PublishedAt.UTC()
		out.PublishedAt = &t
	}
	if v.ReleaseTag != nil && strings.TrimSpace(*v.ReleaseTag) != "" {
		tag := strings.TrimSpace(*v.ReleaseTag)
		link := "https://github.com/" + h.opts.GitHubRepo + "/releases/download/" + escapePathSegment(tag) + "/" + escapePathSegment(a.Filename)
		out.URLGitHub = &link
	}
	return out
}

func internalArtifactVisible(v domain.Version) bool {
	return v.Status == domain.StatusPending || v.Status == domain.StatusPublished || v.Status == domain.StatusRevoked
}

func (h *Handler) internalArtifacts(c *echo.Context) error {
	versions, err := h.store.ListVersions(c.Request().Context())
	if err != nil {
		return err
	}
	sortVersionsDesc(versions)
	items := []internalArtifact{}
	for _, v := range versions {
		if !internalArtifactVisible(v) {
			continue
		}
		for _, a := range v.Artifacts {
			if !a.IsPublic {
				continue
			}
			items = append(items, h.toInternalArtifact(v, a))
		}
	}
	return writeJSON(c, http.StatusOK, struct {
		Artifacts []internalArtifact `json:"artifacts"`
	}{Artifacts: items})
}

func (h *Handler) internalArtifact(c *echo.Context) error {
	id := c.Param("id")
	versions, err := h.store.ListVersions(c.Request().Context())
	if err != nil {
		return err
	}
	sortVersionsDesc(versions)
	for _, v := range versions {
		if !internalArtifactVisible(v) {
			continue
		}
		for _, a := range v.Artifacts {
			if a.ID == id && a.IsPublic {
				return writeJSON(c, http.StatusOK, struct {
					Artifact internalArtifact `json:"artifact"`
				}{Artifact: h.toInternalArtifact(v, a)})
			}
		}
	}
	return errAPI(http.StatusNotFound, "artifact_not_found", "Artifact does not exist.")
}
