// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package publisher implements the asynchronous release publishing task
// pipeline and its built-in plugins.
package publisher

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/Masterminds/semver/v3"
)

// PluginEnv is passed to plugins so they can access shared dependencies.
type PluginEnv struct {
	Store  store.Store
	Assets *assetsclient.Client
	Now    func() time.Time
	Logger *slog.Logger
}

// Plugin is one publishing pipeline step.
type Plugin interface {
	Name() string
	Run(ctx context.Context, env PluginEnv, version string, task domain.ReleaseTask) (log string, err error)
}

// Registry maps plugin names to implementations.
type Registry struct {
	plugins map[string]Plugin
}

// NewRegistry creates an empty plugin registry.
func NewRegistry() *Registry {
	return &Registry{plugins: map[string]Plugin{}}
}

// Register adds a plugin. Duplicate or empty names are errors.
func (r *Registry) Register(p Plugin) error {
	if p == nil || strings.TrimSpace(p.Name()) == "" {
		return fmt.Errorf("plugin must have a non-empty name")
	}
	if _, exists := r.plugins[p.Name()]; exists {
		return fmt.Errorf("plugin %q already registered", p.Name())
	}
	r.plugins[p.Name()] = p
	return nil
}

// Get returns a registered plugin by name.
func (r *Registry) Get(name string) (Plugin, bool) {
	p, ok := r.plugins[name]
	return p, ok
}

// DefaultRegistry returns a registry with the built-in plugins registered.
func DefaultRegistry() *Registry {
	r := NewRegistry()
	_ = r.Register(assetsStagePlugin{})
	_ = r.Register(artifactVerifyPlugin{})
	_ = r.Register(assetsPrunePlugin{})
	return r
}

type assetsStagePlugin struct{}

func (assetsStagePlugin) Name() string { return domain.PluginAssetsStage }

func (assetsStagePlugin) Run(ctx context.Context, env PluginEnv, version string, _ domain.ReleaseTask) (string, error) {
	v, err := env.Store.GetVersion(ctx, version)
	if err != nil {
		return "", fmt.Errorf("load version: %w", err)
	}
	if v.Status == domain.StatusRevoked {
		return "", fmt.Errorf("version is revoked; refusing to stage")
	}
	if len(v.Artifacts) == 0 {
		return "", fmt.Errorf("version has no artifacts to stage")
	}
	if env.Assets == nil || !env.Assets.Configured() {
		return "", fmt.Errorf("assets service is not configured (ASSETS_INTERNAL_URL is empty)")
	}
	req := assetsclient.StageRequest{
		Channels:  append([]string(nil), v.Channels...),
		Artifacts: make([]assetsclient.StageArtifact, 0, len(v.Artifacts)),
	}
	if v.ReleaseTag != nil {
		req.ReleaseTag = *v.ReleaseTag
	}
	if v.ReleaseID != nil {
		req.ReleaseID = *v.ReleaseID
	}
	for _, a := range v.Artifacts {
		item := assetsclient.StageArtifact{
			Filename:  a.Filename,
			URL:       a.SourceURL,
			SizeBytes: a.SizeBytes,
			SHA256:    a.SHA256,
		}
		if a.SignatureFilename != nil {
			item.SignatureFilename = *a.SignatureFilename
		}
		if a.Signature != nil {
			item.Signature = *a.Signature
		}
		req.Artifacts = append(req.Artifacts, item)
	}
	resp, err := env.Assets.Stage(ctx, version, req)
	if err != nil {
		return "", fmt.Errorf("assets stage failed: %w", err)
	}
	if resp.Version != "" && resp.Version != version {
		return "", fmt.Errorf("assets stage returned version %q for %q", resp.Version, version)
	}
	stored := make(map[string]assetsclient.StoredArtifact, len(resp.Stored))
	for _, s := range resp.Stored {
		if strings.TrimSpace(s.Filename) == "" {
			continue
		}
		stored[s.Filename] = s
	}
	updates := make([]domain.StageArtifactUpdate, 0, len(v.Artifacts))
	storedCount := 0
	for _, a := range v.Artifacts {
		s, ok := stored[a.Filename]
		if !ok {
			updates = append(updates, domain.StageArtifactUpdate{Filename: a.Filename, Stored: false})
			continue
		}
		storedCount++
		sha := strings.ToLower(strings.TrimSpace(s.SHA256))
		updates = append(updates, domain.StageArtifactUpdate{
			Filename:     a.Filename,
			SizeBytes:    s.SizeBytes,
			SHA256:       sha,
			RelativePath: s.RelativePath,
			ContentType:  s.ContentType,
			Stored:       true,
		})
	}
	if _, err := env.Store.UpdateArtifactsAfterStage(ctx, version, updates, env.Now()); err != nil {
		return "", fmt.Errorf("record staged artifacts: %w", err)
	}
	logMsg := fmt.Sprintf("staged %d of %d artifacts", storedCount, len(v.Artifacts))
	if storedCount != len(v.Artifacts) {
		return logMsg, fmt.Errorf("assets service stored %d of %d artifacts", storedCount, len(v.Artifacts))
	}
	return logMsg, nil
}

type artifactVerifyPlugin struct{}

func (artifactVerifyPlugin) Name() string { return domain.PluginArtifactVerify }

func isUpdater(a domain.Artifact) bool {
	return a.Kind == "updater" || a.HasRole(domain.RoleUpdater)
}

func artifactValidForPublish(a domain.Artifact) (bool, string) {
	if strings.TrimSpace(a.Filename) == "" || !domain.SafeFilename(a.Filename) {
		return false, "invalid filename"
	}
	if a.SizeBytes <= 0 {
		return false, "size_bytes must be greater than zero"
	}
	if !domain.ValidPlatform(a.Platform) {
		return false, "invalid platform"
	}
	if !domain.ValidArch(a.Architecture) && a.Architecture != domain.ArchUniversal {
		return false, "invalid architecture"
	}
	if strings.TrimSpace(a.Kind) == "" {
		return false, "kind is required"
	}
	if len(a.Roles) == 0 {
		return false, "roles are required"
	}
	for _, r := range a.Roles {
		if !domain.ValidRole(r) {
			return false, "invalid role " + r
		}
	}
	if !domain.LowerHashValid(a.SHA256) {
		return false, "valid sha256 is required"
	}
	if isUpdater(a) {
		if a.Signature == nil || strings.TrimSpace(*a.Signature) == "" {
			return false, "updater signature is required"
		}
	}
	return true, ""
}

func (artifactVerifyPlugin) Run(ctx context.Context, env PluginEnv, version string, _ domain.ReleaseTask) (string, error) {
	v, err := env.Store.GetVersion(ctx, version)
	if err != nil {
		return "", fmt.Errorf("load version: %w", err)
	}
	if v.Status == domain.StatusRevoked {
		return "", fmt.Errorf("version is revoked; refusing to verify")
	}
	if len(v.Artifacts) == 0 {
		return "", fmt.Errorf("version has no artifacts")
	}
	readiness := make(map[string]bool, len(v.Artifacts))
	issues := []string{}
	updaterPlatforms := map[string]bool{}
	nonUpdaterPlatforms := map[string]bool{}
	representedPlatforms := map[string]bool{}
	for _, a := range v.Artifacts {
		representedPlatforms[a.Platform] = true
		ok, reason := artifactValidForPublish(a)
		readiness[a.Filename] = ok
		if !ok {
			issues = append(issues, fmt.Sprintf("%s: %s", a.Filename, reason))
			continue
		}
		if isUpdater(a) {
			updaterPlatforms[a.Platform] = true
			if len(a.TargetPlatforms) > 0 {
				for _, tp := range a.TargetPlatforms {
					if strings.HasPrefix(tp, a.Platform+"-") {
						updaterPlatforms[a.Platform] = true
					}
				}
			}
		} else {
			nonUpdaterPlatforms[a.Platform] = true
		}
	}
	platforms := make([]string, 0, len(representedPlatforms))
	for p := range representedPlatforms {
		platforms = append(platforms, p)
	}
	sort.Strings(platforms)
	for _, p := range platforms {
		if !updaterPlatforms[p] && !nonUpdaterPlatforms[p] {
			issues = append(issues, fmt.Sprintf("platform %s has no ready updater or non-updater artifact", p))
		}
	}
	if _, err := env.Store.UpdateArtifactsReadiness(ctx, version, readiness, env.Now()); err != nil {
		return "", fmt.Errorf("record artifact readiness: %w", err)
	}
	if len(issues) > 0 {
		msg := strings.Join(issues, "; ")
		return msg, fmt.Errorf("artifact verification failed: %s", msg)
	}
	return fmt.Sprintf("verified %d artifacts across %d platforms", len(v.Artifacts), len(platforms)), nil
}

type assetsPrunePlugin struct{}

func (assetsPrunePlugin) Name() string { return domain.PluginAssetsPrune }

func computeKeepSet(versions []domain.Version, channels []domain.Channel) []string {
	keep := map[string]bool{}
	for _, v := range versions {
		if v.Status == domain.StatusPending {
			keep[v.Version] = true
		}
	}
	for _, ch := range channels {
		type candidate struct {
			version string
			sem     *semver.Version
		}
		cands := []candidate{}
		for _, v := range versions {
			if v.Status != domain.StatusPublished {
				continue
			}
			member := false
			for _, c := range v.Channels {
				if c == ch.Key {
					member = true
					break
				}
			}
			if !member {
				continue
			}
			sv, err := semver.StrictNewVersion(v.Version)
			if err != nil {
				continue
			}
			cands = append(cands, candidate{version: v.Version, sem: sv})
		}
		sort.SliceStable(cands, func(i, j int) bool {
			if cmp := cands[i].sem.Compare(cands[j].sem); cmp != 0 {
				return cmp > 0
			}
			return cands[i].version > cands[j].version
		})
		for i := 0; i < len(cands) && i < 3; i++ {
			keep[cands[i].version] = true
		}
	}
	out := make([]string, 0, len(keep))
	for v := range keep {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func (assetsPrunePlugin) Run(ctx context.Context, env PluginEnv, _ string, _ domain.ReleaseTask) (string, error) {
	versions, err := env.Store.ListVersions(ctx)
	if err != nil {
		return "", fmt.Errorf("list versions: %w", err)
	}
	channels, err := env.Store.ListChannels(ctx)
	if err != nil {
		return "", fmt.Errorf("list channels: %w", err)
	}
	keep := computeKeepSet(versions, channels)
	if env.Assets == nil || !env.Assets.Configured() {
		return "", fmt.Errorf("assets service is not configured (ASSETS_INTERNAL_URL is empty)")
	}
	resp, err := env.Assets.Prune(ctx, keep)
	if err != nil {
		return fmt.Sprintf("keep=%s", strings.Join(keep, ",")), fmt.Errorf("assets prune failed: %w", err)
	}
	logMsg := fmt.Sprintf("pruned assets; kept %d versions", len(keep))
	if resp != "" {
		logMsg += ": " + resp
	}
	return logMsg, nil
}
