// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package legacyimport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
)

const (
	legacyDefaultRevocationImpact      = "This release has been revoked and should not be used."
	legacyDefaultRevocationRemediation = "Install a newer release or contact support."
)

type legacyVersion struct {
	Version               string            `json:"version"`
	Title                 string            `json:"title"`
	Channel               string            `json:"channel"`
	Status                string            `json:"status"`
	Notes                 string            `json:"notes"`
	ReleaseTag            string            `json:"release_tag"`
	ReleaseID             json.RawMessage   `json:"release_id"`
	PublishedAt           *time.Time        `json:"published_at"`
	MinimumVersion        *string           `json:"minimum_version"`
	ForceUpdate           bool              `json:"force_update"`
	RevokedAt             *time.Time        `json:"revoked_at"`
	RevokeReason          *string           `json:"revoke_reason"`
	Reason                *string           `json:"reason"`
	RevocationTitle       *string           `json:"revocation_title"`
	RevocationImpact      *string           `json:"revocation_impact"`
	RevocationRemediation *string           `json:"revocation_remediation"`
	RevocationAdvisoryURL *string           `json:"revocation_advisory_url"`
	Revocation            *legacyRevocation `json:"revocation"`
	Artifacts             []legacyArtifact  `json:"artifacts"`
}

type legacyRevocation struct {
	Title       *string `json:"title"`
	Impact      *string `json:"impact"`
	Remediation *string `json:"remediation"`
	AdvisoryURL *string `json:"advisory_url"`
}

type legacyArtifact struct {
	Platform          string          `json:"platform"`
	TargetPlatforms   []string        `json:"target_platforms"`
	Architecture      string          `json:"architecture"`
	Arch              string          `json:"arch"`
	Kind              string          `json:"kind"`
	Variant           string          `json:"variant"`
	DisplayName       string          `json:"display_name"`
	Label             string          `json:"label"`
	SortOrder         int             `json:"sort_order"`
	IsPublic          *bool           `json:"is_public"`
	Filename          string          `json:"filename"`
	RelativePath      string          `json:"relative_path"`
	Size              json.RawMessage `json:"size"`
	SizeBytes         json.RawMessage `json:"size_bytes"`
	SHA256            json.RawMessage `json:"sha256"`
	Signature         *string         `json:"signature"`
	SignatureFilename *string         `json:"signature_filename"`
	ContentType       string          `json:"content_type"`
	InstallMethod     string          `json:"install_method"`
}

type mappedVersion struct {
	Version        domain.Version
	Channels       []string
	Artifacts      []domain.Artifact
	Plans          []domain.Plan
	SignatureFiles map[string]legacySignatureFile
}

// legacySignatureFile locates the detached signature file attached to a
// public artifact so staging can store it as the artifact's companion .sig.
type legacySignatureFile struct {
	Filename  string
	SourceURL string
	SizeBytes *int64
	SHA256    string
}

func decodeLegacyVersion(raw json.RawMessage) (legacyVersion, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return legacyVersion{}, fmt.Errorf("legacy version entry is empty")
	}
	var lv legacyVersion
	if err := json.Unmarshal(trimmed, &lv); err != nil {
		return legacyVersion{}, err
	}
	return lv, nil
}

func probeLegacyVersion(raw json.RawMessage) string {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	rawVersion, ok := obj["version"]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(rawVersion, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func rawIsPresent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func parseLegacySize(raw json.RawMessage, field string) (int64, bool, error) {
	if !rawIsPresent(raw) {
		return 0, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return 0, false, fmt.Errorf("%s is invalid: %w", field, err)
	}
	number, ok := value.(json.Number)
	if !ok {
		return 0, false, fmt.Errorf("%s must be an integer", field)
	}
	n, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("%s must be an integer: %v", field, err)
	}
	if n < 0 {
		return 0, false, fmt.Errorf("%s must be zero or greater", field)
	}
	return n, true, nil
}

func parseLegacyReleaseID(raw json.RawMessage) (*int64, error) {
	if !rawIsPresent(raw) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("release_id is invalid: %w", err)
	}
	var text string
	switch v := value.(type) {
	case string:
		text = strings.TrimSpace(v)
		if text == "" {
			return nil, nil
		}
	case json.Number:
		text = v.String()
	default:
		return nil, fmt.Errorf("release_id must be an integer or integer string")
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("release_id %q is not an integer", text)
	}
	if id < 0 {
		return nil, fmt.Errorf("release_id must be zero or greater")
	}
	return &id, nil
}

func parseLegacySHA256(raw json.RawMessage) (string, error) {
	if !rawIsPresent(raw) {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("sha256 must be a string")
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", nil
	}
	if !domain.LowerHashValid(value) {
		return "", fmt.Errorf("sha256 must be a 64-character hexadecimal SHA-256 digest")
	}
	return value, nil
}

func legacyTrimmedPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func legacyOptString(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}

func legacyOptRawString(p *string) *string {
	if p == nil || *p == "" {
		return nil
	}
	s := *p
	return &s
}

func normalizeLegacyPlatform(raw string) (platform, archHint string, err error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case "windows-x86_64":
		return domain.PlatformWindows, domain.ArchX8664, nil
	case "windows-aarch64":
		return domain.PlatformWindows, domain.ArchAarch64, nil
	case "linux-x86_64":
		return domain.PlatformLinux, domain.ArchX8664, nil
	case "linux-aarch64":
		return domain.PlatformLinux, domain.ArchAarch64, nil
	case "darwin-x86_64":
		return domain.PlatformDarwin, domain.ArchX8664, nil
	case "darwin-aarch64":
		return domain.PlatformDarwin, domain.ArchAarch64, nil
	case "windows":
		return domain.PlatformWindows, "", nil
	case "linux":
		return domain.PlatformLinux, "", nil
	case "darwin", "macos":
		return domain.PlatformDarwin, "", nil
	default:
		return "", "", fmt.Errorf("unsupported platform %q", raw)
	}
}

func normalizeLegacyArch(raw, hint string) (string, error) {
	a := strings.ToLower(strings.TrimSpace(raw))
	if a == "" {
		a = strings.ToLower(strings.TrimSpace(hint))
	}
	switch a {
	case "":
		return domain.ArchX8664, nil
	case "x86_64", "x86-64", "x64", "amd64":
		return domain.ArchX8664, nil
	case "aarch64", "arm64":
		return domain.ArchAarch64, nil
	case "universal":
		return domain.ArchUniversal, nil
	default:
		return "", fmt.Errorf("unsupported architecture %q", raw)
	}
}

func legacyRolesForKind(kind string) []string {
	switch kind {
	case "updater":
		return []string{domain.RoleUpdater}
	case "installer":
		return []string{domain.RoleFull, domain.RoleRepair}
	case "portable":
		return []string{domain.RoleFull}
	default:
		return []string{domain.RoleFull}
	}
}

func legacyInstallMethod(kind, raw string) string {
	if im := strings.ToLower(strings.TrimSpace(raw)); domain.ValidInstallMethod(im) {
		return im
	}
	if kind == "updater" {
		return domain.InstallMethodInApp
	}
	return domain.InstallMethodExternal
}

func mapLegacyArtifact(version string, la legacyArtifact, distBase string) (domain.Artifact, error) {
	filename := strings.TrimSpace(la.Filename)
	if filename == "" || utf8.RuneCountInString(filename) > 255 || !domain.SafeFilename(filename) {
		return domain.Artifact{}, fmt.Errorf("filename %q is invalid", la.Filename)
	}
	platform, archHint, err := normalizeLegacyPlatform(la.Platform)
	if err != nil {
		return domain.Artifact{}, err
	}
	archRaw := la.Architecture
	if strings.TrimSpace(archRaw) == "" {
		archRaw = la.Arch
	}
	arch, err := normalizeLegacyArch(archRaw, archHint)
	if err != nil {
		return domain.Artifact{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(la.Kind))
	if kind == "" {
		kind = "updater"
	}
	if utf8.RuneCountInString(kind) > 32 {
		return domain.Artifact{}, fmt.Errorf("kind %q is too long", la.Kind)
	}
	targets := make([]string, 0, len(la.TargetPlatforms))
	for _, t := range la.TargetPlatforms {
		t = strings.TrimSpace(t)
		if t != "" {
			targets = append(targets, t)
		}
	}
	isPublic := true
	if la.IsPublic != nil {
		isPublic = *la.IsPublic
	}
	displayName := strings.TrimSpace(la.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(la.Label)
	}
	if displayName == "" {
		displayName = filename
	}
	relativePath := strings.TrimSpace(la.RelativePath)
	if relativePath == "" {
		relativePath = version + "/" + filename
	}
	sizeValue, sizePresent, err := parseLegacySize(la.Size, "size")
	if err != nil {
		return domain.Artifact{}, err
	}
	sizeBytesValue, sizeBytesPresent, err := parseLegacySize(la.SizeBytes, "size_bytes")
	if err != nil {
		return domain.Artifact{}, err
	}
	sizeBytes := int64(0)
	if sizePresent {
		sizeBytes = sizeValue
	} else if sizeBytesPresent {
		sizeBytes = sizeBytesValue
	}
	sha, err := parseLegacySHA256(la.SHA256)
	if err != nil {
		return domain.Artifact{}, err
	}
	contentType := strings.TrimSpace(la.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return domain.Artifact{
		ID:                store.NewArtifactID(),
		Version:           version,
		Platform:          platform,
		TargetPlatforms:   targets,
		Architecture:      arch,
		Kind:              kind,
		Variant:           strings.TrimSpace(la.Variant),
		DisplayName:       displayName,
		SortOrder:         la.SortOrder,
		IsPublic:          isPublic,
		Filename:          filename,
		RelativePath:      relativePath,
		SizeBytes:         sizeBytes,
		SHA256:            sha,
		Signature:         legacyOptRawString(la.Signature),
		SignatureFilename: legacyOptString(la.SignatureFilename),
		ContentType:       contentType,
		Roles:             legacyRolesForKind(kind),
		InstallMethod:     legacyInstallMethod(kind, la.InstallMethod),
		Ready:             false,
		SourceURL:         strings.TrimRight(distBase, "/") + "/" + version + "/" + filename,
	}, nil
}

func mapLegacyVersion(lv legacyVersion, rawVersion, distBase, fetchBase string, now time.Time) (mappedVersion, error) {
	version := strings.TrimSpace(rawVersion)
	if !domain.ValidVersion(version) {
		return mappedVersion{}, fmt.Errorf("version %q is not strict SemVer 2.0.0", version)
	}
	now = now.UTC()
	status := strings.ToLower(strings.TrimSpace(lv.Status))
	if status != domain.StatusPublished && status != domain.StatusRevoked {
		return mappedVersion{}, fmt.Errorf("unsupported legacy status %q", lv.Status)
	}
	channel := strings.ToLower(strings.TrimSpace(lv.Channel))
	if channel == "" {
		channel = domain.ChannelRelease
	}
	channel = domain.NormalizeChannel(channel)
	if channel != domain.ChannelRelease && channel != domain.ChannelBeta && channel != domain.ChannelCanary {
		return mappedVersion{}, fmt.Errorf("unsupported legacy channel %q", lv.Channel)
	}
	channels := []string{channel}

	releaseID, err := parseLegacyReleaseID(lv.ReleaseID)
	if err != nil {
		return mappedVersion{}, err
	}
	title := strings.TrimSpace(lv.Title)
	if title == "" {
		title = "Axolotl " + version
	}
	minimumVersion := (*string)(nil)
	if lv.MinimumVersion != nil {
		if candidate := strings.TrimSpace(*lv.MinimumVersion); domain.ValidVersion(candidate) {
			minimumVersion = &candidate
		}
	}
	releaseTag := legacyOptString(&lv.ReleaseTag)
	var publishedAt *time.Time
	if lv.PublishedAt != nil {
		t := lv.PublishedAt.UTC()
		publishedAt = &t
	} else if status == domain.StatusPublished {
		t := now
		publishedAt = &t
	}

	v := domain.Version{
		Version:        version,
		VersionCore:    domain.CoreVersion(version),
		Title:          title,
		Notes:          lv.Notes,
		Status:         status,
		ForceUpdate:    lv.ForceUpdate,
		MinimumVersion: minimumVersion,
		ReleaseTag:     releaseTag,
		ReleaseID:      releaseID,
		PublishedAt:    publishedAt,
		Channels:       channels,
	}
	if status == domain.StatusRevoked {
		revokedAt := now
		if lv.RevokedAt != nil {
			revokedAt = lv.RevokedAt.UTC()
		} else {
			revokedAt = now
		}
		reason := legacyTrimmedPtr(lv.RevokeReason)
		if reason == "" {
			reason = legacyTrimmedPtr(lv.Reason)
		}
		v.RevokedAt = &revokedAt
		if reason != "" {
			v.RevokeReason = &reason
		}
		revocationTitle := legacyTrimmedPtr(lv.RevocationTitle)
		if revocationTitle == "" && lv.Revocation != nil {
			revocationTitle = legacyTrimmedPtr(lv.Revocation.Title)
		}
		if revocationTitle == "" {
			revocationTitle = "Axolotl " + version
		}
		revocationImpact := legacyTrimmedPtr(lv.RevocationImpact)
		if revocationImpact == "" && lv.Revocation != nil {
			revocationImpact = legacyTrimmedPtr(lv.Revocation.Impact)
		}
		if revocationImpact == "" {
			if reason != "" {
				revocationImpact = reason
			} else {
				revocationImpact = legacyDefaultRevocationImpact
			}
		}
		revocationRemediation := legacyTrimmedPtr(lv.RevocationRemediation)
		if revocationRemediation == "" && lv.Revocation != nil {
			revocationRemediation = legacyTrimmedPtr(lv.Revocation.Remediation)
		}
		if revocationRemediation == "" {
			revocationRemediation = legacyDefaultRevocationRemediation
		}
		advisoryURL := lv.RevocationAdvisoryURL
		if legacyTrimmedPtr(advisoryURL) == "" && lv.Revocation != nil {
			advisoryURL = lv.Revocation.AdvisoryURL
		}
		v.RevocationTitle = &revocationTitle
		v.RevocationImpact = &revocationImpact
		v.RevocationRemediation = &revocationRemediation
		v.RevocationAdvisoryURL = legacyOptString(advisoryURL)
	}

	// Legacy catalogs list detached signature files as separate artifacts with
	// kind "signature" (empty platform, is_public=false). They are not
	// standalone artifacts in the new schema; instead they belong to the
	// public artifact whose signature_filename references them.
	signatureArtifacts := map[string]legacyArtifact{}
	for _, la := range lv.Artifacts {
		if !strings.EqualFold(strings.TrimSpace(la.Kind), "signature") {
			continue
		}
		filename := strings.TrimSpace(la.Filename)
		if filename == "" || !domain.SafeFilename(filename) {
			continue
		}
		if _, exists := signatureArtifacts[filename]; !exists {
			signatureArtifacts[filename] = la
		}
	}

	artifacts := make([]domain.Artifact, 0, len(lv.Artifacts))
	signatureFiles := map[string]legacySignatureFile{}
	seenFiles := map[string]bool{}
	for i, la := range lv.Artifacts {
		if strings.EqualFold(strings.TrimSpace(la.Kind), "signature") {
			continue
		}
		a, err := mapLegacyArtifact(version, la, distBase)
		if err != nil {
			name := strings.TrimSpace(la.Filename)
			return mappedVersion{}, fmt.Errorf("artifact %d (%q): %w", i, name, err)
		}
		if seenFiles[a.Filename] {
			return mappedVersion{}, fmt.Errorf("artifact %d: duplicate filename %q", i, a.Filename)
		}
		seenFiles[a.Filename] = true
		sigName := ""
		if a.SignatureFilename != nil {
			sigName = strings.TrimSpace(*a.SignatureFilename)
		}
		if sigName == "" {
			if sig, ok := signatureArtifacts[a.Filename+".sig"]; ok {
				sigName = strings.TrimSpace(sig.Filename)
				name := sigName
				a.SignatureFilename = &name
			}
		}
		if a.IsPublic && sigName != "" {
			if sig, ok := signatureArtifacts[sigName]; ok {
				ref, err := mapLegacySignatureFile(version, sig, fetchBase)
				if err != nil {
					return mappedVersion{}, fmt.Errorf("signature for artifact %d (%q): %w", i, a.Filename, err)
				}
				signatureFiles[a.Filename] = ref
			}
		}
		artifacts = append(artifacts, a)
	}
	v.Artifacts = artifacts

	plans := make([]domain.Plan, 0)
	seenPlans := map[string]bool{}
	for _, c := range channels {
		for _, a := range artifacts {
			if !a.IsPublic || a.Kind == "updater" {
				continue
			}
			key := c + "\x00" + a.Platform + "\x00" + a.Kind
			if seenPlans[key] {
				continue
			}
			seenPlans[key] = true
			plans = append(plans, domain.Plan{
				Version:        version,
				Channel:        c,
				Platform:       a.Platform,
				PackageKind:    a.Kind,
				NormalRateBP:   10000,
				PriorityRateBP: 10000,
				Paused:         false,
				Salt:           store.NewSalt(),
			})
		}
	}

	return mappedVersion{
		Version:        v,
		Channels:       channels,
		Artifacts:      artifacts,
		Plans:          plans,
		SignatureFiles: signatureFiles,
	}, nil
}

func mapLegacySignatureFile(version string, la legacyArtifact, distBase string) (legacySignatureFile, error) {
	filename := strings.TrimSpace(la.Filename)
	if filename == "" || !domain.SafeFilename(filename) {
		return legacySignatureFile{}, fmt.Errorf("invalid signature filename %q", la.Filename)
	}
	sizeValue, sizePresent, err := parseLegacySize(la.Size, "size")
	if err != nil {
		return legacySignatureFile{}, err
	}
	sizeBytesValue, sizeBytesPresent, err := parseLegacySize(la.SizeBytes, "size_bytes")
	if err != nil {
		return legacySignatureFile{}, err
	}
	var sizePtr *int64
	switch {
	case sizePresent:
		v := sizeValue
		sizePtr = &v
	case sizeBytesPresent:
		v := sizeBytesValue
		sizePtr = &v
	}
	sha, err := parseLegacySHA256(la.SHA256)
	if err != nil {
		return legacySignatureFile{}, err
	}
	return legacySignatureFile{
		Filename:  filename,
		SourceURL: strings.TrimRight(distBase, "/") + "/" + version + "/" + filename,
		SizeBytes: sizePtr,
		SHA256:    sha,
	}, nil
}
