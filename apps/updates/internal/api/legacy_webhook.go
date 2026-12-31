// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"
)

type legacyWebhookFile struct {
	Filename    string `json:"filename"`
	Size        *int64 `json:"size"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"downloadUrl"`
}

type legacyWebhookArtifact struct {
	Filename               string   `json:"filename"`
	Kind                   string   `json:"kind"`
	Platform               string   `json:"platform"`
	Architecture           string   `json:"architecture"`
	TargetPlatforms        []string `json:"targetPlatforms"`
	TargetPlatformsSnake   []string `json:"target_platforms"`
	SignatureFilename      *string  `json:"signatureFilename"`
	SignatureFilenameSnake *string  `json:"signature_filename"`
	Variant                string   `json:"variant"`
	DisplayName            string   `json:"display_name"`
	SortOrder              int      `json:"sort_order"`
	IsPublic               *bool    `json:"is_public"`
}

type legacyWebhookCatalog struct {
	Version   string                  `json:"version"`
	Files     []legacyWebhookFile     `json:"files"`
	Artifacts []legacyWebhookArtifact `json:"artifacts"`
}

type legacyRelease struct {
	ID          flexInt64     `json:"id"`
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	PublishedAt string        `json:"published_at"`
	Draft       *bool         `json:"draft"`
	Assets      []githubAsset `json:"assets"`
}

type legacyPayload struct {
	EventID     string                `json:"event_id"`
	Version     string                `json:"version"`
	Tag         string                `json:"tag"`
	Channel     string                `json:"channel"`
	ForceUpdate json.RawMessage       `json:"force_update"`
	Release     *legacyRelease        `json:"release"`
	Catalog     *legacyWebhookCatalog `json:"catalog"`
}

func verifyLegacySignature(secret, timestamp string, body []byte, signatureHeader string) bool {
	signatureHeader = strings.TrimSpace(signatureHeader)
	const prefix = "sha256="
	if !strings.HasPrefix(signatureHeader, prefix) {
		return false
	}
	gotHex := signatureHeader[len(prefix):]
	got, err := hex.DecodeString(gotHex)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func normalizeLegacyArtifactPlatform(kind, platformRaw, archRaw string, explicitTargets []string) (platform, arch string, targets []string, ok bool) {
	p := strings.ToLower(strings.TrimSpace(platformRaw))
	a := normalizeArchToken(archRaw)
	targets = []string{}
	for _, t := range explicitTargets {
		if t = strings.TrimSpace(t); t != "" {
			targets = append(targets, t)
		}
	}
	switch p {
	case "windows-x86_64", "windows-aarch64", "linux-x86_64", "linux-aarch64", "darwin-x86_64", "darwin-aarch64":
		idx := strings.LastIndex(p, "-")
		osName := p[:idx]
		suffixArch := p[idx+1:]
		if osName == "darwin" {
			platform = domain.PlatformDarwin
		} else {
			platform = osName
		}
		if a == "" {
			a = suffixArch
		}
		if len(targets) == 0 && kind == "updater" && a != domain.ArchUniversal {
			targets = []string{p}
		}
	case "windows", "linux", "darwin", "macos":
		if p == "macos" {
			platform = domain.PlatformDarwin
		} else {
			platform = p
		}
		if a == "" {
			a = domain.ArchX8664
		}
		if len(targets) == 0 && kind == "updater" && a != domain.ArchUniversal {
			targets = []string{platform + "-" + a}
		}
	default:
		return "", "", nil, false
	}
	if !domain.ValidPlatform(platform) {
		return "", "", nil, false
	}
	if a != domain.ArchX8664 && a != domain.ArchAarch64 && a != domain.ArchUniversal {
		return "", "", nil, false
	}
	if len(targets) == 0 {
		targets = nil
	}
	return platform, a, targets, true
}

func (h *Handler) legacyWebhook(c *echo.Context) error {
	secret := h.opts.LegacyWebhookSecret
	if secret == "" {
		return errAPI(http.StatusServiceUnavailable, "webhook_unconfigured", "Webhook verification is not configured.")
	}
	data, apiErr := readLimitedBody(c, 10<<20)
	if apiErr != nil {
		return apiErr
	}
	timestampHeader := strings.TrimSpace(c.Request().Header.Get("X-Webhook-Timestamp"))
	if timestampHeader == "" {
		return errAPI(http.StatusBadRequest, "invalid_webhook_timestamp", "X-Webhook-Timestamp is required.")
	}
	ts, err := strconv.ParseInt(timestampHeader, 10, 64)
	if err != nil {
		return errAPI(http.StatusBadRequest, "invalid_webhook_timestamp", "X-Webhook-Timestamp must be a Unix timestamp in seconds.")
	}
	now := h.now()
	delta := now.Sub(time.Unix(ts, 0))
	if delta < 0 {
		delta = -delta
	}
	if delta > h.opts.WebhookMaxAge {
		return errAPI(http.StatusUnauthorized, "invalid_signature", "Webhook timestamp is outside the allowed window.")
	}
	if !verifyLegacySignature(secret, timestampHeader, data, c.Request().Header.Get("X-Webhook-Signature")) {
		return errAPI(http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature.")
	}
	var payload legacyPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "Webhook body must be a JSON object.")
	}
	if payload.EventID != "" && len(payload.EventID) > 255 {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "event_id must be at most 255 bytes.")
	}
	if payload.Release == nil {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "release is required.")
	}
	rel := payload.Release
	if rel.Draft != nil && *rel.Draft {
		return writeIgnored(c, "draft")
	}
	version := strings.TrimSpace(payload.Version)
	tag := strings.TrimSpace(payload.Tag)
	if tag == "" && strings.TrimSpace(rel.TagName) != "" {
		tag = strings.TrimSpace(rel.TagName)
	}
	if version == "" {
		var ok bool
		version, ok = versionFromTag(tag)
		if !ok {
			return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
		}
	}
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	if tag == "" {
		tag = "v" + version
	}
	if tag != version && tag != "v"+version {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "tag must match version.")
	}
	if rel.TagName != "" && rel.TagName != tag {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "release.tag_name must match tag.")
	}
	sv, _ := domain.ParseVersion(version)
	hasPre := sv != nil && sv.Prerelease() != ""
	var channels []string
	if rawChannel := strings.TrimSpace(payload.Channel); rawChannel != "" {
		canonical := domain.NormalizeChannel(rawChannel)
		switch canonical {
		case domain.ChannelRelease:
			if hasPre {
				return errAPI(http.StatusBadRequest, "prerelease_release", "The release channel does not accept prerelease versions.")
			}
			channels = []string{domain.ChannelRelease}
		case domain.ChannelBeta:
			if !hasPre {
				return errAPI(http.StatusBadRequest, "stable_beta", "The beta channel requires a prerelease version.")
			}
			channels = []string{domain.ChannelBeta}
		case domain.ChannelCanary:
			channels = []string{domain.ChannelCanary}
		default:
			return errAPI(http.StatusBadRequest, "invalid_channel", "channel must be release, beta or canary.")
		}
	} else {
		var ok bool
		channels, ok = h.ingest.channelsFor(tag, version, hasPre)
		if !ok {
			return errAPI(http.StatusBadRequest, "invalid_channel", "channel is required for this version.")
		}
	}
	forceUpdate := false
	if raw := strings.TrimSpace(string(payload.ForceUpdate)); raw != "" {
		if raw == "null" {
			return errAPI(http.StatusBadRequest, "invalid_force_update", "force_update must be a boolean.")
		}
		if err := json.Unmarshal(payload.ForceUpdate, &forceUpdate); err != nil {
			return errAPI(http.StatusBadRequest, "invalid_force_update", "force_update must be a boolean.")
		}
	}
	if int64(rel.ID) <= 0 {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "release.id must be a positive integer.")
	}
	if rel.PublishedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, rel.PublishedAt); err != nil {
			return errAPI(http.StatusBadRequest, "invalid_webhook", "release.published_at must be RFC3339Nano.")
		}
	}
	ctx := c.Request().Context()
	artifacts := h.legacyWebhookArtifacts(ctx, payload.Catalog, rel.Assets, version)
	if len(artifacts) == 0 {
		artifacts = h.classifyGitHubAssets(ctx, rel.Assets)
	}
	if len(artifacts) == 0 {
		return writeIgnored(c, "no_artifacts")
	}
	title := strings.TrimSpace(rel.Name)
	if title == "" {
		title = "Axolotl " + version
	}
	return h.ingestRelease(c, releaseInput{
		Version:     version,
		Title:       title,
		Notes:       rel.Body,
		ReleaseTag:  tag,
		ReleaseID:   int64(rel.ID),
		ForceUpdate: forceUpdate,
		Channels:    channels,
		Artifacts:   artifacts,
	})
}

func (h *Handler) legacyWebhookArtifacts(ctx context.Context, catalog *legacyWebhookCatalog, assets []githubAsset, version string) []domain.Artifact {
	if catalog == nil || len(catalog.Artifacts) == 0 {
		return nil
	}
	if catalog.Version != "" && catalog.Version != version {
		return nil
	}
	fileMap := map[string]legacyWebhookFile{}
	for _, f := range catalog.Files {
		name := strings.TrimSpace(f.Filename)
		if name == "" || !domain.SafeFilename(name) {
			continue
		}
		fileMap[name] = f
	}
	assetMap := map[string]githubAsset{}
	for _, a := range assets {
		name := strings.TrimSpace(a.Name)
		if name != "" {
			assetMap[name] = a
		}
	}
	out := []domain.Artifact{}
	seen := map[string]bool{}
	for _, ca := range catalog.Artifacts {
		filename := strings.TrimSpace(ca.Filename)
		if filename == "" || !domain.SafeFilename(filename) || seen[filename] {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(ca.Kind))
		if kind == "" {
			kind = "updater"
		}
		if kind == "signature" {
			continue
		}
		if kind != "updater" && kind != "installer" && kind != "portable" && kind != "system_managed" {
			continue
		}
		explicit := ca.TargetPlatforms
		if len(explicit) == 0 {
			explicit = ca.TargetPlatformsSnake
		}
		platform, arch, targets, ok := normalizeLegacyArtifactPlatform(kind, ca.Platform, ca.Architecture, explicit)
		if !ok {
			continue
		}
		file, hasFile := fileMap[filename]
		asset, hasAsset := assetMap[filename]
		var size int64
		if hasFile && file.Size != nil {
			size = *file.Size
		} else if hasAsset {
			size = asset.Size
		}
		sha := ""
		if hasFile {
			candidate := strings.ToLower(strings.TrimSpace(file.SHA256))
			if domain.LowerHashValid(candidate) {
				sha = candidate
			}
		}
		if sha == "" && hasAsset {
			sha = parseSHA256Digest(asset.Digest)
		}
		sourceURL := ""
		if hasFile && strings.TrimSpace(file.DownloadURL) != "" {
			sourceURL = strings.TrimSpace(file.DownloadURL)
		} else if hasAsset {
			sourceURL = strings.TrimSpace(asset.BrowserDownloadURL)
		}
		displayName := strings.TrimSpace(ca.DisplayName)
		if displayName == "" {
			displayName = filename
		}
		isPublic := true
		if ca.IsPublic != nil {
			isPublic = *ca.IsPublic
		}
		a := domain.Artifact{
			ID:              store.NewArtifactID(),
			Platform:        platform,
			Architecture:    arch,
			Kind:            kind,
			Variant:         ca.Variant,
			DisplayName:     displayName,
			SortOrder:       ca.SortOrder,
			IsPublic:        isPublic,
			Filename:        filename,
			SizeBytes:       size,
			SHA256:          sha,
			ContentType:     contentTypeFor(filename, ""),
			Roles:           rolesForArtifactKind(kind),
			InstallMethod:   installMethodForKind(kind),
			Ready:           false,
			TargetPlatforms: targets,
			SourceURL:       sourceURL,
		}
		sigFilename := ""
		if ca.SignatureFilename != nil {
			sigFilename = strings.TrimSpace(*ca.SignatureFilename)
		}
		if sigFilename == "" && ca.SignatureFilenameSnake != nil {
			sigFilename = strings.TrimSpace(*ca.SignatureFilenameSnake)
		}
		if sigFilename != "" {
			sn := sigFilename
			a.SignatureFilename = &sn
			sigURL := ""
			if sf, ok := fileMap[sigFilename]; ok && strings.TrimSpace(sf.DownloadURL) != "" {
				sigURL = strings.TrimSpace(sf.DownloadURL)
			} else if sa, ok := assetMap[sigFilename]; ok {
				sigURL = strings.TrimSpace(sa.BrowserDownloadURL)
			}
			if sig := h.fetchSignature(ctx, sigURL); sig != "" {
				a.Signature = &sig
			}
		}
		seen[filename] = true
		out = append(out, a)
	}
	return out
}
