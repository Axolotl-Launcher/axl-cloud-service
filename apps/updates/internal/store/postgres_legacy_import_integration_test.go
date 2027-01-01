// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func TestPostgresStoreImportLegacyIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer s.Close()

	now := time.Now().UTC().Truncate(time.Microsecond)
	suffix := fmt.Sprintf("%d", now.UnixNano())
	publishedVersion := "97.0.0-import." + suffix
	revokedVersion := "96.0.0-import." + suffix
	cleanupVersions := []string{publishedVersion, revokedVersion}
	cleanupAudits := []string{}
	t.Cleanup(func() {
		for _, v := range cleanupVersions {
			_, _ = s.DeleteVersion(ctx, v)
		}
		for _, reqID := range cleanupAudits {
			_, _ = s.pool.Exec(ctx, `DELETE FROM updates.audit_logs WHERE request_id = $1`, reqID)
		}
	})

	sha := strings.Repeat("b", 64)
	makeInput := func(version, status, channel, filename string) LegacyImportInput {
		v := domain.Version{
			Version:     version,
			Title:       "Axolotl " + version,
			Notes:       "imported",
			Status:      status,
			ForceUpdate: true,
			ReleaseTag:  strPtrImport("v" + version),
			ReleaseID:   int64PtrImport(777),
			PublishedAt: &now,
		}
		if status == domain.StatusRevoked {
			revokedAt := now.Add(time.Minute)
			v.RevokedAt = &revokedAt
			v.RevokeReason = strPtrImport("legacy revoked")
			v.RevocationTitle = strPtrImport("Axolotl " + version)
			v.RevocationImpact = strPtrImport("legacy revoked")
			v.RevocationRemediation = strPtrImport("upgrade")
		}
		return LegacyImportInput{
			Version:  v,
			Channels: []string{channel},
			Artifacts: []domain.Artifact{
				{
					ID:            "art_pg_" + strings.ReplaceAll(version, ".", "_"),
					Platform:      "windows",
					Architecture:  "x86_64",
					Kind:          "installer",
					DisplayName:   "Installer",
					Filename:      filename,
					RelativePath:  version + "/" + filename,
					SizeBytes:     321,
					SHA256:        sha,
					IsPublic:      true,
					Ready:         true,
					InstallMethod: domain.InstallMethodExternal,
					Roles:         []string{domain.RoleFull, domain.RoleRepair},
					ContentType:   "application/octet-stream",
					SourceURL:     "https://legacy.test/dist/" + version + "/" + filename,
				},
			},
			Plans: []domain.Plan{
				{
					Version:        version,
					Channel:        channel,
					Platform:       "windows",
					PackageKind:    "installer",
					NormalRateBP:   10000,
					PriorityRateBP: 10000,
				},
			},
		}
	}

	published := makeInput(publishedVersion, domain.StatusPublished, "release", "pg-installer.exe")
	published.Audit = domain.AuditLog{
		Operator:  "legacy-import",
		Action:    "import_legacy",
		Reason:    "legacy import integration test",
		RequestID: "import-legacy:test:" + suffix,
	}
	cleanupAudits = append(cleanupAudits, published.Audit.RequestID)
	outcome, err := s.ImportLegacyVersion(ctx, published)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if outcome.Action != ImportActionImported {
		t.Fatalf("outcome = %+v", outcome)
	}
	stored, err := s.GetVersion(ctx, publishedVersion)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Status != domain.StatusPublished || stored.Title != "Axolotl "+publishedVersion ||
		len(stored.Channels) != 1 || stored.Channels[0] != "release" ||
		len(stored.Artifacts) != 1 || stored.Artifacts[0].Filename != "pg-installer.exe" ||
		!stored.Artifacts[0].Ready || stored.Artifacts[0].SourceURL == "" {
		t.Fatalf("stored = %+v", stored)
	}
	plans, err := s.ListPlans(ctx, publishedVersion)
	if err != nil || len(plans) != 1 || plans[0].NormalRateBP != 10000 || len(plans[0].Salt) != 32 {
		t.Fatalf("plans = %+v err=%v", plans, err)
	}
	logs, err := s.ListAuditLogs(ctx, 50)
	if err != nil {
		t.Fatalf("audit logs: %v", err)
	}
	foundAudit := false
	for _, entry := range logs {
		if entry.RequestID == published.Audit.RequestID {
			foundAudit = true
			if entry.Operator != "legacy-import" || entry.Action != "import_legacy" ||
				entry.Version != publishedVersion || entry.Channel != "release" {
				t.Fatalf("audit entry = %+v", entry)
			}
		}
	}
	if !foundAudit {
		t.Fatal("audit row not found")
	}

	// Idempotent repeat.
	outcome, err = s.ImportLegacyVersion(ctx, published)
	if err != nil || outcome.Action != ImportActionExists || outcome.Reason != "" {
		t.Fatalf("repeat outcome=%+v err=%v", outcome, err)
	}

	// Different artifacts for an existing version conflict without mutation.
	conflict := makeInput(publishedVersion, domain.StatusPublished, "release", "other.exe")
	outcome, err = s.ImportLegacyVersion(ctx, conflict)
	if err != nil || outcome.Action != ImportActionConflict {
		t.Fatalf("conflict outcome=%+v err=%v", outcome, err)
	}
	afterConflict, _ := s.GetVersion(ctx, publishedVersion)
	if len(afterConflict.Artifacts) != 1 || afterConflict.Artifacts[0].Filename != "pg-installer.exe" {
		t.Fatalf("conflict mutated existing artifacts: %+v", afterConflict.Artifacts)
	}

	// A different version string sharing the SemVer core also conflicts.
	coreConflict := makeInput(publishedVersion+"+build.2", domain.StatusPublished, "release", "pg-installer.exe")
	outcome, err = s.ImportLegacyVersion(ctx, coreConflict)
	if err != nil || outcome.Action != ImportActionConflict || !strings.Contains(outcome.Reason, "version_core_conflict") {
		t.Fatalf("core conflict outcome=%+v err=%v", outcome, err)
	}
	if _, err := s.GetVersion(ctx, publishedVersion+"+build.2"); err == nil {
		t.Fatal("core conflict must not insert a version")
	}

	// Revoked legacy version stays revoked and is not resurrected by a published import.
	revoked := makeInput(revokedVersion, domain.StatusRevoked, "beta", "pg-beta.exe")
	revoked.Audit = domain.AuditLog{
		Operator:  "legacy-import",
		Action:    "import_legacy",
		Reason:    "legacy import integration test",
		RequestID: "import-legacy:test-revoked:" + suffix,
	}
	cleanupAudits = append(cleanupAudits, revoked.Audit.RequestID)
	outcome, err = s.ImportLegacyVersion(ctx, revoked)
	if err != nil || outcome.Action != ImportActionImported {
		t.Fatalf("revoked outcome=%+v err=%v", outcome, err)
	}
	revokedStored, err := s.GetVersion(ctx, revokedVersion)
	if err != nil || revokedStored.Status != domain.StatusRevoked || revokedStored.RevokedAt == nil ||
		revokedStored.RevokeReason == nil || *revokedStored.RevokeReason != "legacy revoked" {
		t.Fatalf("revoked stored=%+v err=%v", revokedStored, err)
	}
	resurrect := makeInput(revokedVersion, domain.StatusPublished, "beta", "pg-beta.exe")
	outcome, err = s.ImportLegacyVersion(ctx, resurrect)
	if err != nil || outcome.Action != ImportActionExists || outcome.Reason != "revoked_exists" {
		t.Fatalf("resurrect outcome=%+v err=%v", outcome, err)
	}
	stillRevoked, _ := s.GetVersion(ctx, revokedVersion)
	if stillRevoked.Status != domain.StatusRevoked || stillRevoked.RevokedAt == nil {
		t.Fatalf("revoked version resurrected: %+v", stillRevoked)
	}
}
