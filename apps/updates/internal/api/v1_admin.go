// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

type artifactSummary struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Platform  string `json:"platform"`
	Arch      string `json:"arch"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature,omitempty"`
}

type versionSummary struct {
	Version     string            `json:"version"`
	Title       string            `json:"title"`
	Notes       string            `json:"notes"`
	Status      string            `json:"status"`
	Channels    []string          `json:"channels"`
	PublishedAt *time.Time        `json:"published_at"`
	RevokedAt   *time.Time        `json:"revoked_at"`
	Revision    int               `json:"revision"`
	Artifacts   []artifactSummary `json:"artifacts"`
}

type versionDetail struct {
	Version               string            `json:"version"`
	Title                 string            `json:"title"`
	Notes                 string            `json:"notes"`
	Status                string            `json:"status"`
	ForceUpdate           bool              `json:"force_update"`
	MinimumVersion        *string           `json:"minimum_version"`
	Channels              []string          `json:"channels"`
	PublishedAt           *time.Time        `json:"published_at"`
	RevokedAt             *time.Time        `json:"revoked_at"`
	Revision              int               `json:"revision"`
	Artifacts             []artifactSummary `json:"artifacts"`
	Plans                 []channelPlan     `json:"plans"`
	CreatedAt             time.Time         `json:"created_at"`
	UpdatedAt             time.Time         `json:"updated_at"`
	RevokeReason          *string           `json:"revoke_reason,omitempty"`
	RevocationTitle       *string           `json:"revocation_title,omitempty"`
	RevocationImpact      *string           `json:"revocation_impact,omitempty"`
	RevocationRemediation *string           `json:"revocation_remediation,omitempty"`
	RevocationAdvisoryURL *string           `json:"revocation_advisory_url,omitempty"`
	Tasks                 []releaseTaskDTO  `json:"tasks,omitempty"`
	Readiness             *versionReadiness `json:"readiness,omitempty"`
}

type channelPlan struct {
	Version        string    `json:"version"`
	Channel        string    `json:"channel"`
	Platform       string    `json:"platform"`
	PackageKind    string    `json:"package_kind"`
	NormalRateBP   int       `json:"normal_rate_bp"`
	PriorityRateBP int       `json:"priority_rate_bp"`
	Paused         bool      `json:"paused"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type minSupportedRule struct {
	Channel     string    `json:"channel"`
	Target      string    `json:"target"`
	MinVersion  string    `json:"min_version"`
	Revision    int       `json:"revision"`
	UpdatedAt   time.Time `json:"updated_at"`
	PackageKind string    `json:"package_kind,omitempty"`
}

type versionPage struct {
	Items      []versionSummary `json:"items"`
	NextCursor *string          `json:"next_cursor"`
}

func toArtifactSummary(a domain.Artifact) artifactSummary {
	s := artifactSummary{
		ID:        a.ID,
		Kind:      a.Kind,
		Platform:  a.Platform,
		Arch:      a.Architecture,
		Filename:  a.Filename,
		SizeBytes: a.SizeBytes,
		SHA256:    a.SHA256,
	}
	if a.Signature != nil {
		s.Signature = *a.Signature
	}
	return s
}

func toVersionSummary(v domain.Version) versionSummary {
	arts := make([]artifactSummary, 0, len(v.Artifacts))
	for _, a := range v.Artifacts {
		arts = append(arts, toArtifactSummary(a))
	}
	channels := append([]string(nil), v.Channels...)
	if channels == nil {
		channels = []string{}
	}
	return versionSummary{
		Version:     v.Version,
		Title:       v.Title,
		Notes:       v.Notes,
		Status:      v.Status,
		Channels:    channels,
		PublishedAt: utcTimePtr(v.PublishedAt),
		RevokedAt:   utcTimePtr(v.RevokedAt),
		Revision:    v.Revision,
		Artifacts:   arts,
	}
}

func toChannelPlan(p domain.Plan) channelPlan {
	return channelPlan{
		Version:        p.Version,
		Channel:        p.Channel,
		Platform:       p.Platform,
		PackageKind:    p.PackageKind,
		NormalRateBP:   p.NormalRateBP,
		PriorityRateBP: p.PriorityRateBP,
		Paused:         p.Paused,
		UpdatedAt:      p.UpdatedAt.UTC(),
	}
}

func revisionTag(revision int) string {
	return `"` + strconv.Itoa(revision) + `"`
}

func parseIfMatch(c *echo.Context) (int, *servicekit.APIError) {
	raw := strings.TrimSpace(c.Request().Header.Get("If-Match"))
	if raw == "" {
		return 0, errAPI(http.StatusBadRequest, "if_match_required", "If-Match header is required.")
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
		return 0, errAPI(http.StatusBadRequest, "if_match_invalid", "If-Match header must carry a numeric revision.")
	}
	return n, nil
}

func revisionConflict(current int) *servicekit.APIError {
	return servicekit.Conflict("revision_conflict", "Revision does not match the current revision.").
		WithDetails(map[string]any{"current_revision": current})
}

func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func (h *Handler) channelSet(ctx context.Context) (map[string]domain.Channel, error) {
	list, err := h.store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.Channel, len(list))
	for _, c := range list {
		out[c.Key] = c
	}
	return out, nil
}

func validateChannelList(channels []string, known map[string]domain.Channel) ([]string, string) {
	if len(channels) == 0 {
		return nil, "channels must contain at least one channel"
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(channels))
	for _, raw := range channels {
		c := domain.NormalizeChannel(raw)
		if c == "" {
			return nil, "channel must not be empty"
		}
		if _, ok := known[c]; !ok {
			return nil, "unknown channel " + strconv.Quote(c)
		}
		if seen[c] {
			return nil, "channels must be unique"
		}
		seen[c] = true
		out = append(out, c)
	}
	return out, ""
}

// --- create version ---

type artifactWrite struct {
	Kind              *string  `json:"kind"`
	Platform          *string  `json:"platform"`
	Arch              *string  `json:"arch"`
	Filename          *string  `json:"filename"`
	SizeBytes         *int64   `json:"size_bytes"`
	SHA256            *string  `json:"sha256"`
	Signature         *string  `json:"signature"`
	TargetPlatforms   []string `json:"target_platforms"`
	Variant           *string  `json:"variant"`
	DisplayName       *string  `json:"display_name"`
	SortOrder         *int     `json:"sort_order"`
	IsPublic          *bool    `json:"is_public"`
	SignatureFilename *string  `json:"signature_filename"`
	ContentType       *string  `json:"content_type"`
	Roles             []string `json:"roles"`
	InstallMethod     *string  `json:"install_method"`
	InstructionsURL   *string  `json:"instructions_url"`
	UpgradeHint       *string  `json:"upgrade_hint"`
	Ready             *bool    `json:"ready"`
}

type versionWrite struct {
	Version   *string         `json:"version"`
	Title     *string         `json:"title"`
	Notes     *string         `json:"notes"`
	Channels  *[]string       `json:"channels"`
	Artifacts []artifactWrite `json:"artifacts"`
}

func buildArtifactFromWrite(w artifactWrite, version string) (domain.Artifact, string) {
	if w.Kind == nil || w.Platform == nil || w.Arch == nil || w.Filename == nil || w.SizeBytes == nil || w.SHA256 == nil {
		return domain.Artifact{}, "artifact is missing a required field (kind, platform, arch, filename, size_bytes, sha256)"
	}
	kind := strings.TrimSpace(*w.Kind)
	if kind == "" || utf8.RuneCountInString(kind) > 32 {
		return domain.Artifact{}, "artifact kind must be 1-32 characters"
	}
	if !domain.ValidPlatform(*w.Platform) {
		return domain.Artifact{}, "artifact platform must be one of windows, linux, darwin"
	}
	if !domain.ValidArch(*w.Arch) {
		return domain.Artifact{}, "artifact arch must be one of x86_64, aarch64"
	}
	filename := *w.Filename
	if filename == "" || utf8.RuneCountInString(filename) > 255 || !domain.SafeFilename(filename) {
		return domain.Artifact{}, "artifact filename is invalid"
	}
	if *w.SizeBytes < 0 {
		return domain.Artifact{}, "artifact size_bytes must be zero or greater"
	}
	if !domain.LowerHashValid(*w.SHA256) {
		return domain.Artifact{}, "artifact sha256 must be a lowercase 64-character SHA-256 hex digest"
	}
	a := domain.Artifact{
		ID:              store.NewArtifactID(),
		Version:         version,
		Platform:        *w.Platform,
		Architecture:    *w.Arch,
		Kind:            kind,
		Filename:        filename,
		RelativePath:    "dist/" + version + "/" + filename,
		SizeBytes:       *w.SizeBytes,
		SHA256:          *w.SHA256,
		ContentType:     "application/octet-stream",
		IsPublic:        true,
		TargetPlatforms: append([]string(nil), w.TargetPlatforms...),
	}
	if a.TargetPlatforms == nil {
		a.TargetPlatforms = []string{}
	}
	for _, tp := range a.TargetPlatforms {
		if strings.TrimSpace(tp) == "" {
			return domain.Artifact{}, "artifact target_platforms must not contain empty values"
		}
	}
	if w.Signature != nil {
		if strings.TrimSpace(*w.Signature) == "" {
			return domain.Artifact{}, "artifact signature must not be empty when provided"
		}
		s := *w.Signature
		a.Signature = &s
	}
	if w.SignatureFilename != nil {
		s := *w.SignatureFilename
		a.SignatureFilename = &s
	}
	if w.Variant != nil {
		a.Variant = *w.Variant
	}
	if w.DisplayName != nil {
		a.DisplayName = *w.DisplayName
	}
	if w.SortOrder != nil {
		a.SortOrder = *w.SortOrder
	}
	if w.IsPublic != nil {
		a.IsPublic = *w.IsPublic
	}
	if w.ContentType != nil && strings.TrimSpace(*w.ContentType) != "" {
		a.ContentType = *w.ContentType
	}
	if w.Ready != nil {
		a.Ready = *w.Ready
	}
	if len(w.Roles) > 0 {
		seen := map[string]bool{}
		for _, r := range w.Roles {
			if !domain.ValidRole(r) {
				return domain.Artifact{}, "artifact roles must be a subset of updater, full, repair"
			}
			if !seen[r] {
				seen[r] = true
				a.Roles = append(a.Roles, r)
			}
		}
	}
	if len(a.Roles) == 0 {
		if kind == "updater" {
			a.Roles = []string{domain.RoleUpdater}
		} else {
			a.Roles = []string{domain.RoleFull}
		}
	}
	if w.InstallMethod != nil {
		if !domain.ValidInstallMethod(*w.InstallMethod) {
			return domain.Artifact{}, "artifact install_method must be one of in_app_updater, external_installer, system_managed"
		}
		a.InstallMethod = *w.InstallMethod
	} else {
		switch kind {
		case "updater":
			a.InstallMethod = domain.InstallMethodInApp
		case "system_managed":
			a.InstallMethod = domain.InstallMethodSystem
		default:
			a.InstallMethod = domain.InstallMethodExternal
		}
	}
	if w.InstructionsURL != nil && *w.InstructionsURL != "" {
		s := *w.InstructionsURL
		a.InstructionsURL = &s
	}
	if w.UpgradeHint != nil && *w.UpgradeHint != "" {
		s := *w.UpgradeHint
		a.UpgradeHint = &s
	}
	return a, ""
}

func (h *Handler) v1AdminCreateVersion(c *echo.Context) error {
	operator, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	data, apiErr := readLimitedBody(c, 1<<20)
	if apiErr != nil {
		return apiErr
	}
	var req versionWrite
	if err := decodeStrict(data, &req); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_version_document", "The version document is not valid JSON or contains unknown fields.")
	}
	if req.Version == nil || req.Title == nil || req.Notes == nil || req.Channels == nil {
		return errAPI(http.StatusBadRequest, "invalid_version_document", "version, title, notes and channels are required.")
	}
	version := strings.TrimSpace(*req.Version)
	if len(version) > 64 || !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	title := *req.Title
	if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > 200 {
		return errAPI(http.StatusBadRequest, "invalid_version_document", "title must be 1-200 characters.")
	}
	notes := *req.Notes
	if utf8.RuneCountInString(notes) > 20000 {
		return errAPI(http.StatusBadRequest, "invalid_version_document", "notes must be at most 20000 characters.")
	}
	known, err := h.channelSet(c.Request().Context())
	if err != nil {
		return err
	}
	channels, msg := validateChannelList(*req.Channels, known)
	if msg != "" {
		code := "invalid_version_document"
		if strings.HasPrefix(msg, "unknown channel") {
			code = "invalid_channel"
		}
		return errAPI(http.StatusBadRequest, code, msg)
	}
	artifacts := make([]domain.Artifact, 0, len(req.Artifacts))
	seenFiles := map[string]bool{}
	for _, aw := range req.Artifacts {
		a, msg := buildArtifactFromWrite(aw, version)
		if msg != "" {
			return errAPI(http.StatusBadRequest, "invalid_artifact", msg)
		}
		if seenFiles[a.Filename] {
			return errAPI(http.StatusBadRequest, "invalid_artifact", "duplicate artifact filename.")
		}
		seenFiles[a.Filename] = true
		artifacts = append(artifacts, a)
	}
	now := h.now()
	v := domain.Version{
		Version:   version,
		Title:     title,
		Notes:     notes,
		Status:    domain.StatusDraft,
		Revision:  1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	created, err := h.store.CreateVersion(c.Request().Context(), v, channels, artifacts)
	if errors.Is(err, store.ErrVersionExists) {
		return errAPI(http.StatusConflict, "version_exists", "A version with this version string or precedence already exists.")
	}
	if err != nil {
		return err
	}
	if err := h.appendAudit(c, operator, "create_version", created.Version, channels[0], "", nil, toVersionSummary(created)); err != nil {
		return err
	}
	hdr := c.Response().Header()
	hdr.Set("ETag", revisionTag(created.Revision))
	hdr.Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusCreated, toVersionSummary(created))
}

// --- list/get/patch ---

func (h *Handler) v1AdminListVersions(c *echo.Context) error {
	ctx := c.Request().Context()
	known, err := h.channelSet(ctx)
	if err != nil {
		return err
	}
	channelFilter := ""
	if raw := c.QueryParam("channel"); raw != "" {
		channelFilter = domain.NormalizeChannel(raw)
		if _, ok := known[channelFilter]; !ok {
			return errAPI(http.StatusBadRequest, "invalid_query", "channel is invalid.")
		}
	}
	platformFilter := c.QueryParam("platform")
	if platformFilter != "" && !domain.ValidPlatform(platformFilter) {
		return errAPI(http.StatusBadRequest, "invalid_query", "platform is invalid.")
	}
	statusFilter := c.QueryParam("status")
	if statusFilter != "" && !domain.ValidStatus(statusFilter) {
		return errAPI(http.StatusBadRequest, "invalid_query", "status is invalid.")
	}
	versionFilter := c.QueryParam("version")
	limit := 20
	if raw := c.QueryParam("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			return errAPI(http.StatusBadRequest, "invalid_query", "limit must be an integer between 1 and 100.")
		}
		limit = n
	}
	cursorVersion := ""
	if raw := c.QueryParam("cursor"); raw != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || len(decoded) == 0 {
			return errAPI(http.StatusBadRequest, "invalid_cursor", "cursor is invalid.")
		}
		cursorVersion = string(decoded)
	}
	versions, err := h.store.ListVersions(ctx)
	if err != nil {
		return err
	}
	sortVersionsDesc(versions)
	filtered := make([]domain.Version, 0, len(versions))
	for _, v := range versions {
		if versionFilter != "" && v.Version != versionFilter {
			continue
		}
		if statusFilter != "" && v.Status != statusFilter {
			continue
		}
		if channelFilter != "" {
			found := false
			for _, ch := range v.Channels {
				if ch == channelFilter {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if platformFilter != "" {
			found := false
			for _, a := range v.Artifacts {
				if a.Platform == platformFilter {
					found = true
					break
				}
				for _, tp := range a.TargetPlatforms {
					if tp == platformFilter || strings.HasPrefix(tp, platformFilter+"-") {
						found = true
						break
					}
				}
				if found {
					break
				}
			}
			if !found {
				continue
			}
		}
		filtered = append(filtered, v)
	}
	start := 0
	if cursorVersion != "" {
		found := false
		for i, v := range filtered {
			if v.Version == cursorVersion {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			return errAPI(http.StatusBadRequest, "invalid_cursor", "cursor is invalid.")
		}
	}
	end := start + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	if start > len(filtered) {
		start = len(filtered)
	}
	items := make([]versionSummary, 0, end-start)
	for _, v := range filtered[start:end] {
		items = append(items, toVersionSummary(v))
	}
	var nextCursor *string
	if end < len(filtered) && end > start {
		encoded := base64.RawURLEncoding.EncodeToString([]byte(filtered[end-1].Version))
		nextCursor = &encoded
	}
	return writeJSON(c, http.StatusOK, versionPage{Items: items, NextCursor: nextCursor})
}

func (h *Handler) v1AdminGetVersion(c *echo.Context) error {
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	ctx := c.Request().Context()
	v, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	plans, err := h.store.ListPlans(ctx, version)
	if err != nil {
		return err
	}
	planDTOs := make([]channelPlan, 0, len(plans))
	for _, p := range plans {
		planDTOs = append(planDTOs, toChannelPlan(p))
	}
	tasks, err := h.store.ListReleaseTasks(ctx, version)
	if err != nil {
		return err
	}
	readiness := computeReadiness(v, tasks)
	summary := toVersionSummary(v)
	detail := versionDetail{
		Version:               summary.Version,
		Title:                 summary.Title,
		Notes:                 summary.Notes,
		Status:                summary.Status,
		ForceUpdate:           v.ForceUpdate,
		MinimumVersion:        v.MinimumVersion,
		Channels:              summary.Channels,
		PublishedAt:           summary.PublishedAt,
		RevokedAt:             summary.RevokedAt,
		Revision:              summary.Revision,
		Artifacts:             summary.Artifacts,
		Plans:                 planDTOs,
		CreatedAt:             v.CreatedAt.UTC(),
		UpdatedAt:             v.UpdatedAt.UTC(),
		RevokeReason:          v.RevokeReason,
		RevocationTitle:       v.RevocationTitle,
		RevocationImpact:      v.RevocationImpact,
		RevocationRemediation: v.RevocationRemediation,
		RevocationAdvisoryURL: v.RevocationAdvisoryURL,
		Tasks:                 toReleaseTaskDTOs(tasks),
		Readiness:             &readiness,
	}
	c.Response().Header().Set("ETag", revisionTag(v.Revision))
	return writeJSON(c, http.StatusOK, detail)
}

type versionUpdate struct {
	Title     *string         `json:"title"`
	Notes     *string         `json:"notes"`
	Channels  *[]string       `json:"channels"`
	Artifacts json.RawMessage `json:"artifacts"`
}

func (h *Handler) v1AdminPatchVersion(c *echo.Context) error {
	operator, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	data, apiErr := readLimitedBody(c, 1<<20)
	if apiErr != nil {
		return apiErr
	}
	var req versionUpdate
	if err := decodeStrict(data, &req); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_version_update", "The version update is not valid JSON or contains unknown fields.")
	}
	if req.Artifacts != nil {
		return errAPI(http.StatusBadRequest, "artifacts_immutable", "Artifacts cannot be modified; publish a new version.")
	}
	if req.Title == nil && req.Notes == nil && req.Channels == nil {
		return errAPI(http.StatusBadRequest, "invalid_version_update", "At least one editable field must be provided.")
	}
	patch := domain.VersionPatch{}
	if req.Title != nil {
		if strings.TrimSpace(*req.Title) == "" || utf8.RuneCountInString(*req.Title) > 200 {
			return errAPI(http.StatusBadRequest, "invalid_version_update", "title must be 1-200 characters.")
		}
		t := *req.Title
		patch.Title = &t
	}
	if req.Notes != nil {
		if utf8.RuneCountInString(*req.Notes) > 20000 {
			return errAPI(http.StatusBadRequest, "invalid_version_update", "notes must be at most 20000 characters.")
		}
		n := *req.Notes
		patch.Notes = &n
	}
	if req.Channels != nil {
		known, err := h.channelSet(c.Request().Context())
		if err != nil {
			return err
		}
		channels, msg := validateChannelList(*req.Channels, known)
		if msg != "" {
			code := "invalid_version_update"
			if strings.HasPrefix(msg, "unknown channel") {
				code = "invalid_channel"
			}
			return errAPI(http.StatusBadRequest, code, msg)
		}
		patch.Channels = &channels
	}
	ctx := c.Request().Context()
	before, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	updated, err := h.store.PatchVersion(ctx, version, expected, patch, h.now())
	var conflict *store.RevisionConflict
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	case errors.As(err, &conflict):
		return revisionConflict(conflict.Current)
	case err != nil:
		return err
	}
	if err := h.appendAudit(c, operator, "update_version", version, domain.LegacyEditionChannel(before), "",
		map[string]any{"title": before.Title, "notes": before.Notes, "revision": before.Revision},
		map[string]any{"title": updated.Title, "notes": updated.Notes, "revision": updated.Revision}); err != nil {
		return err
	}
	hdr := c.Response().Header()
	hdr.Set("ETag", revisionTag(updated.Revision))
	hdr.Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, toVersionSummary(updated))
}

// --- plans ---

func (h *Handler) v1AdminListPlans(c *echo.Context) error {
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	ctx := c.Request().Context()
	if _, err := h.store.GetVersion(ctx, version); errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	} else if err != nil {
		return err
	}
	plans, err := h.store.ListPlans(ctx, version)
	if err != nil {
		return err
	}
	out := make([]channelPlan, 0, len(plans))
	for _, p := range plans {
		out = append(out, toChannelPlan(p))
	}
	return writeJSON(c, http.StatusOK, struct {
		Plans []channelPlan `json:"plans"`
	}{Plans: out})
}

type channelPlanWrite struct {
	NormalRateBP   *int  `json:"normal_rate_bp"`
	PriorityRateBP *int  `json:"priority_rate_bp"`
	Paused         *bool `json:"paused"`
}

func (h *Handler) v1AdminPutPlan(c *echo.Context) error {
	operator, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	channel := domain.NormalizeChannel(c.Param("channel"))
	known, err := h.channelSet(c.Request().Context())
	if err != nil {
		return err
	}
	if _, ok := known[channel]; !ok {
		return errAPI(http.StatusBadRequest, "invalid_channel", "channel is invalid.")
	}
	platform := c.Param("platform")
	if !domain.ValidPlatform(platform) {
		return errAPI(http.StatusBadRequest, "invalid_plan", "platform must be one of windows, linux, darwin.")
	}
	packageKind := strings.TrimSpace(c.Param("package_kind"))
	if packageKind == "" || utf8.RuneCountInString(packageKind) > 64 {
		return errAPI(http.StatusBadRequest, "invalid_plan", "package_kind must be 1-64 characters.")
	}
	data, apiErr := readLimitedBody(c, 64*1024)
	if apiErr != nil {
		return apiErr
	}
	var req channelPlanWrite
	if err := decodeStrict(data, &req); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_plan", "The rollout plan body is not valid JSON.")
	}
	if req.NormalRateBP == nil || req.PriorityRateBP == nil || req.Paused == nil {
		return errAPI(http.StatusBadRequest, "invalid_plan", "normal_rate_bp, priority_rate_bp and paused are required.")
	}
	if *req.NormalRateBP < 0 || *req.NormalRateBP > 10000 || *req.PriorityRateBP < 0 || *req.PriorityRateBP > 10000 {
		return errAPI(http.StatusBadRequest, "invalid_plan", "Rollout rates must be between 0 and 10000 basis points.")
	}
	if *req.PriorityRateBP < *req.NormalRateBP {
		return errAPI(http.StatusBadRequest, "invalid_plan", "priority_rate_bp must be greater than or equal to normal_rate_bp.")
	}
	ctx := c.Request().Context()
	plan := domain.Plan{
		Version:        version,
		Channel:        channel,
		Platform:       platform,
		PackageKind:    packageKind,
		NormalRateBP:   *req.NormalRateBP,
		PriorityRateBP: *req.PriorityRateBP,
		Paused:         *req.Paused,
	}
	stored, updatedVersion, err := h.store.PutPlan(ctx, plan, expected, h.now())
	var conflict *store.RevisionConflict
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	case errors.Is(err, store.ErrInvalidPlan):
		return errAPI(http.StatusBadRequest, "invalid_plan", "Rollout rates are invalid.")
	case errors.As(err, &conflict):
		return revisionConflict(conflict.Current)
	case err != nil:
		return err
	}
	if err := h.appendAudit(c, operator, "plan_update", version, channel, "", nil, toChannelPlan(stored)); err != nil {
		return err
	}
	hdr := c.Response().Header()
	hdr.Set("ETag", revisionTag(updatedVersion.Revision))
	hdr.Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, toChannelPlan(stored))
}

// --- revoke ---

type revokeRequest struct {
	Reason      *string `json:"reason"`
	Title       *string `json:"title"`
	Impact      *string `json:"impact"`
	Remediation *string `json:"remediation"`
	AdvisoryURL *string `json:"advisory_url"`
	Notice      *struct {
		Title       *string `json:"title"`
		Impact      *string `json:"impact"`
		Remediation *string `json:"remediation"`
		AdvisoryURL *string `json:"advisory_url"`
	} `json:"notice"`
}

func (h *Handler) v1AdminRevokeVersion(c *echo.Context) error {
	operator, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	data, apiErr := readLimitedBody(c, 1<<20)
	if apiErr != nil {
		return apiErr
	}
	var req revokeRequest
	if strings.TrimSpace(string(data)) != "" {
		if err := decodeStrict(data, &req); err != nil {
			return errAPI(http.StatusBadRequest, "invalid_request", "The revoke body is not valid JSON.")
		}
	}
	rev := domain.RevocationData{}
	if req.Reason != nil {
		rev.Reason = *req.Reason
	}
	if req.Title != nil {
		rev.Title = *req.Title
	}
	if req.Impact != nil {
		rev.Impact = *req.Impact
	}
	if req.Remediation != nil {
		rev.Remediation = *req.Remediation
	}
	if req.AdvisoryURL != nil {
		rev.AdvisoryURL = *req.AdvisoryURL
	}
	if req.Notice != nil {
		if req.Notice.Title != nil {
			rev.Title = *req.Notice.Title
		}
		if req.Notice.Impact != nil {
			rev.Impact = *req.Notice.Impact
		}
		if req.Notice.Remediation != nil {
			rev.Remediation = *req.Notice.Remediation
		}
		if req.Notice.AdvisoryURL != nil {
			rev.AdvisoryURL = *req.Notice.AdvisoryURL
		}
	}
	ctx := c.Request().Context()
	before, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	if before.Revision != expected {
		return revisionConflict(before.Revision)
	}
	if before.Status == domain.StatusRevoked {
		return errAPI(http.StatusConflict, "version_revoked", "Version is already revoked.")
	}
	updated, err := h.store.RevokeVersion(ctx, version, &expected, rev, h.now())
	var conflict *store.RevisionConflict
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	case errors.As(err, &conflict):
		return revisionConflict(conflict.Current)
	case err != nil:
		return err
	}
	h.notifyAssets(ctx, "revoke", version, h.assets.NotifyRevoke)
	if err := h.appendAudit(c, operator, "revoke", version, domain.LegacyEditionChannel(before), rev.Reason,
		map[string]any{"status": before.Status, "revision": before.Revision},
		map[string]any{"status": updated.Status, "revision": updated.Revision}); err != nil {
		return err
	}
	hdr := c.Response().Header()
	hdr.Set("ETag", revisionTag(updated.Revision))
	hdr.Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, toVersionSummary(updated))
}

// --- min-supported ---

type minSupportedWrite struct {
	MinVersion *string `json:"min_version"`
}

func (h *Handler) putMinSupported(c *echo.Context, channelRaw, platform, packageKind, target string) error {
	operator, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	channel := domain.NormalizeChannel(channelRaw)
	known, err := h.channelSet(c.Request().Context())
	if err != nil {
		return err
	}
	if _, ok := known[channel]; !ok {
		return errAPI(http.StatusBadRequest, "invalid_channel", "channel is invalid.")
	}
	var ruleTarget string
	if target != "" {
		if !domain.ValidPlatform(target) && !domain.LegacyUpdaterPlatforms[target] {
			return errAPI(http.StatusBadRequest, "invalid_target", "target must be a platform target identifier such as windows-x86_64.")
		}
		ruleTarget = target
	} else {
		if !domain.ValidPlatform(platform) {
			return errAPI(http.StatusBadRequest, "invalid_target", "platform must be one of windows, linux, darwin.")
		}
		if packageKind == "" || utf8.RuneCountInString(packageKind) > 64 {
			return errAPI(http.StatusBadRequest, "invalid_target", "package_kind must be 1-64 characters.")
		}
		ruleTarget = platform
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	data, apiErr := readLimitedBody(c, 64*1024)
	if apiErr != nil {
		return apiErr
	}
	var req minSupportedWrite
	if err := decodeStrict(data, &req); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_request", "The minimum-supported rule body is not valid JSON.")
	}
	if req.MinVersion == nil || strings.TrimSpace(*req.MinVersion) == "" {
		return errAPI(http.StatusBadRequest, "invalid_request", "min_version is required.")
	}
	minVersion := strings.TrimSpace(*req.MinVersion)
	if len(minVersion) > 64 || !domain.ValidVersion(minVersion) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	storedPK := packageKind
	if target != "" {
		storedPK = "*"
	}
	stored, err := h.store.PutMinSupported(c.Request().Context(), domain.MinSupported{
		Channel:     channel,
		Platform:    ruleTarget,
		PackageKind: storedPK,
		MinVersion:  minVersion,
	}, expected, h.now())
	var conflict *store.RevisionConflict
	switch {
	case errors.As(err, &conflict):
		return revisionConflict(conflict.Current)
	case err != nil:
		return err
	}
	dto := minSupportedRule{
		Channel:    stored.Channel,
		Target:     stored.Platform,
		MinVersion: stored.MinVersion,
		Revision:   stored.Revision,
		UpdatedAt:  stored.UpdatedAt.UTC(),
	}
	if stored.PackageKind != "*" {
		dto.PackageKind = stored.PackageKind
	}
	if err := h.appendAudit(c, operator, "min_supported_update", "", channel, "", nil, dto); err != nil {
		return err
	}
	hdr := c.Response().Header()
	hdr.Set("ETag", revisionTag(stored.Revision))
	hdr.Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, dto)
}

func (h *Handler) v1AdminPutMinSupported(c *echo.Context) error {
	return h.putMinSupported(c, c.Param("channel"), "", "", c.Param("target"))
}

func (h *Handler) v1AdminPutMinSupported3(c *echo.Context) error {
	return h.putMinSupported(c, c.Param("channel"), c.Param("platform"), c.Param("package_kind"), "")
}

func (h *Handler) v1AdminListMinSupported(c *echo.Context) error {
	rules, err := h.store.ListMinSupported(c.Request().Context())
	if err != nil {
		return err
	}
	out := make([]minSupportedRule, 0, len(rules))
	for _, r := range rules {
		dto := minSupportedRule{
			Channel:    r.Channel,
			Target:     r.Platform,
			MinVersion: r.MinVersion,
			Revision:   r.Revision,
			UpdatedAt:  r.UpdatedAt.UTC(),
		}
		if r.PackageKind != "*" {
			dto.PackageKind = r.PackageKind
		}
		out = append(out, dto)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Channel != out[j].Channel {
			return out[i].Channel < out[j].Channel
		}
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].PackageKind < out[j].PackageKind
	})
	return writeJSON(c, http.StatusOK, struct {
		Rules []minSupportedRule `json:"rules"`
	}{Rules: out})
}
