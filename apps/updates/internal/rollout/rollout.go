// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package rollout contains the pure staged-rollout resolution engine. It has
// no database or HTTP dependencies and is deterministic for a given catalog,
// client context and clock.
package rollout

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Masterminds/semver/v3"
)

// ClientContext is the validated client declaration used for resolution.
type ClientContext struct {
	Source         string
	CurrentVersion string
	Channel        string
	Platform       string
	Arch           string
	PackageKind    string
	InstallID      string
	Priority       bool
	Language       string
}

// PlanKey identifies a rollout plan.
type PlanKey struct {
	Version     string
	Channel     string
	Platform    string
	PackageKind string
}

// TargetKey identifies a minimum-supported rule.
type TargetKey struct {
	Channel     string
	Platform    string
	PackageKind string
}

// Catalog is an immutable snapshot of the catalog used for one resolution.
type Catalog struct {
	Channels     map[string]domain.Channel
	Versions     map[string]domain.Version
	VersionList  []domain.Version
	Plans        map[PlanKey]domain.Plan
	MinSupported map[TargetKey]domain.MinSupported
}

// NewCatalog builds a Catalog from slices.
func NewCatalog(channels []domain.Channel, versions []domain.Version, plans []domain.Plan, mins []domain.MinSupported) Catalog {
	cat := Catalog{
		Channels:     make(map[string]domain.Channel, len(channels)),
		Versions:     make(map[string]domain.Version, len(versions)),
		VersionList:  append([]domain.Version(nil), versions...),
		Plans:        make(map[PlanKey]domain.Plan, len(plans)),
		MinSupported: make(map[TargetKey]domain.MinSupported, len(mins)),
	}
	for _, c := range channels {
		cat.Channels[c.Key] = c
	}
	for _, v := range versions {
		cat.Versions[v.Version] = v
	}
	for _, p := range plans {
		cat.Plans[PlanKey{Version: p.Version, Channel: p.Channel, Platform: p.Platform, PackageKind: p.PackageKind}] = p
	}
	for _, m := range mins {
		cat.MinSupported[TargetKey{Channel: m.Channel, Platform: m.Platform, PackageKind: m.PackageKind}] = m
	}
	return cat
}

// Recommendation is the resolved update recommendation.
type Recommendation struct {
	Version         string
	Title           string
	Notes           string
	SizeBytes       int64
	UpgradeMethod   string
	InstructionsURL string
	UpgradeHint     string
	Artifacts       []domain.Artifact
	PublishedAt     time.Time
}

// RepairBlock is the manual repair guidance when force-update cannot be used.
type RepairBlock struct {
	Available         bool   `json:"available"`
	Message           string `json:"message"`
	HelpURL           string `json:"help_url,omitempty"`
	ManualDownloadURL string `json:"manual_download_url,omitempty"`
}

// Result is the full resolution output.
type Result struct {
	Channel     string
	Recommended *Recommendation
	ForceUpdate bool
	Repair      *RepairBlock
	Notices     []domain.RevocationNotice
	Revision    string
	CheckedAt   time.Time
}

var (
	// ErrUnknownChannel is returned when the channel is not configured.
	ErrUnknownChannel = errors.New("unknown channel")
	// ErrInvalidVersion is returned when the client version is not SemVer.
	ErrInvalidVersion = errors.New("invalid version")
)

// Bucket computes the stable rollout bucket (0..9999) for an install id and
// plan salt using HMAC-SHA256(salt, install_id). The bucket is independent of
// platform, architecture, IP and user agent.
func Bucket(salt, installID string) uint32 {
	mac := hmac.New(sha256.New, []byte(salt))
	_, _ = mac.Write([]byte(installID))
	sum := mac.Sum(nil)
	return uint32(binary.BigEndian.Uint64(sum[:8]) % 10000)
}

func artifactMatchesTarget(a domain.Artifact, platform, arch string) bool {
	if !a.Ready {
		return false
	}
	if arch != "" && a.Architecture != "" && a.Architecture != arch && a.Architecture != domain.ArchUniversal {
		return false
	}
	if a.Platform == platform || a.Platform == platform+"-"+arch {
		return true
	}
	if arch == "" && strings.HasPrefix(a.Platform, platform+"-") {
		return true
	}
	for _, tp := range a.TargetPlatforms {
		if tp == platform || tp == platform+"-"+arch {
			return true
		}
	}
	return false
}

func isUpdaterArtifact(a domain.Artifact) bool {
	if a.Kind != "updater" {
		return false
	}
	if len(a.Roles) == 0 {
		return true
	}
	return a.HasRole(domain.RoleUpdater)
}

func artifactIncluded(a domain.Artifact, packageKind string) bool {
	if a.Kind == packageKind {
		return true
	}
	return isUpdaterArtifact(a)
}

func usableArtifacts(v domain.Version, ctx ClientContext) []domain.Artifact {
	out := []domain.Artifact{}
	for _, a := range v.Artifacts {
		if !artifactMatchesTarget(a, ctx.Platform, ctx.Arch) {
			continue
		}
		if !artifactIncluded(a, ctx.PackageKind) {
			continue
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		rank := func(a domain.Artifact) int {
			switch {
			case a.Kind == ctx.PackageKind:
				return 0
			case a.Kind != "updater":
				return 1
			default:
				return 2
			}
		}
		if ri, rj := rank(out[i]), rank(out[j]); ri != rj {
			return ri < rj
		}
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].Filename != out[j].Filename {
			return out[i].Filename < out[j].Filename
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func hasRepairArtifact(v domain.Version, ctx ClientContext) bool {
	for _, a := range v.Artifacts {
		if !artifactMatchesTarget(a, ctx.Platform, ctx.Arch) {
			continue
		}
		if a.HasRole(domain.RoleRepair) {
			return true
		}
	}
	return false
}

type candidate struct {
	version *semver.Version
	value   domain.Version
	plan    domain.Plan
}

func lookupMinSupported(cat Catalog, channel, platform, arch, packageKind string) (domain.MinSupported, bool) {
	target := platform + "-" + arch
	keys := []TargetKey{
		{Channel: channel, Platform: platform, PackageKind: packageKind},
		{Channel: channel, Platform: target, PackageKind: packageKind},
		{Channel: channel, Platform: platform, PackageKind: "*"},
		{Channel: channel, Platform: target, PackageKind: "*"},
		{Channel: channel, Platform: platform, PackageKind: ""},
		{Channel: channel, Platform: target, PackageKind: ""},
	}
	for _, k := range keys {
		if rule, ok := cat.MinSupported[k]; ok {
			return rule, true
		}
	}
	return domain.MinSupported{}, false
}

func defaultInstallMethod(a domain.Artifact) string {
	if domain.ValidInstallMethod(a.InstallMethod) {
		return a.InstallMethod
	}
	switch a.Kind {
	case "updater":
		return domain.InstallMethodInApp
	case "system_managed":
		return domain.InstallMethodSystem
	default:
		return domain.InstallMethodExternal
	}
}

func buildRecommendation(v domain.Version, ctx ClientContext, arts []domain.Artifact, now time.Time) *Recommendation {
	if len(arts) == 0 {
		return nil
	}
	primary := arts[0]
	title := v.Title
	if title == "" {
		title = "Axolotl " + v.Version
	}
	published := now
	if v.PublishedAt != nil {
		published = v.PublishedAt.UTC()
	} else if !v.UpdatedAt.IsZero() {
		published = v.UpdatedAt.UTC()
	}
	rec := &Recommendation{
		Version:       v.Version,
		Title:         title,
		Notes:         v.Notes,
		SizeBytes:     primary.SizeBytes,
		UpgradeMethod: defaultInstallMethod(primary),
		Artifacts:     append([]domain.Artifact(nil), arts...),
		PublishedAt:   published,
	}
	if primary.InstructionsURL != nil {
		rec.InstructionsURL = *primary.InstructionsURL
	}
	if primary.UpgradeHint != nil {
		rec.UpgradeHint = *primary.UpgradeHint
	}
	return rec
}

type revisionRecommendation struct {
	Version         string             `json:"version"`
	Title           string             `json:"title"`
	Notes           string             `json:"notes"`
	SizeBytes       int64              `json:"size_bytes"`
	UpgradeMethod   string             `json:"upgrade_method"`
	InstructionsURL string             `json:"instructions_url,omitempty"`
	UpgradeHint     string             `json:"upgrade_hint,omitempty"`
	Artifacts       []revisionArtifact `json:"artifacts"`
}

type revisionArtifact struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Platform  string `json:"platform"`
	Arch      string `json:"arch"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

type revisionInput struct {
	Channel        string                    `json:"channel"`
	CurrentVersion string                    `json:"current_version"`
	Platform       string                    `json:"platform"`
	Arch           string                    `json:"arch"`
	PackageKind    string                    `json:"package_kind"`
	Recommended    *revisionRecommendation   `json:"recommended"`
	ForceUpdate    bool                      `json:"force_update"`
	Repair         *RepairBlock              `json:"repair"`
	Notices        []domain.RevocationNotice `json:"notices"`
}

func computeRevision(ctx ClientContext, channel string, rec *Recommendation, force bool, repair *RepairBlock, notices []domain.RevocationNotice) string {
	in := revisionInput{
		Channel:        channel,
		CurrentVersion: ctx.CurrentVersion,
		Platform:       ctx.Platform,
		Arch:           ctx.Arch,
		PackageKind:    ctx.PackageKind,
		ForceUpdate:    force,
		Repair:         repair,
		Notices:        notices,
	}
	if rec != nil {
		rr := &revisionRecommendation{
			Version:         rec.Version,
			Title:           rec.Title,
			Notes:           rec.Notes,
			SizeBytes:       rec.SizeBytes,
			UpgradeMethod:   rec.UpgradeMethod,
			InstructionsURL: rec.InstructionsURL,
			UpgradeHint:     rec.UpgradeHint,
			Artifacts:       make([]revisionArtifact, 0, len(rec.Artifacts)),
		}
		for _, a := range rec.Artifacts {
			rr.Artifacts = append(rr.Artifacts, revisionArtifact{
				ID: a.ID, Kind: a.Kind, Platform: a.Platform, Arch: a.Architecture,
				Filename: a.Filename, SizeBytes: a.SizeBytes, SHA256: a.SHA256,
			})
		}
		in.Recommended = rr
	}
	if in.Notices == nil {
		in.Notices = []domain.RevocationNotice{}
	}
	raw, _ := json.Marshal(in)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Resolve runs the full update resolution algorithm for a validated client
// context. Channel aliases are normalized here as well.
func Resolve(ctx ClientContext, cat Catalog, now time.Time, helpURL string) (Result, error) {
	now = now.UTC()
	channel := domain.NormalizeChannel(ctx.Channel)
	ch, ok := cat.Channels[channel]
	if !ok {
		return Result{}, fmt.Errorf("%w: %s", ErrUnknownChannel, channel)
	}
	current, err := semver.StrictNewVersion(ctx.CurrentVersion)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %s", ErrInvalidVersion, ctx.CurrentVersion)
	}

	candidates := make([]candidate, 0)
	for _, v := range cat.VersionList {
		if v.Status != domain.StatusPublished {
			continue
		}
		cv, err := semver.StrictNewVersion(v.Version)
		if err != nil {
			continue
		}
		if !cv.GreaterThan(current) {
			continue
		}
		if !ch.AllowsPrerelease && cv.Prerelease() != "" {
			continue
		}
		plan, ok := cat.Plans[PlanKey{Version: v.Version, Channel: channel, Platform: ctx.Platform, PackageKind: ctx.PackageKind}]
		if !ok {
			continue
		}
		if len(usableArtifacts(v, ctx)) == 0 {
			continue
		}
		vCopy := v
		candidates = append(candidates, candidate{version: cv, value: vCopy, plan: plan})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if cmp := candidates[i].version.Compare(candidates[j].version); cmp != 0 {
			return cmp > 0
		}
		return candidates[i].value.Version > candidates[j].value.Version
	})

	var rec *Recommendation
	var selectedVersion *domain.Version
	for _, cand := range candidates {
		plan := cand.plan
		if plan.Paused {
			continue
		}
		rate := plan.NormalRateBP
		if ctx.Priority {
			rate = plan.PriorityRateBP
		}
		if rate <= 0 {
			continue
		}
		eligible := false
		if rate >= 10000 {
			eligible = true
		} else {
			eligible = Bucket(plan.Salt, ctx.InstallID) < uint32(rate)
		}
		if !eligible {
			continue
		}
		arts := usableArtifacts(cand.value, ctx)
		rec = buildRecommendation(cand.value, ctx, arts, now)
		if rec != nil {
			rec.Version = cand.value.Version
			vCopy := cand.value
			selectedVersion = &vCopy
			break
		}
	}

	force := false
	var repair *RepairBlock
	if rule, ok := lookupMinSupported(cat, channel, ctx.Platform, ctx.Arch, ctx.PackageKind); ok {
		minVer, err := semver.StrictNewVersion(rule.MinVersion)
		if err == nil && minVer.GreaterThan(current) {
			// A minimum-supported rule is suspended when the referenced version
			// does not exist or is not published (for example revoked).
			active := false
			if mv, exists := cat.Versions[rule.MinVersion]; exists && mv.Status == domain.StatusPublished {
				active = true
			}
			if active {
				repairArtifact := false
				if rec != nil && selectedVersion != nil {
					repairArtifact = hasRepairArtifact(*selectedVersion, ctx)
				}
				if rec != nil && repairArtifact {
					force = true
				} else {
					msg := "This version is below the minimum supported version, but an automated repair package is not available for this platform. Follow the help link to repair or reinstall manually."
					if rec == nil {
						msg = "This version is below the minimum supported version and no repair update is available for this platform. Follow the help link to repair or reinstall manually."
					}
					repair = &RepairBlock{
						Available:         false,
						Message:           msg,
						HelpURL:           helpURL,
						ManualDownloadURL: helpURL,
					}
				}
			}
		}
	}

	notices := []domain.RevocationNotice{}
	if v, ok := cat.Versions[ctx.CurrentVersion]; ok {
		if notice, ok := domain.RevocationNoticeFor(v); ok {
			notices = append(notices, notice)
		}
	}

	res := Result{
		Channel:     channel,
		Recommended: rec,
		ForceUpdate: force,
		Repair:      repair,
		Notices:     notices,
		CheckedAt:   now,
	}
	res.Revision = computeRevision(ctx, channel, rec, force, repair, notices)
	return res, nil
}

// Recheck evaluates whether a staged target version and artifact are still
// installable under the freshly resolved result.
func Recheck(res Result, ctx ClientContext, cat Catalog, targetVersion, artifactSHA string) (bool, string) {
	target, ok := cat.Versions[targetVersion]
	if !ok {
		return false, "recommendation_changed"
	}
	if target.Status == domain.StatusRevoked {
		return false, "revoked"
	}
	if target.Status != domain.StatusPublished {
		return false, "recommendation_changed"
	}
	found := false
	for _, a := range target.Artifacts {
		if !artifactMatchesTarget(a, ctx.Platform, ctx.Arch) {
			continue
		}
		if !artifactIncluded(a, ctx.PackageKind) {
			continue
		}
		if strings.EqualFold(a.SHA256, artifactSHA) {
			found = true
			break
		}
	}
	if !found {
		return false, "artifact_unavailable"
	}
	if res.Recommended == nil || res.Recommended.Version != targetVersion {
		return false, "recommendation_changed"
	}
	return true, ""
}
