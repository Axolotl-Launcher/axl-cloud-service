// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"
)

func (h *Handler) health(c *echo.Context) error {
	return writeJSON(c, http.StatusOK, struct {
		Status  string `json:"status"`
		Service string `json:"service"`
	}{Status: "ok", Service: "axolotl-update-server"})
}

func utcTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

type legacyArtifact struct {
	Platform          string   `json:"platform"`
	TargetPlatforms   []string `json:"target_platforms"`
	Architecture      string   `json:"architecture"`
	Kind              string   `json:"kind"`
	Variant           string   `json:"variant"`
	DisplayName       string   `json:"display_name"`
	SortOrder         int      `json:"sort_order"`
	IsPublic          bool     `json:"is_public"`
	Filename          string   `json:"filename"`
	RelativePath      string   `json:"relative_path"`
	Size              int64    `json:"size"`
	SHA256            string   `json:"sha256"`
	Signature         *string  `json:"signature"`
	SignatureFilename *string  `json:"signature_filename"`
	ContentType       string   `json:"content_type"`
}

type legacyVersion struct {
	Version        string           `json:"version"`
	Channel        string           `json:"channel"`
	Status         string           `json:"status"`
	Notes          string           `json:"notes"`
	ReleaseTag     string           `json:"release_tag"`
	ReleaseID      string           `json:"release_id"`
	PublishedAt    *time.Time       `json:"published_at"`
	MinimumVersion *string          `json:"minimum_version"`
	ForceUpdate    bool             `json:"force_update"`
	Artifacts      []legacyArtifact `json:"artifacts"`
}

func toLegacyVersion(v domain.Version) legacyVersion {
	arts := make([]legacyArtifact, 0, len(v.Artifacts))
	for i, a := range v.Artifacts {
		targets := domain.LegacyArtifactTargets(v.Artifacts, i)
		if targets == nil {
			targets = []string{}
		}
		arts = append(arts, legacyArtifact{
			Platform:          domain.LegacyArtifactPlatform(a),
			TargetPlatforms:   targets,
			Architecture:      a.Architecture,
			Kind:              a.Kind,
			Variant:           a.Variant,
			DisplayName:       a.DisplayName,
			SortOrder:         a.SortOrder,
			IsPublic:          a.IsPublic,
			Filename:          a.Filename,
			RelativePath:      a.RelativePath,
			Size:              a.SizeBytes,
			SHA256:            a.SHA256,
			Signature:         a.Signature,
			SignatureFilename: a.SignatureFilename,
			ContentType:       a.ContentType,
		})
	}
	releaseTag := ""
	if v.ReleaseTag != nil {
		releaseTag = *v.ReleaseTag
	}
	releaseID := ""
	if v.ReleaseID != nil {
		releaseID = strconv.FormatInt(*v.ReleaseID, 10)
	}
	return legacyVersion{
		Version:        v.Version,
		Channel:        domain.LegacyEditionChannel(v),
		Status:         v.Status,
		Notes:          v.Notes,
		ReleaseTag:     releaseTag,
		ReleaseID:      releaseID,
		PublishedAt:    utcTimePtr(v.PublishedAt),
		MinimumVersion: v.MinimumVersion,
		ForceUpdate:    v.ForceUpdate,
		Artifacts:      arts,
	}
}

func (h *Handler) legacyVersions(c *echo.Context) error {
	versions, err := h.store.ListVersions(c.Request().Context())
	if err != nil {
		return err
	}
	sortVersionsDesc(versions)
	out := make([]legacyVersion, 0, len(versions))
	for _, v := range versions {
		out = append(out, toLegacyVersion(v))
	}
	return writeJSON(c, http.StatusOK, struct {
		Versions []legacyVersion `json:"versions"`
	}{Versions: out})
}

func (h *Handler) legacyVersion(c *echo.Context) error {
	name := c.Param("version")
	v, err := h.store.GetVersion(c.Request().Context(), name)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	return writeJSON(c, http.StatusOK, toLegacyVersion(v))
}

// --- download catalogs ---

func (h *Handler) downloadHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		hdr := c.Response().Header()
		hdr.Set("Access-Control-Allow-Origin", "*")
		hdr.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		hdr.Set("Access-Control-Allow-Headers", "Content-Type")
		hdr.Set("Access-Control-Expose-Headers", "ETag, X-Request-ID")
		hdr.Set("Cache-Control", "no-cache, max-age=0, must-revalidate")
		return next(c)
	}
}

func (h *Handler) downloadOptions(c *echo.Context) error {
	c.Response().WriteHeader(http.StatusOK)
	return nil
}

type legacyDownload struct {
	ID                string   `json:"id"`
	Kind              string   `json:"kind"`
	Platform          string   `json:"platform"`
	TargetPlatforms   []string `json:"target_platforms"`
	Architecture      string   `json:"architecture"`
	Variant           string   `json:"variant"`
	Label             string   `json:"label"`
	DisplayName       string   `json:"display_name"`
	SortOrder         int      `json:"sort_order"`
	Filename          string   `json:"filename"`
	URL               string   `json:"url"`
	Size              int64    `json:"size"`
	SHA256            string   `json:"sha256"`
	Signature         *string  `json:"signature"`
	SignatureFilename *string  `json:"signature_filename"`
}

type legacyCatalog struct {
	Version     string           `json:"version"`
	Channel     string           `json:"channel"`
	Status      string           `json:"status"`
	PublishedAt *time.Time       `json:"published_at"`
	ForceUpdate bool             `json:"force_update"`
	Downloads   []legacyDownload `json:"downloads"`
}

func legacyLabel(a domain.Artifact) string {
	if a.DisplayName != "" {
		return a.DisplayName
	}
	return a.Filename
}

func (h *Handler) buildDownloads(v domain.Version, includeUpdater bool) []legacyDownload {
	type item struct {
		artifact domain.Artifact
		idx      int
	}
	order := func(m map[string]int, k string) int {
		if n, ok := m[k]; ok {
			return n
		}
		return 99
	}
	platformOrder := map[string]int{"windows": 0, "macos": 1, "linux": 2}
	kindOrder := map[string]int{"installer": 0, "portable": 1, "updater": 2}
	archOrder := map[string]int{"x86_64": 0, "aarch64": 1}
	items := make([]item, 0, len(v.Artifacts))
	for i, a := range v.Artifacts {
		if !a.IsPublic || a.Kind == "signature" {
			continue
		}
		if !includeUpdater && a.Kind == "updater" {
			continue
		}
		if !domain.ArtifactValid(v, a) {
			continue
		}
		items = append(items, item{artifact: a, idx: i})
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].artifact, items[j].artifact
		pa, pb := domain.LegacyArtifactPlatform(a), domain.LegacyArtifactPlatform(b)
		if x, y := order(platformOrder, pa), order(platformOrder, pb); x != y {
			return x < y
		}
		if x, y := order(kindOrder, a.Kind), order(kindOrder, b.Kind); x != y {
			return x < y
		}
		if pa == "windows" && pb == "windows" {
			if x, y := archOrder[a.Architecture], archOrder[b.Architecture]; x != y {
				return x < y
			}
		}
		if a.SortOrder != b.SortOrder {
			return a.SortOrder < b.SortOrder
		}
		return legacyLabel(a) < legacyLabel(b)
	})
	out := make([]legacyDownload, 0, len(items))
	for _, it := range items {
		a := it.artifact
		targets := domain.LegacyArtifactTargets(v.Artifacts, it.idx)
		if targets == nil {
			targets = []string{}
		}
		label := legacyLabel(a)
		out = append(out, legacyDownload{
			ID:                a.ID,
			Kind:              a.Kind,
			Platform:          domain.LegacyArtifactPlatform(a),
			TargetPlatforms:   targets,
			Architecture:      a.Architecture,
			Variant:           a.Variant,
			Label:             label,
			DisplayName:       label,
			SortOrder:         a.SortOrder,
			Filename:          a.Filename,
			URL:               h.artifactURL(v.Version, a.Filename),
			Size:              a.SizeBytes,
			SHA256:            a.SHA256,
			Signature:         a.Signature,
			SignatureFilename: a.SignatureFilename,
		})
	}
	return out
}

func (h *Handler) buildCatalog(v domain.Version, includeUpdater bool) legacyCatalog {
	return legacyCatalog{
		Version:     v.Version,
		Channel:     domain.LegacyEditionChannel(v),
		Status:      v.Status,
		PublishedAt: utcTimePtr(v.PublishedAt),
		ForceUpdate: v.ForceUpdate,
		Downloads:   h.buildDownloads(v, includeUpdater),
	}
}

func queryBool(c *echo.Context, key string) bool {
	return strings.EqualFold(c.QueryParam(key), "true")
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (h *Handler) respondCatalog(c *echo.Context, v domain.Version, includeUpdater bool) error {
	body, err := json.Marshal(h.buildCatalog(v, includeUpdater))
	if err != nil {
		return err
	}
	c.Response().Header().Set("ETag", sha256Hex(body))
	return writeRaw(c, http.StatusOK, "application/json; charset=utf-8", body)
}

func (h *Handler) legacyDownloadLatest(c *echo.Context) error {
	channel := c.QueryParam("channel")
	if channel == "" {
		channel = domain.ChannelRelease
	}
	if channel != domain.ChannelRelease && channel != domain.ChannelBeta {
		return errAPI(http.StatusBadRequest, "invalid_channel", "Only release and beta channels are supported.")
	}
	includeUpdater := queryBool(c, "include_updater")
	includeRevoked := queryBool(c, "include_revoked")
	if includeRevoked {
		if err := h.requireLegacyAdmin(c); err != nil {
			return err
		}
	}
	versions, err := h.store.ListVersions(c.Request().Context())
	if err != nil {
		return err
	}
	sortVersionsDesc(versions)
	for _, v := range versions {
		if !domain.LegacyChannelEligible(v, channel) || v.PublishedAt == nil {
			continue
		}
		downloads := h.buildDownloads(v, includeUpdater)
		if len(downloads) == 0 {
			continue
		}
		return h.respondCatalog(c, v, includeUpdater)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h *Handler) legacyDownloadVersion(c *echo.Context) error {
	name := c.Param("version")
	if _, err := domain.ParseVersion(name); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	includeUpdater := queryBool(c, "include_updater")
	includeRevoked := queryBool(c, "include_revoked")
	if includeRevoked {
		if err := h.requireLegacyAdmin(c); err != nil {
			return err
		}
	}
	v, err := h.store.GetVersion(c.Request().Context(), name)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	if v.Status != domain.StatusPublished && !(includeRevoked && v.Status == domain.StatusRevoked) {
		return errAPI(http.StatusNotFound, "version_not_found", "Published version does not exist.")
	}
	return h.respondCatalog(c, v, includeUpdater)
}
