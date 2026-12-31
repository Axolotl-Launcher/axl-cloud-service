// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

type ingestionConfig struct {
	beta     *regexp.Regexp
	canary   *regexp.Regexp
	approved map[string]bool
}

func newIngestionConfig(betaPattern, canaryPattern string) ingestionConfig {
	if strings.TrimSpace(betaPattern) == "" {
		betaPattern = DefaultBetaTagPattern
	}
	if strings.TrimSpace(canaryPattern) == "" {
		canaryPattern = DefaultCanaryTagPattern
	}
	beta, err := regexp.Compile(betaPattern)
	if err != nil {
		beta = regexp.MustCompile(DefaultBetaTagPattern)
	}
	canary, err := regexp.Compile(canaryPattern)
	if err != nil {
		canary = regexp.MustCompile(DefaultCanaryTagPattern)
	}
	return ingestionConfig{beta: beta, canary: canary, approved: map[string]bool{}}
}

// channelsFor determines the release channels for a tag/version. It returns
// ok=false when the tag is not a recognized semver tag or a prerelease does
// not match any configured channel rule.
func (c ingestionConfig) channelsFor(tag, version string, prerelease bool) ([]string, bool) {
	sv, err := domain.ParseVersion(version)
	if err != nil {
		return nil, false
	}
	hasPre := sv.Prerelease() != ""
	if !prerelease && !hasPre {
		return []string{domain.ChannelRelease}, true
	}
	if !hasPre && prerelease {
		// A release marked prerelease in GitHub without a semver prerelease is
		// not a valid semver release tag for the stable channel.
		return nil, false
	}
	channels := []string{}
	if c.beta.MatchString(tag) || c.beta.MatchString(version) || c.approved[tag] || c.approved[version] {
		channels = append(channels, domain.ChannelBeta)
	}
	if c.canary.MatchString(tag) || c.canary.MatchString(version) {
		channels = append(channels, domain.ChannelCanary)
	}
	if len(channels) == 0 {
		return nil, false
	}
	return channels, true
}

// versionFromTag parses `^v?<strict semver>$` and returns the version without
// the leading `v`.
func versionFromTag(tag string) (string, bool) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return "", false
	}
	version := tag
	if strings.HasPrefix(version, "v") {
		version = version[1:]
	}
	if !domain.ValidVersion(version) {
		return "", false
	}
	return version, true
}

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		if unq, err := strconv.Unquote(s); err == nil {
			s = unq
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt64(n)
	return nil
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	ContentType        string `json:"content_type"`
	Digest             string `json:"digest"`
}

type githubRelease struct {
	ID              flexInt64     `json:"id"`
	TagName         string        `json:"tag_name"`
	Prerelease      bool          `json:"prerelease"`
	Draft           bool          `json:"draft"`
	Name            string        `json:"name"`
	Body            string        `json:"body"`
	HTMLURL         string        `json:"html_url"`
	TargetCommitish string        `json:"target_commitish"`
	PublishedAt     string        `json:"published_at"`
	Assets          []githubAsset `json:"assets"`
}

type githubWebhookPayload struct {
	Action     string `json:"action"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Release *githubRelease `json:"release"`
}

type releaseInput struct {
	Version     string
	Title       string
	Notes       string
	ReleaseTag  string
	ReleaseID   int64
	ForceUpdate bool
	Channels    []string
	Artifacts   []domain.Artifact
}

func parseSHA256Digest(digest string) string {
	digest = strings.TrimSpace(digest)
	if len(digest) < 7 || !strings.EqualFold(digest[:7], "sha256:") {
		return ""
	}
	value := strings.ToLower(digest[7:])
	if !domain.LowerHashValid(value) {
		return ""
	}
	if _, err := hex.DecodeString(value); err != nil {
		return ""
	}
	return value
}

func normalizeArchToken(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "aarch64", "arm64":
		return domain.ArchAarch64
	case "x86_64", "x64", "amd64", "x86-64":
		return domain.ArchX8664
	case "universal":
		return domain.ArchUniversal
	default:
		return ""
	}
}

func contentTypeFor(filename, provided string) string {
	if ct := strings.TrimSpace(provided); ct != "" {
		return ct
	}
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "application/gzip"
	}
	if ct := mime.TypeByExtension(path.Ext(lower)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// classifyReleaseAsset maps a release asset filename to artifact metadata
// using conservative deterministic naming rules.
func classifyReleaseAsset(filename string) (kind, platform, arch string, targets []string, ok bool) {
	if !domain.SafeFilename(filename) {
		return "", "", "", nil, false
	}
	lower := strings.ToLower(filename)
	if strings.HasSuffix(lower, ".sig") {
		return "", "", "", nil, false
	}
	switch {
	case strings.Contains(lower, "updater"):
		kind = "updater"
	case strings.HasSuffix(lower, ".nsis.zip"), strings.HasSuffix(lower, ".msi.zip"),
		strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".appimage.tar.gz"):
		kind = "updater"
	case strings.HasSuffix(lower, ".exe"), strings.HasSuffix(lower, ".msi"),
		strings.HasSuffix(lower, ".dmg"), strings.HasSuffix(lower, ".pkg"),
		strings.HasSuffix(lower, ".deb"), strings.HasSuffix(lower, ".rpm"):
		kind = "installer"
	case strings.HasSuffix(lower, ".zip") && (strings.Contains(lower, "setup") || strings.Contains(lower, "installer")):
		kind = "installer"
	case strings.HasSuffix(lower, ".zip"), strings.HasSuffix(lower, ".appimage"):
		kind = "portable"
	default:
		return "", "", "", nil, false
	}

	switch {
	case strings.HasSuffix(lower, ".exe"), strings.HasSuffix(lower, ".msi"),
		strings.HasSuffix(lower, ".nsis.zip"), strings.HasSuffix(lower, ".msi.zip"),
		strings.Contains(lower, "windows"), strings.Contains(lower, "win64"),
		strings.Contains(lower, "nsis"):
		platform = domain.PlatformWindows
	case strings.HasSuffix(lower, ".dmg"), strings.HasSuffix(lower, ".pkg"),
		strings.Contains(lower, "darwin"), strings.Contains(lower, "macos"),
		strings.Contains(lower, "osx"), strings.Contains(lower, "mac-"),
		strings.Contains(lower, ".app."):
		platform = domain.PlatformDarwin
	case strings.HasSuffix(lower, ".deb"), strings.HasSuffix(lower, ".rpm"),
		strings.Contains(lower, "linux"), strings.Contains(lower, "appimage"):
		platform = domain.PlatformLinux
	case strings.Contains(lower, "mac"), strings.Contains(lower, "darwin"):
		platform = domain.PlatformDarwin
	case strings.Contains(lower, "linux"):
		platform = domain.PlatformLinux
	case strings.Contains(lower, "win"):
		platform = domain.PlatformWindows
	case strings.HasSuffix(lower, ".tar.gz"):
		platform = domain.PlatformLinux
	default:
		platform = domain.PlatformWindows
	}

	arch = domain.ArchX8664
	if strings.Contains(lower, "aarch64") || strings.Contains(lower, "arm64") {
		arch = domain.ArchAarch64
	} else if strings.Contains(lower, "x86_64") || strings.Contains(lower, "x86-64") ||
		strings.Contains(lower, "x64") || strings.Contains(lower, "amd64") {
		arch = domain.ArchX8664
	} else if strings.Contains(lower, "universal") && platform == domain.PlatformDarwin {
		arch = domain.ArchUniversal
	}
	if kind == "updater" && arch != domain.ArchUniversal {
		targets = []string{platform + "-" + arch}
	}
	return kind, platform, arch, targets, true
}

func rolesForArtifactKind(kind string) []string {
	switch kind {
	case "updater":
		return []string{domain.RoleUpdater}
	case "installer":
		return []string{domain.RoleFull, domain.RoleRepair}
	case "portable", "system_managed":
		return []string{domain.RoleFull}
	default:
		return []string{domain.RoleFull}
	}
}

func installMethodForKind(kind string) string {
	switch kind {
	case "updater":
		return domain.InstallMethodInApp
	case "system_managed":
		return domain.InstallMethodSystem
	default:
		return domain.InstallMethodExternal
	}
}

func (h *Handler) fetchSignature(ctx context.Context, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	if h.gitHubToken != "" {
		req.Header.Set("Authorization", "Bearer "+h.gitHubToken)
	}
	req.Header.Set("Accept", "application/octet-stream, text/plain, */*")
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
	if err != nil || len(data) > 64*1024 || !utf8.Valid(data) {
		return ""
	}
	sig := strings.TrimSpace(string(data))
	if sig == "" {
		return ""
	}
	return sig
}

func (h *Handler) classifyGitHubAssets(ctx context.Context, assets []githubAsset) []domain.Artifact {
	byName := map[string]githubAsset{}
	byLower := map[string]githubAsset{}
	for _, a := range assets {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		byName[name] = a
		byLower[strings.ToLower(name)] = a
	}
	out := []domain.Artifact{}
	seen := map[string]bool{}
	for _, asset := range assets {
		filename := strings.TrimSpace(asset.Name)
		if filename == "" || seen[filename] {
			continue
		}
		lower := strings.ToLower(filename)
		if strings.HasSuffix(lower, ".sig") {
			continue
		}
		kind, platform, arch, targets, ok := classifyReleaseAsset(filename)
		if !ok {
			continue
		}
		seen[filename] = true
		a := domain.Artifact{
			ID:              store.NewArtifactID(),
			Platform:        platform,
			Architecture:    arch,
			Kind:            kind,
			Filename:        filename,
			SizeBytes:       asset.Size,
			SHA256:          parseSHA256Digest(asset.Digest),
			ContentType:     contentTypeFor(filename, asset.ContentType),
			Roles:           rolesForArtifactKind(kind),
			InstallMethod:   installMethodForKind(kind),
			IsPublic:        true,
			Ready:           false,
			TargetPlatforms: targets,
			SourceURL:       strings.TrimSpace(asset.BrowserDownloadURL),
		}
		// Pair the signature companion asset if present.
		sigName := filename + ".sig"
		sigAsset, hasSig := byName[sigName]
		if !hasSig {
			sigAsset, hasSig = byLower[strings.ToLower(sigName)]
		}
		if hasSig {
			sn := strings.TrimSpace(sigAsset.Name)
			a.SignatureFilename = &sn
			if sig := h.fetchSignature(ctx, sigAsset.BrowserDownloadURL); sig != "" {
				a.Signature = &sig
			}
		}
		out = append(out, a)
	}
	return out
}

func writeIgnored(c *echo.Context, reason string) error {
	return writeJSON(c, http.StatusAccepted, struct {
		Status string `json:"status"`
		Reason string `json:"reason,omitempty"`
	}{Status: "ignored", Reason: reason})
}

func (h *Handler) githubWebhook(c *echo.Context) error {
	if h.opts.WebhookSecret == "" {
		return errAPI(http.StatusServiceUnavailable, "webhook_unconfigured", "Webhook verification is not configured.")
	}
	data, apiErr := readLimitedBody(c, 10<<20)
	if apiErr != nil {
		return apiErr
	}
	signature := c.Request().Header.Get("X-Hub-Signature-256")
	if !servicekit.VerifyGitHubWebhookSignature(h.opts.WebhookSecret, data, signature) {
		return errAPI(http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature.")
	}
	if event := strings.TrimSpace(c.Request().Header.Get("X-GitHub-Event")); event != "" && event != "release" {
		return writeIgnored(c, "unsupported_event")
	}
	var payload githubWebhookPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "Webhook body must be a JSON object.")
	}
	if payload.Action != "published" && payload.Action != "released" {
		return writeIgnored(c, "unsupported_action")
	}
	if payload.Release == nil {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "release is required.")
	}
	rel := payload.Release
	if rel.Draft {
		return writeIgnored(c, "draft")
	}
	if repo := strings.TrimSpace(payload.Repository.FullName); repo != "" && h.opts.WebhookRepo != "" && !strings.EqualFold(repo, h.opts.WebhookRepo) {
		return writeIgnored(c, "repository_not_allowed")
	}
	if int64(rel.ID) <= 0 {
		return errAPI(http.StatusBadRequest, "invalid_webhook", "release.id must be a positive integer.")
	}
	tag := strings.TrimSpace(rel.TagName)
	version, ok := versionFromTag(tag)
	if !ok {
		return writeIgnored(c, "unrecognized_tag")
	}
	channels, ok := h.ingest.channelsFor(tag, version, rel.Prerelease)
	if !ok {
		return writeIgnored(c, "unrecognized_tag")
	}
	artifacts := h.classifyGitHubAssets(c.Request().Context(), rel.Assets)
	if len(artifacts) == 0 {
		return writeIgnored(c, "no_artifacts")
	}
	title := strings.TrimSpace(rel.Name)
	if title == "" {
		title = "Axolotl " + version
	}
	input := releaseInput{
		Version:    version,
		Title:      title,
		Notes:      rel.Body,
		ReleaseTag: tag,
		ReleaseID:  int64(rel.ID),
		Channels:   channels,
		Artifacts:  artifacts,
	}
	return h.ingestRelease(c, input)
}

// ingestRelease deduplicates incoming releases and creates a pending version
// plus release tasks. Duplicates never resurrect revoked versions or create
// new tasks.
func (h *Handler) ingestRelease(c *echo.Context, input releaseInput) error {
	ctx := c.Request().Context()
	versions, err := h.store.ListVersions(ctx)
	if err != nil {
		return err
	}
	incomingCore := domain.CoreVersion(input.Version)
	for _, v := range versions {
		if v.Version == input.Version {
			if v.ReleaseID != nil && *v.ReleaseID == input.ReleaseID {
				return writeJSON(c, http.StatusAccepted, map[string]any{"status": "duplicate", "version": v.Version})
			}
			return errAPI(http.StatusConflict, "release_conflict", "A version with this version string exists for a different release.")
		}
	}
	for _, v := range versions {
		if v.ReleaseID != nil && *v.ReleaseID == input.ReleaseID {
			return errAPI(http.StatusConflict, "release_conflict", "This release has already been ingested as a different version.")
		}
	}
	for _, v := range versions {
		if v.VersionCore == incomingCore || domain.CoreVersion(v.Version) == incomingCore {
			if v.ReleaseID != nil && *v.ReleaseID == input.ReleaseID {
				return writeJSON(c, http.StatusAccepted, map[string]any{"status": "duplicate", "version": v.Version})
			}
			return errAPI(http.StatusConflict, "release_conflict", "A version with the same SemVer precedence already exists for a different release.")
		}
	}

	now := h.now()
	releaseTag := input.ReleaseTag
	releaseID := input.ReleaseID
	v := domain.Version{
		Version:     input.Version,
		VersionCore: incomingCore,
		Title:       input.Title,
		Notes:       input.Notes,
		Status:      domain.StatusPending,
		ForceUpdate: input.ForceUpdate,
		ReleaseTag:  &releaseTag,
		ReleaseID:   &releaseID,
		Revision:    1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	created, err := h.store.CreateVersion(ctx, v, input.Channels, input.Artifacts)
	if err != nil {
		if errors.Is(err, store.ErrVersionExists) {
			return errAPI(http.StatusConflict, "release_conflict", "A version with this version string or precedence already exists.")
		}
		return err
	}
	tasks := []domain.ReleaseTask{
		{ID: store.NewTaskID(), Version: created.Version, Plugin: domain.PluginAssetsStage, Position: 0, Required: true, State: domain.TaskPending, CreatedAt: now, UpdatedAt: now},
		{ID: store.NewTaskID(), Version: created.Version, Plugin: domain.PluginArtifactVerify, Position: 1, Required: true, State: domain.TaskPending, CreatedAt: now, UpdatedAt: now},
		{ID: store.NewTaskID(), Version: created.Version, Plugin: domain.PluginAssetsPrune, Position: 2, Required: false, State: domain.TaskPending, CreatedAt: now, UpdatedAt: now},
	}
	if err := h.store.CreateReleaseTasks(ctx, tasks); err != nil {
		_, _ = h.store.DeleteVersion(ctx, created.Version)
		return err
	}
	if h.worker != nil {
		h.worker.Wake()
	}
	return writeJSON(c, http.StatusAccepted, map[string]any{
		"status":     "accepted",
		"version":    created.Version,
		"release_id": input.ReleaseID,
	})
}
