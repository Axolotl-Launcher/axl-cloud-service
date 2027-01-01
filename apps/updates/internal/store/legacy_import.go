// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/jackc/pgx/v5"
)

// Import outcome actions returned by Store.ImportLegacyVersion.
const (
	ImportActionImported = "imported"
	ImportActionExists   = "exists"
	ImportActionConflict = "conflict"
)

// LegacyImportInput is the complete, atomic payload for importing one version
// from the legacy Axolotl Update Server into the updates catalog.
type LegacyImportInput struct {
	Version   domain.Version
	Channels  []string
	Artifacts []domain.Artifact
	Plans     []domain.Plan
	Audit     domain.AuditLog
}

// ImportOutcome reports what ImportLegacyVersion did with one version.
// Action is one of the ImportAction* constants. Semantic outcomes (exists,
// conflict) are returned with a nil error and never mutate the store.
type ImportOutcome struct {
	Action  string
	Reason  string
	Version domain.Version
}

var standardChannelSeeds = []domain.Channel{
	{Key: domain.ChannelRelease, DisplayName: "Release", AllowsPrerelease: false, SortOrder: 0},
	{Key: domain.ChannelBeta, DisplayName: "Beta", AllowsPrerelease: true, SortOrder: 1},
	{Key: domain.ChannelCanary, DisplayName: "Canary", AllowsPrerelease: true, SortOrder: 2},
}

func normalizeImportPointerString(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}

func normalizeImportPointerStringRaw(p *string) *string {
	if p == nil || *p == "" {
		return nil
	}
	s := *p
	return &s
}

func normalizeImportInput(input LegacyImportInput, now time.Time) (LegacyImportInput, error) {
	now = nowUTC(now)
	v := input.Version
	v.Version = strings.TrimSpace(v.Version)
	if !domain.ValidVersion(v.Version) {
		return LegacyImportInput{}, fmt.Errorf("version %q is not strict SemVer 2.0.0", v.Version)
	}
	v.VersionCore = domain.CoreVersion(v.Version)
	if v.Status != domain.StatusPublished && v.Status != domain.StatusRevoked {
		return LegacyImportInput{}, fmt.Errorf("status %q cannot be imported (expected published or revoked)", v.Status)
	}
	v.Title = strings.TrimSpace(v.Title)
	if v.Title == "" {
		v.Title = "Axolotl " + v.Version
	}
	v.Revision = 1
	v.CreatedAt = now
	v.UpdatedAt = now
	v.MinimumVersion = func() *string {
		if v.MinimumVersion == nil {
			return nil
		}
		s := strings.TrimSpace(*v.MinimumVersion)
		if s == "" || !domain.ValidVersion(s) {
			return nil
		}
		return &s
	}()
	v.ReleaseTag = normalizeImportPointerString(v.ReleaseTag)
	if v.ReleaseID != nil && *v.ReleaseID < 0 {
		return LegacyImportInput{}, fmt.Errorf("release_id must be zero or greater")
	}
	if v.PublishedAt != nil {
		t := v.PublishedAt.UTC()
		v.PublishedAt = &t
	}
	if v.RevokedAt != nil {
		t := v.RevokedAt.UTC()
		v.RevokedAt = &t
	}
	if v.Status == domain.StatusPublished {
		if v.PublishedAt == nil {
			t := now
			v.PublishedAt = &t
		}
		v.RevokedAt = nil
		v.RevokeReason = nil
		v.RevocationTitle = nil
		v.RevocationImpact = nil
		v.RevocationRemediation = nil
		v.RevocationAdvisoryURL = nil
	} else {
		if v.RevokedAt == nil {
			t := now
			v.RevokedAt = &t
		}
		v.RevokeReason = normalizeImportPointerString(v.RevokeReason)
		v.RevocationTitle = normalizeImportPointerString(v.RevocationTitle)
		v.RevocationImpact = normalizeImportPointerString(v.RevocationImpact)
		v.RevocationRemediation = normalizeImportPointerString(v.RevocationRemediation)
		v.RevocationAdvisoryURL = normalizeImportPointerString(v.RevocationAdvisoryURL)
	}

	channels := normalizeChannelList(input.Channels)
	if len(channels) == 0 {
		return LegacyImportInput{}, errors.New("at least one channel is required")
	}
	channelOrder := map[string]int{}
	for _, c := range standardChannelSeeds {
		channelOrder[c.Key] = c.SortOrder
	}
	for _, c := range channels {
		if _, ok := channelOrder[c]; !ok {
			return LegacyImportInput{}, fmt.Errorf("unknown channel %q", c)
		}
	}
	sort.SliceStable(channels, func(i, j int) bool {
		return channelOrder[channels[i]] < channelOrder[channels[j]]
	})
	v.Channels = channels
	channelSet := map[string]bool{}
	for _, c := range channels {
		channelSet[c] = true
	}

	artifacts := make([]domain.Artifact, len(input.Artifacts))
	seenFiles := map[string]bool{}
	seenIDs := map[string]bool{}
	for i, raw := range input.Artifacts {
		a := raw
		a.Version = v.Version
		if a.ID == "" {
			a.ID = NewArtifactID()
		}
		if seenIDs[a.ID] {
			return LegacyImportInput{}, fmt.Errorf("duplicate artifact id %q", a.ID)
		}
		seenIDs[a.ID] = true
		a.Filename = strings.TrimSpace(a.Filename)
		if a.Filename == "" || utf8.RuneCountInString(a.Filename) > 255 || !domain.SafeFilename(a.Filename) {
			return LegacyImportInput{}, fmt.Errorf("artifact filename %q is invalid", raw.Filename)
		}
		if seenFiles[a.Filename] {
			return LegacyImportInput{}, fmt.Errorf("duplicate artifact filename %q", a.Filename)
		}
		seenFiles[a.Filename] = true
		a.Platform = strings.TrimSpace(a.Platform)
		if !domain.ValidPlatform(a.Platform) {
			return LegacyImportInput{}, fmt.Errorf("artifact %q platform %q is invalid", a.Filename, a.Platform)
		}
		a.Architecture = strings.TrimSpace(a.Architecture)
		if a.Architecture != domain.ArchX8664 && a.Architecture != domain.ArchAarch64 && a.Architecture != domain.ArchUniversal {
			return LegacyImportInput{}, fmt.Errorf("artifact %q architecture %q is invalid", a.Filename, a.Architecture)
		}
		a.Kind = strings.ToLower(strings.TrimSpace(a.Kind))
		if a.Kind == "" || utf8.RuneCountInString(a.Kind) > 32 {
			return LegacyImportInput{}, fmt.Errorf("artifact %q kind is invalid", a.Filename)
		}
		a.RelativePath = strings.TrimSpace(a.RelativePath)
		if a.RelativePath == "" {
			a.RelativePath = v.Version + "/" + a.Filename
		}
		if a.TargetPlatforms == nil {
			a.TargetPlatforms = []string{}
		} else {
			targets := make([]string, 0, len(a.TargetPlatforms))
			for _, t := range a.TargetPlatforms {
				t = strings.TrimSpace(t)
				if t != "" {
					targets = append(targets, t)
				}
			}
			a.TargetPlatforms = targets
		}
		if len(a.Roles) == 0 {
			a.Roles = rolesForImportKind(a.Kind)
		} else {
			seenRoles := map[string]bool{}
			roles := make([]string, 0, len(a.Roles))
			for _, role := range a.Roles {
				role = strings.TrimSpace(role)
				if !domain.ValidRole(role) {
					return LegacyImportInput{}, fmt.Errorf("artifact %q role %q is invalid", a.Filename, role)
				}
				if !seenRoles[role] {
					seenRoles[role] = true
					roles = append(roles, role)
				}
			}
			a.Roles = roles
		}
		a.InstallMethod = strings.TrimSpace(a.InstallMethod)
		if a.InstallMethod == "" {
			a.InstallMethod = installMethodForImportKind(a.Kind)
		}
		if !domain.ValidInstallMethod(a.InstallMethod) {
			return LegacyImportInput{}, fmt.Errorf("artifact %q install_method %q is invalid", a.Filename, a.InstallMethod)
		}
		a.ContentType = strings.TrimSpace(a.ContentType)
		if a.ContentType == "" {
			a.ContentType = "application/octet-stream"
		}
		a.SHA256 = strings.ToLower(strings.TrimSpace(a.SHA256))
		if a.SHA256 != "" && !domain.LowerHashValid(a.SHA256) {
			return LegacyImportInput{}, fmt.Errorf("artifact %q sha256 must be a 64-character hexadecimal digest", a.Filename)
		}
		if a.SizeBytes < 0 {
			return LegacyImportInput{}, fmt.Errorf("artifact %q size_bytes must be zero or greater", a.Filename)
		}
		a.Signature = normalizeImportPointerStringRaw(a.Signature)
		a.SignatureFilename = normalizeImportPointerString(a.SignatureFilename)
		artifacts[i] = a
	}
	v.Artifacts = artifacts
	v = prepareVersion(v, now)

	plans := make([]domain.Plan, 0, len(input.Plans))
	seenPlans := map[planKey]bool{}
	for _, p := range input.Plans {
		p.Version = v.Version
		if !channelSet[p.Channel] {
			return LegacyImportInput{}, fmt.Errorf("plan channel %q is not attached to version %s", p.Channel, v.Version)
		}
		p.Platform = strings.TrimSpace(p.Platform)
		p.PackageKind = strings.TrimSpace(p.PackageKind)
		if p.Platform == "" || p.PackageKind == "" {
			return LegacyImportInput{}, errors.New("plan platform and package_kind are required")
		}
		if err := validatePlanRates(p); err != nil {
			return LegacyImportInput{}, err
		}
		if p.Salt == "" {
			p.Salt = NewSalt()
		}
		if p.CreatedAt.IsZero() {
			p.CreatedAt = now
		} else {
			p.CreatedAt = p.CreatedAt.UTC()
		}
		if p.UpdatedAt.IsZero() {
			p.UpdatedAt = p.CreatedAt
		} else {
			p.UpdatedAt = p.UpdatedAt.UTC()
		}
		key := planKey{Version: p.Version, Channel: p.Channel, Platform: p.Platform, PackageKind: p.PackageKind}
		if seenPlans[key] {
			return LegacyImportInput{}, fmt.Errorf("duplicate plan for %s/%s/%s", p.Channel, p.Platform, p.PackageKind)
		}
		seenPlans[key] = true
		plans = append(plans, p)
	}

	audit := input.Audit
	if strings.TrimSpace(audit.Operator) == "" {
		audit.Operator = "legacy-import"
	}
	if strings.TrimSpace(audit.Action) == "" {
		audit.Action = "import_legacy"
	}
	audit.Version = v.Version
	if strings.TrimSpace(audit.Channel) == "" {
		audit.Channel = channels[0]
	}
	if strings.TrimSpace(audit.RequestID) == "" {
		audit.RequestID = fmt.Sprintf("import-legacy:%d", now.UnixNano())
	}
	if audit.CreatedAt.IsZero() {
		audit.CreatedAt = now
	}
	audit.CreatedAt = audit.CreatedAt.UTC()
	audit.Before = append([]byte(nil), audit.Before...)
	audit.After = append([]byte(nil), audit.After...)

	return LegacyImportInput{
		Version:   v,
		Channels:  channels,
		Artifacts: v.Artifacts,
		Plans:     plans,
		Audit:     audit,
	}, nil
}

func rolesForImportKind(kind string) []string {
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

func installMethodForImportKind(kind string) string {
	if kind == "updater" {
		return domain.InstallMethodInApp
	}
	return domain.InstallMethodExternal
}

func ptrStringEqualValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ptrStringEqual(a, b *string) bool {
	return ptrStringEqualValue(a) == ptrStringEqualValue(b)
}

func ptrInt64Equal(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func normalizedStringSet(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func stringSlicesEqualSet(a, b []string) bool {
	as := normalizedStringSet(a)
	bs := normalizedStringSet(b)
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// legacySignatureMatches treats a missing incoming inline signature as
// non-conflicting: mapping only carries inline legacy signatures, while
// detached signature files are fetched during the first staging pass and
// existing-version reruns skip staging/fetching entirely. SignatureFilename is
// still compared separately.
func legacySignatureMatches(existing, incoming *string) bool {
	if incoming == nil {
		return true
	}
	return ptrStringEqual(existing, incoming)
}

func artifactImportDiff(existing, incoming domain.Artifact) string {
	switch {
	case existing.Platform != incoming.Platform:
		return "platform"
	case !stringSlicesEqualSet(existing.TargetPlatforms, incoming.TargetPlatforms):
		return "target_platforms"
	case existing.Architecture != incoming.Architecture:
		return "architecture"
	case existing.Kind != incoming.Kind:
		return "kind"
	case existing.Variant != incoming.Variant:
		return "variant"
	case existing.DisplayName != incoming.DisplayName:
		return "display_name"
	case existing.SortOrder != incoming.SortOrder:
		return "sort_order"
	case existing.IsPublic != incoming.IsPublic:
		return "is_public"
	case existing.RelativePath != incoming.RelativePath:
		return "relative_path"
	case existing.ContentType != incoming.ContentType:
		return "content_type"
	case !stringSlicesEqualSet(existing.Roles, incoming.Roles):
		return "roles"
	case existing.InstallMethod != incoming.InstallMethod:
		return "install_method"
	case !legacySignatureMatches(existing.Signature, incoming.Signature):
		return "signature"
	case !ptrStringEqual(existing.SignatureFilename, incoming.SignatureFilename):
		return "signature_filename"
	case existing.SourceURL != incoming.SourceURL:
		return "source_url"
	case incoming.SHA256 != "" && !strings.EqualFold(existing.SHA256, incoming.SHA256):
		return "sha256"
	case incoming.SizeBytes != 0 && existing.SizeBytes != incoming.SizeBytes:
		return "size_bytes"
	default:
		return ""
	}
}

func diffImportedVersion(existing domain.Version, normalized LegacyImportInput) string {
	incoming := normalized.Version
	if existing.Status != incoming.Status {
		return "status"
	}
	if existing.Title != incoming.Title {
		return "title"
	}
	if existing.Notes != incoming.Notes {
		return "notes"
	}
	if existing.ForceUpdate != incoming.ForceUpdate {
		return "force_update"
	}
	if !ptrStringEqual(existing.MinimumVersion, incoming.MinimumVersion) {
		return "minimum_version"
	}
	if !ptrStringEqual(existing.ReleaseTag, incoming.ReleaseTag) {
		return "release_tag"
	}
	if !ptrInt64Equal(existing.ReleaseID, incoming.ReleaseID) {
		return "release_id"
	}
	if !stringSlicesEqualSet(existing.Channels, normalized.Channels) {
		return "channels"
	}
	if !ptrStringEqual(existing.RevokeReason, incoming.RevokeReason) {
		return "revoke_reason"
	}
	if !ptrStringEqual(existing.RevocationTitle, incoming.RevocationTitle) {
		return "revocation_title"
	}
	if !ptrStringEqual(existing.RevocationImpact, incoming.RevocationImpact) {
		return "revocation_impact"
	}
	if !ptrStringEqual(existing.RevocationRemediation, incoming.RevocationRemediation) {
		return "revocation_remediation"
	}
	if !ptrStringEqual(existing.RevocationAdvisoryURL, incoming.RevocationAdvisoryURL) {
		return "revocation_advisory_url"
	}
	if len(existing.Artifacts) != len(incoming.Artifacts) {
		return "artifacts"
	}
	byFilename := make(map[string]domain.Artifact, len(existing.Artifacts))
	for _, a := range existing.Artifacts {
		byFilename[a.Filename] = a
	}
	for _, a := range incoming.Artifacts {
		old, ok := byFilename[a.Filename]
		if !ok {
			return fmt.Sprintf("artifacts (missing %s)", a.Filename)
		}
		if field := artifactImportDiff(old, a); field != "" {
			return fmt.Sprintf("artifacts (%s differs on %s)", a.Filename, field)
		}
	}
	return ""
}

func classifyExistingImport(existing domain.Version, normalized LegacyImportInput) ImportOutcome {
	if existing.Version != normalized.Version.Version {
		return ImportOutcome{
			Action:  ImportActionConflict,
			Reason:  fmt.Sprintf("version_core_conflict: %q already owns SemVer core %q", existing.Version, normalized.Version.VersionCore),
			Version: cloneVersion(existing),
		}
	}
	if existing.Status == domain.StatusRevoked && normalized.Version.Status == domain.StatusPublished {
		return ImportOutcome{
			Action:  ImportActionExists,
			Reason:  "revoked_exists",
			Version: cloneVersion(existing),
		}
	}
	if diff := diffImportedVersion(existing, normalized); diff != "" {
		return ImportOutcome{
			Action:  ImportActionConflict,
			Reason:  "existing version differs: " + diff,
			Version: cloneVersion(existing),
		}
	}
	return ImportOutcome{
		Action:  ImportActionExists,
		Version: cloneVersion(existing),
	}
}

func ensureStandardChannelsMemory(s *MemoryStore) {
	for _, c := range standardChannelSeeds {
		if _, ok := s.channels[c.Key]; !ok {
			s.channels[c.Key] = c
		}
	}
}

// ImportLegacyVersion atomically imports one legacy version with its channel
// associations, artifacts, rollout plans and audit row in MemoryStore.
func (s *MemoryStore) ImportLegacyVersion(_ context.Context, input LegacyImportInput) (ImportOutcome, error) {
	now := time.Now().UTC()
	normalized, err := normalizeImportInput(input, now)
	if err != nil {
		return ImportOutcome{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ensureStandardChannelsMemory(s)
	v := normalized.Version
	if existing, ok := s.versions[v.Version]; ok {
		return classifyExistingImport(cloneVersion(existing), normalized), nil
	}
	for _, existing := range s.versions {
		if existing.VersionCore == v.VersionCore {
			return ImportOutcome{
				Action:  ImportActionConflict,
				Reason:  fmt.Sprintf("version_core_conflict: %q already owns SemVer core %q", existing.Version, v.VersionCore),
				Version: cloneVersion(existing),
			}, nil
		}
	}
	v.Channels = append([]string(nil), normalized.Channels...)
	v.Artifacts = make([]domain.Artifact, len(v.Artifacts))
	copy(v.Artifacts, normalized.Artifacts)
	s.versions[v.Version] = cloneVersion(v)
	for _, p := range normalized.Plans {
		s.plans[planKey{Version: p.Version, Channel: p.Channel, Platform: p.Platform, PackageKind: p.PackageKind}] = clonePlan(p)
	}
	audit := normalized.Audit
	audit.ID = s.nextAuditID
	s.nextAuditID++
	s.audits = append(s.audits, cloneAudit(audit))
	return ImportOutcome{Action: ImportActionImported, Version: cloneVersion(v)}, nil
}

func ensureStandardChannelsTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `INSERT INTO updates.channels (key, display_name, allows_prerelease, sort_order) VALUES
		('release', 'Release', FALSE, 0),
		('beta', 'Beta', TRUE, 1),
		('canary', 'Canary', TRUE, 2)
		ON CONFLICT (key) DO NOTHING`)
	return err
}

func findExistingVersionTx(ctx context.Context, tx pgx.Tx, version, core string) (string, bool, error) {
	var existing string
	err := tx.QueryRow(ctx, `SELECT version FROM updates.versions
		WHERE version = $1 OR version_core = $2
		ORDER BY (version = $1) DESC LIMIT 1 FOR UPDATE`, version, core).Scan(&existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return existing, true, nil
}

func (s *PostgresStore) findExistingVersion(ctx context.Context, version, core string) (string, bool, error) {
	var existing string
	err := s.pool.QueryRow(ctx, `SELECT version FROM updates.versions
		WHERE version = $1 OR version_core = $2
		ORDER BY (version = $1) DESC LIMIT 1`, version, core).Scan(&existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return existing, true, nil
}

// ImportLegacyVersion atomically imports one legacy version in a single
// PostgreSQL transaction. Nothing is written for exists/conflict outcomes.
func (s *PostgresStore) ImportLegacyVersion(ctx context.Context, input LegacyImportInput) (ImportOutcome, error) {
	now := time.Now().UTC()
	normalized, err := normalizeImportInput(input, now)
	if err != nil {
		return ImportOutcome{}, err
	}
	v := normalized.Version

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ImportOutcome{}, err
	}
	defer tx.Rollback(ctx)

	if err := ensureStandardChannelsTx(ctx, tx); err != nil {
		return ImportOutcome{}, err
	}
	existingVersion, found, err := findExistingVersionTx(ctx, tx, v.Version, v.VersionCore)
	if err != nil {
		return ImportOutcome{}, err
	}
	if found {
		if err := tx.Rollback(ctx); err != nil {
			return ImportOutcome{}, err
		}
		existing, err := s.GetVersion(ctx, existingVersion)
		if err != nil {
			return ImportOutcome{}, err
		}
		return classifyExistingImport(existing, normalized), nil
	}

	_, err = tx.Exec(ctx, `INSERT INTO updates.versions (`+versionColumns+`) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		v.Version, v.VersionCore, v.Title, v.Notes, v.Status, v.ForceUpdate,
		v.MinimumVersion, v.ReleaseTag, v.ReleaseID, v.PublishedAt, v.RevokedAt,
		v.RevokeReason, v.RevocationTitle, v.RevocationImpact, v.RevocationRemediation,
		v.RevocationAdvisoryURL, v.Revision, v.CreatedAt, v.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			conflictVersion, ok, lookupErr := s.findExistingVersion(ctx, v.Version, v.VersionCore)
			if lookupErr != nil {
				return ImportOutcome{}, lookupErr
			}
			if ok {
				existing, getErr := s.GetVersion(ctx, conflictVersion)
				if getErr != nil {
					return ImportOutcome{}, getErr
				}
				return classifyExistingImport(existing, normalized), nil
			}
			return ImportOutcome{}, ErrVersionExists
		}
		return ImportOutcome{}, err
	}
	for _, c := range v.Channels {
		if _, err := tx.Exec(ctx, `INSERT INTO updates.version_channels (version, channel) VALUES ($1,$2) ON CONFLICT DO NOTHING`, v.Version, c); err != nil {
			return ImportOutcome{}, err
		}
	}
	for i, a := range v.Artifacts {
		targetJSON, err := json.Marshal(a.TargetPlatforms)
		if err != nil {
			return ImportOutcome{}, err
		}
		rolesJSON, err := json.Marshal(a.Roles)
		if err != nil {
			return ImportOutcome{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO updates.artifacts (
			id, version, position, platform, target_platforms, architecture, kind, variant, display_name,
			sort_order, is_public, filename, relative_path, size_bytes, sha256, signature,
			signature_filename, content_type, roles, install_method, instructions_url, upgrade_hint, ready, source_url
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
			a.ID, v.Version, i, a.Platform, string(targetJSON), a.Architecture, a.Kind, a.Variant, a.DisplayName,
			a.SortOrder, a.IsPublic, a.Filename, a.RelativePath, a.SizeBytes, a.SHA256, a.Signature,
			a.SignatureFilename, a.ContentType, string(rolesJSON), a.InstallMethod, a.InstructionsURL, a.UpgradeHint, a.Ready, a.SourceURL)
		if err != nil {
			if isUniqueViolation(err) {
				return ImportOutcome{}, fmt.Errorf("duplicate artifact: %w", err)
			}
			return ImportOutcome{}, err
		}
	}
	for _, p := range normalized.Plans {
		_, err := tx.Exec(ctx, `INSERT INTO updates.plans (`+planColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			p.Version, p.Channel, p.Platform, p.PackageKind, p.NormalRateBP, p.PriorityRateBP, p.Paused, p.Salt, p.CreatedAt, p.UpdatedAt)
		if err != nil {
			return ImportOutcome{}, err
		}
	}
	audit := normalized.Audit
	if err := tx.QueryRow(ctx, `INSERT INTO updates.audit_logs
		(operator, action, version, channel, reason, request_id, ip_address, before, after, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10) RETURNING id`,
		audit.Operator, audit.Action, audit.Version, audit.Channel, audit.Reason, audit.RequestID, audit.IPAddress,
		jsonbParam(audit.Before), jsonbParam(audit.After), audit.CreatedAt).Scan(&audit.ID); err != nil {
		return ImportOutcome{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ImportOutcome{}, err
	}
	stored, err := s.GetVersion(ctx, v.Version)
	if err != nil {
		return ImportOutcome{}, err
	}
	return ImportOutcome{Action: ImportActionImported, Version: stored}, nil
}
