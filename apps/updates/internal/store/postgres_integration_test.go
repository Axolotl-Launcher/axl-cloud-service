// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

// TestPostgresStoreIntegration exercises the PostgreSQL store when
// TEST_DATABASE_URL is set. It is skipped otherwise so unit test runs never
// require a database.
func TestPostgresStoreIntegration(t *testing.T) {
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
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	channels, err := s.ListChannels(ctx)
	if err != nil || len(channels) < 3 {
		t.Fatalf("channels = %+v err=%v", channels, err)
	}

	suffix := time.Now().UTC().Format("20060102150405.000000000")
	version := "9.9." + strings.ReplaceAll(suffix, ".", "")
	// Use a valid SemVer version derived from the timestamp.
	version = "99.0.0-" + strings.ReplaceAll(strings.ReplaceAll(suffix, ".", "-"), ":", "-")
	sha := strings.Repeat("a", 64)
	now := time.Now().UTC().Truncate(time.Microsecond)
	created, err := s.CreateVersion(ctx, domain.Version{
		Version: version, Title: "Integration", Notes: "notes", Status: domain.StatusPublished,
		PublishedAt: &now, ForceUpdate: false,
	}, []string{"release"}, []domain.Artifact{
		{Platform: "windows", Architecture: "x86_64", Kind: "installer", Filename: "integration-setup.exe", SizeBytes: 42, SHA256: sha, IsPublic: true, Roles: []string{"full", "repair"}, Ready: true, InstallMethod: domain.InstallMethodExternal},
	})
	if err != nil {
		t.Fatalf("create version: %v", err)
	}
	defer func() { _, _ = s.DeleteVersion(ctx, version) }()
	if created.Revision != 1 || len(created.Artifacts) != 1 || created.Artifacts[0].ID == "" || created.Channels[0] != "release" {
		t.Fatalf("created = %+v", created)
	}
	if _, err := s.CreateVersion(ctx, domain.Version{Version: version + "+build", Title: "dup", Status: domain.StatusDraft}, []string{"release"}, nil); !errors.Is(err, ErrVersionExists) {
		t.Fatalf("expected core duplicate error, got %v", err)
	}
	plan, updated, err := s.PutPlan(ctx, domain.Plan{Version: version, Channel: "release", Platform: "windows", PackageKind: "installer", NormalRateBP: 100, PriorityRateBP: 500}, created.Revision, now)
	if err != nil {
		t.Fatalf("put plan: %v", err)
	}
	if len(plan.Salt) != 32 || updated.Revision != 2 {
		t.Fatalf("plan = %+v updated revision=%d", plan, updated.Revision)
	}
	plan2, _, err := s.PutPlan(ctx, domain.Plan{Version: version, Channel: "release", Platform: "windows", PackageKind: "installer", NormalRateBP: 200, PriorityRateBP: 600, Paused: true}, 2, now)
	if err != nil || plan2.Salt != plan.Salt {
		t.Fatalf("plan update: %+v err=%v", plan2, err)
	}
	if _, _, err := s.PutPlan(ctx, domain.Plan{Version: version, Channel: "release", Platform: "windows", PackageKind: "installer"}, 2, now); err == nil {
		t.Fatal("expected revision conflict")
	}
	if _, err := s.PatchVersion(ctx, version, 2, domain.VersionPatch{Title: strPtrStore("patched")}, now); err == nil {
		t.Fatal("expected patch conflict")
	}
	patched, err := s.PatchVersion(ctx, version, 3, domain.VersionPatch{Title: strPtrStore("patched")}, now)
	if err != nil || patched.Title != "patched" || patched.Revision != 4 {
		t.Fatalf("patch: %+v err=%v", patched, err)
	}
	rule, err := s.PutMinSupported(ctx, domain.MinSupported{Channel: "release", Platform: "windows-x86_64", PackageKind: "*", MinVersion: version}, 0, now)
	if err != nil || rule.Revision != 1 {
		t.Fatalf("put min supported: %+v err=%v", rule, err)
	}
	if _, err := s.PutMinSupported(ctx, domain.MinSupported{Channel: "release", Platform: "windows-x86_64", PackageKind: "*", MinVersion: version}, 0, now); err == nil {
		t.Fatal("expected min supported conflict")
	}
	revoked, err := s.RevokeVersion(ctx, version, ptrInt(patched.Revision), domain.RevocationData{Reason: "bad", Impact: "impact"}, now)
	if err != nil || revoked.Status != domain.StatusRevoked || revoked.RevokeReason == nil {
		t.Fatalf("revoke: %+v err=%v", revoked, err)
	}
	audit, err := s.AppendAudit(ctx, domain.AuditLog{Operator: "tester", Action: "test", Version: version, Channel: "release", Before: []byte(`{"a":1}`), After: []byte(`{"b":2}`), CreatedAt: now})
	if err != nil || audit.ID == 0 {
		t.Fatalf("audit: %+v err=%v", audit, err)
	}
	logs, err := s.ListAuditLogs(ctx, 5)
	if err != nil || len(logs) == 0 || logs[0].Action != "test" {
		t.Fatalf("audit logs: %+v err=%v", logs, err)
	}
	restored, err := s.RestoreVersion(ctx, version, now)
	if err != nil || restored.Status != domain.StatusPublished {
		t.Fatalf("restore: %+v err=%v", restored, err)
	}
	// Clean up the min-supported rule row left by this test.
	_, _ = s.pool.Exec(ctx, `DELETE FROM updates.min_supported WHERE channel='release' AND platform='windows-x86_64' AND package_kind='*' AND min_version=$1`, version)
}

func ptrInt(v int) *int { return &v }
