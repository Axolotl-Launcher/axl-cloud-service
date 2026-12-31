// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package domain contains the shared update catalog model and validation
// helpers used by the store, rollout engine and HTTP API.
package domain

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
)

// Release channels.
const (
	ChannelRelease = "release"
	ChannelBeta    = "beta"
	ChannelCanary  = "canary"
)

// Operating system platforms used by Project-Sundial clients.
const (
	PlatformWindows = "windows"
	PlatformLinux   = "linux"
	PlatformDarwin  = "darwin"
)

// CPU architectures.
const (
	ArchX8664     = "x86_64"
	ArchAarch64   = "aarch64"
	ArchUniversal = "universal"
)

// Version lifecycle statuses.
const (
	StatusDraft     = "draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRevoked   = "revoked"
)

// Artifact roles and install methods.
const (
	RoleUpdater = "updater"
	RoleFull    = "full"
	RoleRepair  = "repair"

	InstallMethodInApp    = "in_app_updater"
	InstallMethodExternal = "external_installer"
	InstallMethodSystem   = "system_managed"
)

// Release task states and plugin names.
const (
	TaskPending   = "pending"
	TaskRunning   = "running"
	TaskSucceeded = "succeeded"
	TaskFailed    = "failed"

	PluginAssetsStage    = "assets.stage"
	PluginArtifactVerify = "artifact.verify"
	PluginAssetsPrune    = "assets.prune"
)

// Channel describes a release channel.
type Channel struct {
	Key              string
	DisplayName      string
	AllowsPrerelease bool
	SortOrder        int
}

// Artifact is a downloadable file attached to a version.
type Artifact struct {
	ID                string
	Version           string
	Platform          string
	TargetPlatforms   []string
	Architecture      string
	Kind              string
	Variant           string
	DisplayName       string
	SortOrder         int
	IsPublic          bool
	Filename          string
	RelativePath      string
	SizeBytes         int64
	SHA256            string
	Signature         *string
	SignatureFilename *string
	ContentType       string
	Roles             []string
	InstallMethod     string
	InstructionsURL   *string
	UpgradeHint       *string
	Ready             bool
	SourceURL         string
}

// HasRole reports whether the artifact carries the given role.
func (a Artifact) HasRole(role string) bool {
	for _, r := range a.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// Version is a catalog release version.
type Version struct {
	Version               string
	VersionCore           string
	Title                 string
	Notes                 string
	Status                string
	ForceUpdate           bool
	MinimumVersion        *string
	ReleaseTag            *string
	ReleaseID             *int64
	PublishedAt           *time.Time
	RevokedAt             *time.Time
	RevokeReason          *string
	RevocationTitle       *string
	RevocationImpact      *string
	RevocationRemediation *string
	RevocationAdvisoryURL *string
	Revision              int
	CreatedAt             time.Time
	UpdatedAt             time.Time
	Channels              []string
	Artifacts             []Artifact
}

// Plan is a rollout plan for one version/channel/platform/package kind tuple.
type Plan struct {
	Version        string
	Channel        string
	Platform       string
	PackageKind    string
	NormalRateBP   int
	PriorityRateBP int
	Paused         bool
	Salt           string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// MinSupported is a minimum-supported-version rule.
type MinSupported struct {
	Channel     string
	Platform    string
	PackageKind string
	MinVersion  string
	Revision    int
	UpdatedAt   time.Time
}

// AuditLog is an administrative audit trail row.
type AuditLog struct {
	ID        int64           `json:"-"`
	Operator  string          `json:"operator"`
	Action    string          `json:"action"`
	Version   string          `json:"version"`
	Channel   string          `json:"channel"`
	Reason    string          `json:"reason"`
	RequestID string          `json:"request_id"`
	IPAddress string          `json:"ip_address"`
	Before    json.RawMessage `json:"-"`
	After     json.RawMessage `json:"-"`
	CreatedAt time.Time       `json:"created_at"`
}

// ReleaseTask is one plugin step in the release publishing pipeline.
type ReleaseTask struct {
	ID         string
	Version    string
	Plugin     string
	Position   int
	Required   bool
	State      string
	Attempts   int
	LastError  string
	Log        string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	FinishedAt *time.Time
}

// StageArtifactUpdate describes the outcome of staging one artifact.
type StageArtifactUpdate struct {
	Filename     string
	SizeBytes    int64
	SHA256       string
	RelativePath string
	ContentType  string
	Stored       bool
}

// RevocationData is the mutation payload for revoking a version.
type RevocationData struct {
	Reason      string
	Title       string
	Impact      string
	Remediation string
	AdvisoryURL string
}

// VersionPatch carries editable version fields.
type VersionPatch struct {
	Title    *string
	Notes    *string
	Channels *[]string
}

// RevocationNotice is the public notice returned for a revoked version.
type RevocationNotice struct {
	Version     string `json:"version"`
	Title       string `json:"title"`
	Impact      string `json:"impact"`
	Remediation string `json:"remediation"`
	AdvisoryURL string `json:"advisory_url,omitempty"`
}

// ParseVersion parses a strict SemVer 2.0.0 version string.
func ParseVersion(s string) (*semver.Version, error) {
	return semver.StrictNewVersion(s)
}

// ValidVersion reports whether s is a strict SemVer 2.0.0 version.
func ValidVersion(s string) bool {
	_, err := semver.StrictNewVersion(s)
	return err == nil
}

// CoreVersion returns the canonical version without build metadata. Versions
// differing only in build metadata share the same core and cannot coexist in
// the catalog.
func CoreVersion(s string) string {
	v, err := semver.StrictNewVersion(s)
	if err != nil {
		return s
	}
	core := fmt.Sprintf("%d.%d.%d", v.Major(), v.Minor(), v.Patch())
	if pre := v.Prerelease(); pre != "" {
		core += "-" + pre
	}
	return core
}

// NormalizeChannel maps the legacy stable alias to release and trims spaces.
func NormalizeChannel(s string) string {
	s = strings.TrimSpace(s)
	if s == "stable" {
		return ChannelRelease
	}
	return s
}

// ValidPlatform reports whether s is a v1 platform identifier.
func ValidPlatform(s string) bool {
	return s == PlatformWindows || s == PlatformLinux || s == PlatformDarwin
}

// ValidArch reports whether s is a v1 architecture identifier.
func ValidArch(s string) bool {
	return s == ArchX8664 || s == ArchAarch64
}

// ValidStatus reports whether s is a lifecycle status.
func ValidStatus(s string) bool {
	switch s {
	case StatusDraft, StatusPending, StatusPublished, StatusRevoked:
		return true
	default:
		return false
	}
}

// ValidInstallMethod reports whether s is a supported install method.
func ValidInstallMethod(s string) bool {
	switch s {
	case InstallMethodInApp, InstallMethodExternal, InstallMethodSystem:
		return true
	default:
		return false
	}
}

// ValidRole reports whether s is a known artifact role.
func ValidRole(s string) bool {
	return s == RoleUpdater || s == RoleFull || s == RoleRepair
}

// SafeFilename reports whether s is a safe single path component.
func SafeFilename(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\") || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// HashValid reports whether s is a 64-character hexadecimal SHA-256 digest.
func HashValid(s string) bool {
	if len(s) != 64 {
		return false
	}
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32
}

// LowerHashValid reports whether s is a lowercase 64-character SHA-256 digest.
func LowerHashValid(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ArtifactValid implements the legacy metadata validity rule.
func ArtifactValid(v Version, a Artifact) bool {
	return SafeFilename(a.Filename) &&
		a.RelativePath == "dist/"+v.Version+"/"+a.Filename &&
		a.SizeBytes >= 0 &&
		HashValid(a.SHA256)
}

// SignedUpdater reports whether a is an updater artifact with a non-empty
// Tauri signature.
func SignedUpdater(a Artifact) bool {
	return a.Kind == "updater" && a.Signature != nil && strings.TrimSpace(*a.Signature) != ""
}

// LegacyEditionChannel returns the legacy channel field exposed by
// /api/versions: release when the version belongs to release, otherwise the
// first channel, defaulting to release.
func LegacyEditionChannel(v Version) string {
	if len(v.Channels) == 0 {
		return ChannelRelease
	}
	for _, c := range v.Channels {
		if c == ChannelRelease {
			return ChannelRelease
		}
	}
	return v.Channels[0]
}

// LegacyChannelEligible implements the legacy release/beta eligibility rules.
func LegacyChannelEligible(v Version, channel string) bool {
	if v.Status != StatusPublished {
		return false
	}
	sv, err := semver.StrictNewVersion(v.Version)
	if err != nil {
		return false
	}
	has := func(c string) bool {
		for _, x := range v.Channels {
			if x == c {
				return true
			}
		}
		return false
	}
	switch channel {
	case ChannelRelease:
		return has(ChannelRelease) && sv.Prerelease() == ""
	case ChannelBeta:
		if has(ChannelRelease) && sv.Prerelease() == "" {
			return true
		}
		return has(ChannelBeta) && sv.Prerelease() != ""
	default:
		return false
	}
}

// RevocationNoticeFor builds the public revocation notice for a revoked
// version using stored fields with sensible fallbacks.
func RevocationNoticeFor(v Version) (RevocationNotice, bool) {
	if v.Status != StatusRevoked {
		return RevocationNotice{}, false
	}
	title := v.Title
	if title == "" {
		title = v.Version
	}
	if v.RevocationTitle != nil && strings.TrimSpace(*v.RevocationTitle) != "" {
		title = *v.RevocationTitle
	}
	impact := ""
	if v.RevocationImpact != nil {
		impact = strings.TrimSpace(*v.RevocationImpact)
	}
	if impact == "" && v.RevokeReason != nil {
		impact = strings.TrimSpace(*v.RevokeReason)
	}
	if impact == "" {
		impact = "This version has been revoked and is no longer supported."
	}
	remediation := ""
	if v.RevocationRemediation != nil {
		remediation = strings.TrimSpace(*v.RevocationRemediation)
	}
	if remediation == "" {
		remediation = "Update to the latest available version."
	}
	advisory := ""
	if v.RevocationAdvisoryURL != nil {
		advisory = strings.TrimSpace(*v.RevocationAdvisoryURL)
	}
	return RevocationNotice{
		Version:     v.Version,
		Title:       title,
		Impact:      impact,
		Remediation: remediation,
		AdvisoryURL: advisory,
	}, true
}
