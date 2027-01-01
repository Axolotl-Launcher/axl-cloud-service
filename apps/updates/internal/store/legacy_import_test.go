// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func strPtrImport(s string) *string { return &s }
func int64PtrImport(v int64) *int64 { return &v }

func legacyImportFixture(version, status string) LegacyImportInput {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	sha := strings.Repeat("a", 64)
	v := domain.Version{
		Version:     version,
		Title:       "Axolotl " + version,
		Notes:       "legacy notes",
		Status:      status,
		ForceUpdate: true,
		ReleaseTag:  strPtrImport("v" + version),
		ReleaseID:   int64PtrImport(4242),
		PublishedAt: &now,
	}
	if status == domain.StatusRevoked {
		revokedAt := now.Add(time.Hour)
		v.RevokedAt = &revokedAt
		v.RevokeReason = strPtrImport("bad build")
		v.RevocationTitle = strPtrImport("Axolotl " + version)
		v.RevocationImpact = strPtrImport("bad build")
		v.RevocationRemediation = strPtrImport("upgrade now")
	}
	return LegacyImportInput{
		Version:  v,
		Channels: []string{"release"},
		Artifacts: []domain.Artifact{
			{
				ID:           "art_fixture_1",
				Platform:     "windows",
				Architecture: "x86_64",
				Kind:         "installer",
				DisplayName:  "Installer",
				Filename:     "Axolotl_" + version + "_setup.exe",
				SizeBytes:    123,
				SHA256:       sha,
				IsPublic:     true,
				Ready:        true,
				SourceURL:    "https://legacy.test/dist/" + version + "/Axolotl_" + version + "_setup.exe",
			},
		},
		Plans: []domain.Plan{
			{
				Version:        version,
				Channel:        "release",
				Platform:       "windows",
				PackageKind:    "installer",
				NormalRateBP:   10000,
				PriorityRateBP: 10000,
			},
		},
		Audit: domain.AuditLog{
			Operator:  "legacy-import",
			Action:    "import_legacy",
			Reason:    "legacy import from https://legacy.test",
			RequestID: "import-legacy:123",
		},
	}
}

func TestMemoryStoreImportLegacyVersionImportedAndIdempotent(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	input := legacyImportFixture("2.0.0", domain.StatusPublished)
	// RelativePath and roles/install_method defaults are filled by the store.
	input.Artifacts[0].RelativePath = ""
	input.Artifacts[0].Roles = nil
	input.Artifacts[0].InstallMethod = ""
	input.Plans[0].Salt = ""

	outcome, err := s.ImportLegacyVersion(ctx, input)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if outcome.Action != ImportActionImported {
		t.Fatalf("outcome = %+v", outcome)
	}
	v, err := s.GetVersion(ctx, "2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != domain.StatusPublished || v.Title != "Axolotl 2.0.0" || !v.ForceUpdate ||
		v.ReleaseTag == nil || *v.ReleaseTag != "v2.0.0" || v.ReleaseID == nil || *v.ReleaseID != 4242 {
		t.Fatalf("version = %+v", v)
	}
	if len(v.Channels) != 1 || v.Channels[0] != "release" {
		t.Fatalf("channels = %+v", v.Channels)
	}
	if len(v.Artifacts) != 1 {
		t.Fatalf("artifacts = %+v", v.Artifacts)
	}
	a := v.Artifacts[0]
	if a.RelativePath != "2.0.0/Axolotl_2.0.0_setup.exe" {
		t.Fatalf("relative path = %q", a.RelativePath)
	}
	if len(a.Roles) != 2 || !a.HasRole(domain.RoleFull) || !a.HasRole(domain.RoleRepair) {
		t.Fatalf("roles = %+v", a.Roles)
	}
	if a.InstallMethod != domain.InstallMethodExternal || a.ContentType != "application/octet-stream" {
		t.Fatalf("artifact defaults = %+v", a)
	}
	plans, err := s.ListPlans(ctx, "2.0.0")
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans = %+v err=%v", plans, err)
	}
	if plans[0].NormalRateBP != 10000 || plans[0].PriorityRateBP != 10000 || len(plans[0].Salt) != 32 {
		t.Fatalf("plan = %+v", plans[0])
	}
	logs, err := s.ListAuditLogs(ctx, 0)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %+v err=%v", logs, err)
	}
	if logs[0].Operator != "legacy-import" || logs[0].Action != "import_legacy" || logs[0].Version != "2.0.0" ||
		logs[0].Channel != "release" || logs[0].RequestID != "import-legacy:123" || logs[0].Reason == "" {
		t.Fatalf("audit = %+v", logs[0])
	}

	// Second import is idempotent: exists, no duplicate plans/audits, no mutation.
	outcome, err = s.ImportLegacyVersion(ctx, input)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if outcome.Action != ImportActionExists || outcome.Reason != "" {
		t.Fatalf("second outcome = %+v", outcome)
	}
	plans2, _ := s.ListPlans(ctx, "2.0.0")
	logs2, _ := s.ListAuditLogs(ctx, 0)
	v2, _ := s.GetVersion(ctx, "2.0.0")
	if len(plans2) != 1 || len(logs2) != 1 || v2.Revision != 1 {
		t.Fatalf("idempotent run mutated store: plans=%d logs=%d rev=%d", len(plans2), len(logs2), v2.Revision)
	}
}

func TestMemoryStoreImportLegacyVersionRevokedAndNoResurrect(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	revoked := legacyImportFixture("2.0.0-beta.1", domain.StatusRevoked)
	revoked.Channels = []string{"beta"}
	revoked.Plans[0].Channel = "beta"
	outcome, err := s.ImportLegacyVersion(ctx, revoked)
	if err != nil || outcome.Action != ImportActionImported {
		t.Fatalf("import revoked outcome=%+v err=%v", outcome, err)
	}
	v, err := s.GetVersion(ctx, "2.0.0-beta.1")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != domain.StatusRevoked || v.RevokedAt == nil || v.RevokeReason == nil || *v.RevokeReason != "bad build" {
		t.Fatalf("revoked version = %+v", v)
	}
	if v.RevocationTitle == nil || *v.RevocationTitle != "Axolotl 2.0.0-beta.1" ||
		v.RevocationImpact == nil || *v.RevocationImpact != "bad build" ||
		v.RevocationRemediation == nil || *v.RevocationRemediation != "upgrade now" {
		t.Fatalf("revocation notice = %+v", v)
	}

	// Re-importing the same revoked version is idempotent.
	outcome, err = s.ImportLegacyVersion(ctx, revoked)
	if err != nil || outcome.Action != ImportActionExists || outcome.Reason != "" {
		t.Fatalf("re-import revoked outcome=%+v err=%v", outcome, err)
	}

	// A published legacy version must not resurrect an existing revoked version.
	published := legacyImportFixture("2.0.0-beta.1", domain.StatusPublished)
	published.Channels = []string{"beta"}
	published.Plans[0].Channel = "beta"
	outcome, err = s.ImportLegacyVersion(ctx, published)
	if err != nil {
		t.Fatalf("resurrect attempt error: %v", err)
	}
	if outcome.Action != ImportActionExists || outcome.Reason != "revoked_exists" {
		t.Fatalf("resurrect outcome = %+v", outcome)
	}
	after, _ := s.GetVersion(ctx, "2.0.0-beta.1")
	if after.Status != domain.StatusRevoked || after.RevokedAt == nil {
		t.Fatalf("revoked version was resurrected: %+v", after)
	}
}

func TestMemoryStoreImportLegacyVersionConflict(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	input := legacyImportFixture("3.0.0", domain.StatusPublished)
	if outcome, err := s.ImportLegacyVersion(ctx, input); err != nil || outcome.Action != ImportActionImported {
		t.Fatalf("import outcome=%+v err=%v", outcome, err)
	}

	conflicting := legacyImportFixture("3.0.0", domain.StatusPublished)
	conflicting.Artifacts[0].Filename = "different.exe"
	conflicting.Artifacts[0].SourceURL = "https://legacy.test/dist/3.0.0/different.exe"
	outcome, err := s.ImportLegacyVersion(ctx, conflicting)
	if err != nil {
		t.Fatalf("conflict error: %v", err)
	}
	if outcome.Action != ImportActionConflict || !strings.Contains(outcome.Reason, "artifacts") {
		t.Fatalf("conflict outcome = %+v", outcome)
	}
	v, _ := s.GetVersion(ctx, "3.0.0")
	if len(v.Artifacts) != 1 || v.Artifacts[0].Filename != "Axolotl_3.0.0_setup.exe" {
		t.Fatalf("conflict mutated existing version: %+v", v.Artifacts)
	}
	logs, _ := s.ListAuditLogs(ctx, 0)
	if len(logs) != 1 {
		t.Fatalf("conflict wrote audit row: %+v", logs)
	}

	// Same SemVer core with different build metadata also conflicts.
	coreConflict := legacyImportFixture("3.0.0+build.2", domain.StatusPublished)
	outcome, err = s.ImportLegacyVersion(ctx, coreConflict)
	if err != nil {
		t.Fatalf("core conflict error: %v", err)
	}
	if outcome.Action != ImportActionConflict || !strings.Contains(outcome.Reason, "version_core_conflict") {
		t.Fatalf("core conflict outcome = %+v", outcome)
	}
	if _, err := s.GetVersion(ctx, "3.0.0+build.2"); err == nil {
		t.Fatal("core conflict must not insert a version")
	}
}

func TestMemoryStoreImportLegacyVersionValidationIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	input := legacyImportFixture("4.0.0", domain.StatusPublished)
	input.Artifacts = append(input.Artifacts, input.Artifacts[0])
	if _, err := s.ImportLegacyVersion(ctx, input); err == nil {
		t.Fatal("expected duplicate filename validation error")
	}
	versions, _ := s.ListVersions(ctx)
	plans, _ := s.ListAllPlans(ctx)
	logs, _ := s.ListAuditLogs(ctx, 0)
	if len(versions) != 0 || len(plans) != 0 || len(logs) != 0 {
		t.Fatalf("failed import left partial writes: versions=%d plans=%d logs=%d", len(versions), len(plans), len(logs))
	}

	badPlan := legacyImportFixture("4.0.0", domain.StatusPublished)
	badPlan.Plans[0].Channel = "beta"
	if _, err := s.ImportLegacyVersion(ctx, badPlan); err == nil {
		t.Fatal("expected plan channel validation error")
	}
	versions, _ = s.ListVersions(ctx)
	if len(versions) != 0 {
		t.Fatalf("failed plan validation left partial writes: %+v", versions)
	}
}
