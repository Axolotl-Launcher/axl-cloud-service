// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Masterminds/semver/v3"
	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/etag"
)

type tauriPlatformTarget struct {
	Signature string `json:"signature"`
	URL       string `json:"url"`
}

type tauriManifest struct {
	Version     string                         `json:"version"`
	Notes       string                         `json:"notes"`
	PubDate     string                         `json:"pub_date"`
	PublishedAt string                         `json:"published_at"`
	ForceUpdate bool                           `json:"force_update"`
	Platforms   map[string]tauriPlatformTarget `json:"platforms"`
}

var errAmbiguousUpdater = errors.New("ambiguous updater platform")

func legacyParam(c *echo.Context, header, query, def string) string {
	if v := c.Request().Header.Get(header); v != "" {
		return v
	}
	if v := c.QueryParam(query); v != "" {
		return v
	}
	return def
}

func (h *Handler) latestHeadersMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		hdr := c.Response().Header()
		hdr.Set("Vary", "X-Axolotl-Channel, X-Axolotl-Platform, X-Axolotl-Version")
		hdr.Set("Cache-Control", "no-store")
		hdr.Set("Cloudflare-CDN-Cache-Control", "no-store")
		return next(c)
	}
}

func (h *Handler) setLatestCacheHeaders(c *echo.Context, status int) {
	hdr := c.Response().Header()
	req := c.Request()
	if (status != http.StatusOK && status != http.StatusNoContent && status != http.StatusNotModified) ||
		req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
		hdr.Set("Cache-Control", "no-store")
		hdr.Set("Cloudflare-CDN-Cache-Control", "no-store")
		return
	}
	headerMode := req.Header.Get("X-Axolotl-Channel") != "" ||
		req.Header.Get("X-Axolotl-Platform") != "" ||
		req.Header.Get("X-Axolotl-Version") != ""
	if headerMode && !h.opts.LatestCDNHeaderCacheKey {
		hdr.Set("Cache-Control", "private, max-age=0, must-revalidate")
		hdr.Set("Cloudflare-CDN-Cache-Control", "no-store")
		return
	}
	age := h.opts.LatestCacheSeconds
	hdr.Set("Cache-Control", fmt.Sprintf("public, max-age=0, s-maxage=%d, must-revalidate", age))
	hdr.Set("Cloudflare-CDN-Cache-Control", fmt.Sprintf("public, max-age=%d", age))
}

func (h *Handler) buildLegacyManifest(v domain.Version, platform string, now time.Time) (*tauriManifest, error) {
	at := now
	if v.PublishedAt != nil {
		at = v.PublishedAt.UTC()
	}
	date := at.UTC().Format(time.RFC3339Nano)
	m := &tauriManifest{
		Version:     v.Version,
		Notes:       v.Notes,
		PubDate:     date,
		PublishedAt: date,
		ForceUpdate: v.ForceUpdate,
		Platforms:   map[string]tauriPlatformTarget{},
	}
	for i, a := range v.Artifacts {
		if !domain.SignedUpdater(a) || !domain.ArtifactValid(v, a) {
			continue
		}
		targets := domain.LegacyArtifactTargets(v.Artifacts, i)
		for _, p := range targets {
			if platform != "" && platform != p {
				continue
			}
			entry := tauriPlatformTarget{
				Signature: *a.Signature,
				URL:       h.artifactURL(v.Version, a.Filename),
			}
			if old, ok := m.Platforms[p]; ok && old != entry {
				return nil, errAmbiguousUpdater
			}
			m.Platforms[p] = entry
		}
	}
	return m, nil
}

func (h *Handler) legacyLatest(c *echo.Context) error {
	channel := legacyParam(c, "X-Axolotl-Channel", "channel", domain.ChannelRelease)
	platform := legacyParam(c, "X-Axolotl-Platform", "platform", "")
	current := legacyParam(c, "X-Axolotl-Version", "current_version", "")

	if channel != domain.ChannelRelease && channel != domain.ChannelBeta {
		return errAPI(http.StatusBadRequest, "invalid_channel", "Only release and beta channels are supported.")
	}
	var currentVer *semver.Version
	if current != "" {
		parsed, err := domain.ParseVersion(current)
		if err != nil {
			return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
		}
		currentVer = parsed
	}

	versions, err := h.store.ListVersions(c.Request().Context())
	if err != nil {
		return err
	}
	sortVersionsDesc(versions)
	now := h.now()
	var found *tauriManifest
	for _, v := range versions {
		if !domain.LegacyChannelEligible(v, channel) || (v.PublishedAt == nil && !v.ForceUpdate) {
			continue
		}
		parsed, perr := domain.ParseVersion(v.Version)
		if perr != nil {
			continue
		}
		if currentVer != nil && !parsed.GreaterThan(currentVer) {
			continue
		}
		m, err := h.buildLegacyManifest(v, platform, now)
		if err != nil {
			if errors.Is(err, errAmbiguousUpdater) {
				return errAPI(http.StatusInternalServerError, "ambiguous_updater_platform", "Multiple updater artifacts target the same platform.")
			}
			return err
		}
		if len(m.Platforms) == 0 {
			continue
		}
		found = m
		break
	}
	if found == nil {
		h.setLatestCacheHeaders(c, http.StatusNoContent)
		return c.NoContent(http.StatusNoContent)
	}

	body, err := json.Marshal(found)
	if err != nil {
		return err
	}
	tag := etag.Strong(body)
	hdr := c.Response().Header()
	hdr.Set("ETag", tag)
	h.setLatestCacheHeaders(c, http.StatusOK)
	if etag.Match(c.Request().Header.Get("If-None-Match"), tag) {
		h.setLatestCacheHeaders(c, http.StatusNotModified)
		_ = writeRaw(c, http.StatusNotModified, "", nil)
		return nil
	}
	return writeRaw(c, http.StatusOK, "application/json; charset=utf-8", body)
}
