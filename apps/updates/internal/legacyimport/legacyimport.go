// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package legacyimport implements the one-time import of versions, artifacts
// and rollout plans from the legacy Axolotl Update Server into the updates
// service database and assets service.
package legacyimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
)

const (
	// DefaultTimeout is the default timeout applied to each HTTP call.
	DefaultTimeout = 30 * time.Second
	// DefaultAssetsInternalURL is the default internal assets service origin.
	DefaultAssetsInternalURL = "http://127.0.0.1:8083"
	// stageCallTimeout bounds one long-running assets stage request; the assets
	// service downloads the whole release (default per-request timeout 30m), so
	// the short per-metadata-call timeout must not apply here.
	stageCallTimeout = 45 * time.Minute
)

// Version result actions in the import summary.
const (
	ResultImported = "imported"
	ResultExists   = "exists"
	ResultSkipped  = "skipped"
	ResultConflict = "conflict"
	ResultFailed   = "failed"
)

// Options configures one legacy import run.
type Options struct {
	LegacyOrigin   string
	LegacyDistBase string
	// LegacyFetchBase optionally separates the URL prefix used to download
	// artifacts/signatures (e.g. a loopback mirror) from the public dist base
	// stored in artifact source_url. Empty defaults to LegacyDistBase.
	LegacyFetchBase      string
	AssetsInternalURL    string
	InternalServiceToken string
	Only                 []string
	DryRun               bool
	SkipAssets           bool
	// PrunedAssets registers metadata-only pruned manifest rows in the assets
	// service (no downloads) so /dist requests fall back to GitHub with 302.
	PrunedAssets bool
	Timeout      time.Duration
}

// Deps supplies injectable dependencies for Run.
type Deps struct {
	Store      store.Store
	Assets     *assetsclient.Client
	HTTPClient *http.Client
	Now        func() time.Time
}

// VersionResult reports the outcome for one legacy version.
type VersionResult struct {
	Version string `json:"version"`
	Action  string `json:"action"`
	Reason  string `json:"reason,omitempty"`
}

// Summary is the JSON summary printed by the import-legacy command.
type Summary struct {
	LegacyOrigin string          `json:"legacy_origin"`
	DryRun       bool            `json:"dry_run"`
	Fetched      int             `json:"fetched"`
	Imported     int             `json:"imported"`
	Skipped      int             `json:"skipped"`
	Failed       int             `json:"failed"`
	Versions     []VersionResult `json:"versions"`
}

// HasFailures reports whether any version failed or conflicted.
func (s Summary) HasFailures() bool {
	if s.Failed > 0 {
		return true
	}
	for _, r := range s.Versions {
		if r.Action == ResultFailed || r.Action == ResultConflict {
			return true
		}
	}
	return false
}

func (s *Summary) add(result VersionResult) {
	if s.Versions == nil {
		s.Versions = []VersionResult{}
	}
	s.Versions = append(s.Versions, result)
	switch result.Action {
	case ResultImported:
		s.Imported++
	case ResultExists, ResultSkipped:
		s.Skipped++
	default:
		// failed and conflict both require operator attention and exit non-zero.
		s.Failed++
	}
}

func parseOnlyList(only []string) (map[string]bool, []string) {
	set := map[string]bool{}
	ordered := []string{}
	for _, item := range only {
		for _, part := range strings.Split(item, ",") {
			part = strings.TrimSpace(part)
			if part == "" || set[part] {
				continue
			}
			set[part] = true
			ordered = append(ordered, part)
		}
	}
	return set, ordered
}

// Run fetches the legacy catalog, maps and validates each version, stages
// public artifacts unless skipped, and imports each version atomically. HTTP
// or JSON errors from the legacy catalog abort before any writes; per-version
// mapping/staging/persistence errors are recorded in the summary and do not
// stop the remaining versions.
func Run(ctx context.Context, opts Options, deps Deps) (Summary, error) {
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	if opts.PrunedAssets && opts.SkipAssets {
		return Summary{}, errors.New("--pruned-assets cannot be combined with --skip-assets")
	}
	origin := strings.TrimRight(strings.TrimSpace(opts.LegacyOrigin), "/")
	if origin == "" {
		return Summary{}, errors.New("legacy origin is required (--legacy-origin or LEGACY_UPDATE_ORIGIN)")
	}
	parsedOrigin, err := url.Parse(origin)
	if err != nil || (parsedOrigin.Scheme != "http" && parsedOrigin.Scheme != "https") || parsedOrigin.Host == "" {
		return Summary{}, fmt.Errorf("invalid legacy origin %q", opts.LegacyOrigin)
	}
	distBase := strings.TrimRight(strings.TrimSpace(opts.LegacyDistBase), "/")
	if distBase == "" {
		distBase = origin + "/dist"
	}
	fetchBase := strings.TrimRight(strings.TrimSpace(opts.LegacyFetchBase), "/")
	if fetchBase == "" {
		fetchBase = distBase
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	onlySet, requestedOnly := parseOnlyList(opts.Only)

	summary := Summary{
		LegacyOrigin: origin,
		DryRun:       opts.DryRun,
		Versions:     []VersionResult{},
	}
	httpClient := deps.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}

	var assets *assetsclient.Client
	if !opts.DryRun {
		if deps.Store == nil {
			return summary, errors.New("database store is required unless --dry-run is set")
		}
		if !opts.SkipAssets {
			assets = deps.Assets
			if assets == nil {
				base := strings.TrimRight(strings.TrimSpace(opts.AssetsInternalURL), "/")
				if base == "" {
					base = DefaultAssetsInternalURL
				}
				token := strings.TrimSpace(opts.InternalServiceToken)
				if token == "" {
					return summary, errors.New("internal service token is required unless --skip-assets or --dry-run is set (--internal-service-token or INTERNAL_SERVICE_TOKEN)")
				}
				assets = assetsclient.New(base, token, httpClient)
			}
			if !assets.Configured() {
				return summary, errors.New("assets internal URL is required unless --skip-assets is set")
			}
		}
	}

	rawVersions, err := fetchLegacyVersions(ctx, httpClient, origin, timeout)
	if err != nil {
		return summary, err
	}
	summary.Fetched = len(rawVersions)

	existingByVersion := map[string]domain.Version{}
	existingByCore := map[string]domain.Version{}
	if !opts.DryRun {
		existing, err := deps.Store.ListVersions(ctx)
		if err != nil {
			return summary, fmt.Errorf("list existing versions: %w", err)
		}
		for _, v := range existing {
			existingByVersion[v.Version] = v
			existingByCore[v.VersionCore] = v
		}
	}
	fetchedVersions := map[string]bool{}

	for idx, raw := range rawVersions {
		lv, decodeErr := decodeLegacyVersion(raw)
		version := ""
		if decodeErr == nil {
			version = strings.TrimSpace(lv.Version)
		} else {
			version = probeLegacyVersion(raw)
		}
		if version != "" {
			fetchedVersions[version] = true
		}
		if len(onlySet) > 0 && !onlySet[version] {
			summary.add(VersionResult{Version: version, Action: ResultSkipped, Reason: "not_selected"})
			continue
		}
		if decodeErr != nil {
			summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: "decode legacy version: " + decodeErr.Error()})
			continue
		}
		status := strings.ToLower(strings.TrimSpace(lv.Status))
		switch status {
		case "":
			summary.add(VersionResult{Version: version, Action: ResultSkipped, Reason: "status_empty"})
			continue
		case domain.StatusDraft:
			summary.add(VersionResult{Version: version, Action: ResultSkipped, Reason: "status_draft"})
			continue
		case "deleted":
			summary.add(VersionResult{Version: version, Action: ResultSkipped, Reason: "status_deleted"})
			continue
		case domain.StatusPublished, domain.StatusRevoked:
		default:
			summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: fmt.Sprintf("unsupported legacy status %q", lv.Status)})
			continue
		}
		now := nowFn().UTC()
		mapped, err := mapLegacyVersion(lv, version, distBase, fetchBase, now)
		if err != nil {
			summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: err.Error()})
			continue
		}
		if opts.DryRun {
			summary.add(VersionResult{Version: version, Action: ResultImported})
			continue
		}

		_, exactExists := existingByVersion[mapped.Version.Version]
		_, coreExists := existingByCore[mapped.Version.VersionCore]
		if exactExists || coreExists {
			// Existence check happens before staging so re-runs never touch assets.
			outcome, err := deps.Store.ImportLegacyVersion(ctx, store.LegacyImportInput{
				Version:   mapped.Version,
				Channels:  mapped.Channels,
				Artifacts: mapped.Artifacts,
				Plans:     mapped.Plans,
				Audit:     buildAudit(origin, mapped, nowFn().UTC(), idx),
			})
			if err == nil && outcome.Action == store.ImportActionExists && opts.PrunedAssets && assets != nil {
				if rerr := registerPrunedArtifacts(ctx, assets, mapped, timeout); rerr != nil {
					summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: "assets manifest register failed: " + rerr.Error()})
					continue
				}
			}
			recordOutcome(&summary, version, outcome, err)
			continue
		}

		if opts.PrunedAssets && assets != nil {
			if err := registerPrunedArtifacts(ctx, assets, mapped, timeout); err != nil {
				summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: "assets manifest register failed: " + err.Error()})
				continue
			}
		} else {
			if !opts.SkipAssets {
				if err := populateSignatures(ctx, httpClient, &mapped, timeout); err != nil {
					summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: "signature fetch failed: " + err.Error()})
					continue
				}
			}
			if !opts.SkipAssets && assets != nil {
				staged, err := stageArtifacts(ctx, assets, mapped, fetchBase)
				if err != nil {
					summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: "assets stage failed: " + err.Error()})
					continue
				}
				mapped.Artifacts = staged
			}
		}
		outcome, err := deps.Store.ImportLegacyVersion(ctx, store.LegacyImportInput{
			Version:   mapped.Version,
			Channels:  mapped.Channels,
			Artifacts: mapped.Artifacts,
			Plans:     mapped.Plans,
			Audit:     buildAudit(origin, mapped, nowFn().UTC(), idx),
		})
		recordOutcome(&summary, version, outcome, err)
	}

	for _, requested := range requestedOnly {
		if !fetchedVersions[requested] {
			summary.add(VersionResult{Version: requested, Action: ResultFailed, Reason: "not_found_in_legacy"})
		}
	}
	return summary, nil
}

func recordOutcome(summary *Summary, version string, outcome store.ImportOutcome, err error) {
	if err != nil {
		summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: err.Error()})
		return
	}
	switch outcome.Action {
	case store.ImportActionImported:
		summary.add(VersionResult{Version: version, Action: ResultImported})
	case store.ImportActionExists:
		summary.add(VersionResult{Version: version, Action: ResultExists, Reason: outcome.Reason})
	case store.ImportActionConflict:
		summary.add(VersionResult{Version: version, Action: ResultConflict, Reason: outcome.Reason})
	default:
		summary.add(VersionResult{Version: version, Action: ResultFailed, Reason: fmt.Sprintf("unexpected import outcome %q", outcome.Action)})
	}
}

func buildAudit(origin string, mapped mappedVersion, now time.Time, seq int) domain.AuditLog {
	channel := ""
	if len(mapped.Channels) > 0 {
		channel = mapped.Channels[0]
	}
	now = now.UTC()
	return domain.AuditLog{
		Operator:  "legacy-import",
		Action:    "import_legacy",
		Version:   mapped.Version.Version,
		Channel:   channel,
		Reason:    "legacy import from " + origin,
		RequestID: fmt.Sprintf("import-legacy:%d", now.UnixNano()+int64(seq)),
		CreatedAt: now,
	}
}

func fetchLegacyVersions(ctx context.Context, client *http.Client, origin string, timeout time.Duration) ([]json.RawMessage, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	endpoint := origin + "/api/versions"
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build legacy versions request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch legacy versions from %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("read legacy versions response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 512 {
			msg = msg[:512]
		}
		return nil, fmt.Errorf("legacy server GET /api/versions returned HTTP %d: %s", resp.StatusCode, msg)
	}
	var envelope struct {
		Versions []json.RawMessage `json:"versions"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode legacy versions response: %w", err)
	}
	if envelope.Versions == nil {
		return []json.RawMessage{}, nil
	}
	return envelope.Versions, nil
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// registerPrunedArtifacts records metadata-only (pruned) manifest rows for the
// version in the assets service so /dist requests answer with the GitHub 302
// fallback instead of downloading files.
func registerPrunedArtifacts(ctx context.Context, assets *assetsclient.Client, mapped mappedVersion, timeout time.Duration) error {
	req := assetsclient.RegisterRequest{
		Channels:  append([]string(nil), mapped.Channels...),
		Artifacts: []assetsclient.RegisterArtifact{},
	}
	if mapped.Version.ReleaseTag != nil {
		req.ReleaseTag = *mapped.Version.ReleaseTag
	}
	if mapped.Version.ReleaseID != nil {
		v := *mapped.Version.ReleaseID
		req.ReleaseID = &v
	}
	req.Revoked = mapped.Version.Status == domain.StatusRevoked
	for _, a := range mapped.Artifacts {
		if !a.IsPublic {
			continue
		}
		req.Artifacts = append(req.Artifacts, assetsclient.RegisterArtifact{
			Filename:  a.Filename,
			SizeBytes: a.SizeBytes,
			SHA256:    a.SHA256,
		})
		if ref, ok := mapped.SignatureFiles[a.Filename]; ok {
			size := int64(0)
			if ref.SizeBytes != nil {
				size = *ref.SizeBytes
			}
			req.Artifacts = append(req.Artifacts, assetsclient.RegisterArtifact{
				Filename:    ref.Filename,
				SizeBytes:   size,
				SHA256:      ref.SHA256,
				SignatureOf: a.Filename,
			})
		}
	}
	if len(req.Artifacts) == 0 {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := assets.RegisterPruned(callCtx, mapped.Version.Version, req)
	if err != nil {
		return err
	}
	if resp.Version != "" && resp.Version != mapped.Version.Version {
		return fmt.Errorf("assets manifest register returned version %q for %q", resp.Version, mapped.Version.Version)
	}
	return nil
}

func stageArtifacts(ctx context.Context, assets *assetsclient.Client, mapped mappedVersion, fetchBase string) ([]domain.Artifact, error) {
	artifacts := make([]domain.Artifact, len(mapped.Artifacts))
	copy(artifacts, mapped.Artifacts)
	req := assetsclient.StageRequest{
		Channels:  append([]string(nil), mapped.Channels...),
		Artifacts: []assetsclient.StageArtifact{},
	}
	if mapped.Version.ReleaseTag != nil {
		req.ReleaseTag = *mapped.Version.ReleaseTag
	}
	if mapped.Version.ReleaseID != nil {
		req.ReleaseID = *mapped.Version.ReleaseID
	}
	requested := map[string]int{}
	for i := range artifacts {
		a := &artifacts[i]
		if !a.IsPublic {
			continue
		}
		if !isHTTPURL(a.SourceURL) {
			continue
		}
		item := assetsclient.StageArtifact{
			Filename:  a.Filename,
			URL:       strings.TrimRight(fetchBase, "/") + "/" + mapped.Version.Version + "/" + a.Filename,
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
		requested[a.Filename] = i
	}
	if len(req.Artifacts) == 0 {
		return artifacts, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, stageCallTimeout)
	defer cancel()
	resp, err := assets.Stage(callCtx, mapped.Version.Version, req)
	if err != nil {
		return nil, err
	}
	if resp.Version != "" && resp.Version != mapped.Version.Version {
		return nil, fmt.Errorf("assets stage returned version %q for %q", resp.Version, mapped.Version.Version)
	}
	stored := make(map[string]assetsclient.StoredArtifact, len(resp.Stored))
	for _, s := range resp.Stored {
		fn := strings.TrimSpace(s.Filename)
		if fn == "" {
			continue
		}
		stored[fn] = s
	}
	for filename, idx := range requested {
		s, ok := stored[filename]
		if !ok {
			return nil, fmt.Errorf("assets stage response is missing stored artifact %q", filename)
		}
		a := &artifacts[idx]
		if sha := strings.ToLower(strings.TrimSpace(s.SHA256)); sha != "" {
			if !domain.LowerHashValid(sha) {
				return nil, fmt.Errorf("assets stage returned invalid sha256 for %q", filename)
			}
			a.SHA256 = sha
		}
		if s.SizeBytes < 0 {
			return nil, fmt.Errorf("assets stage returned negative size for %q", filename)
		}
		if s.SizeBytes > 0 {
			a.SizeBytes = s.SizeBytes
		}
		a.Ready = true
	}
	return artifacts, nil
}
