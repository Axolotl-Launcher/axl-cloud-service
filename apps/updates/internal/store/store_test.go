// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func TestMemoryStoreChannelsAndVersionLifecycle(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	channels, err := s.ListChannels(ctx)
	if err != nil || len(channels) != 3 {
		t.Fatalf("channels = %+v err=%v", channels, err)
	}
	if channels[0].Key != "release" || channels[0].AllowsPrerelease || !channels[1].AllowsPrerelease || channels[2].Key != "canary" {
		t.Fatalf("channel seed wrong: %+v", channels)
	}
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	sha := strings.Repeat("a", 64)
	artifact := domain.Artifact{ID: "a1", Platform: "windows", Architecture: "x86_64", Kind: "installer", Filename: "a.exe", SizeBytes: 5, SHA256: sha, IsPublic: true}
	v, err := s.CreateVersion(ctx, domain.Version{Version: "1.2.3", Title: "t", Notes: "n", Status: domain.StatusDraft}, []string{"release"}, []domain.Artifact{artifact})
	if err != nil {
		t.Fatal(err)
	}
	if v.Revision != 1 || v.VersionCore != "1.2.3" || len(v.Artifacts) != 1 || v.Artifacts[0].ID != "a1" || v.Artifacts[0].RelativePath != "dist/1.2.3/a.exe" {
		t.Fatalf("created version wrong: %+v", v)
	}
	// Same precedence with different build metadata cannot coexist.
	if _, err := s.CreateVersion(ctx, domain.Version{Version: "1.2.3+build.4", Title: "t", Status: domain.StatusDraft}, []string{"release"}, nil); !errors.Is(err, ErrVersionExists) {
		t.Fatalf("expected ErrVersionExists for duplicate core, got %v", err)
	}
	if _, err := s.PatchVersion(ctx, "1.2.3", 9, domain.VersionPatch{Title: strPtrStore("x")}, now); err == nil {
		t.Fatal("expected revision conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current != 1 {
			t.Fatalf("unexpected conflict error: %v", err)
		}
	}
	patched, err := s.PatchVersion(ctx, "1.2.3", 1, domain.VersionPatch{Title: strPtrStore("new")}, now)
	if err != nil || patched.Revision != 2 || patched.Title != "new" {
		t.Fatalf("patch failed: %+v err=%v", patched, err)
	}
	// PutPlan requires the current revision, bumps it and preserves salt.
	plan, updated, err := s.PutPlan(ctx, domain.Plan{Version: "1.2.3", Channel: "release", Platform: "windows", PackageKind: "installer", NormalRateBP: 100, PriorityRateBP: 500}, 2, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Salt) != 32 || updated.Revision != 3 {
		t.Fatalf("plan/update wrong: plan=%+v version=%+v", plan, updated)
	}
	plan2, updated2, err := s.PutPlan(ctx, domain.Plan{Version: "1.2.3", Channel: "release", Platform: "windows", PackageKind: "installer", NormalRateBP: 200, PriorityRateBP: 600, Paused: true}, 3, now)
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Salt != plan.Salt || plan2.NormalRateBP != 200 || !plan2.Paused || updated2.Revision != 4 {
		t.Fatalf("plan update wrong: %+v", plan2)
	}
	if _, _, err := s.PutPlan(ctx, domain.Plan{Version: "1.2.3", Channel: "release", Platform: "windows", PackageKind: "installer"}, 3, now); err == nil {
		t.Fatal("expected stale plan revision conflict")
	}
	// Min-supported revision 0 create then conflict.
	rule, err := s.PutMinSupported(ctx, domain.MinSupported{Channel: "release", Platform: "windows-x86_64", PackageKind: "*", MinVersion: "1.0.0"}, 0, now)
	if err != nil || rule.Revision != 1 {
		t.Fatalf("create rule: %+v err=%v", rule, err)
	}
	if _, err := s.PutMinSupported(ctx, domain.MinSupported{Channel: "release", Platform: "windows-x86_64", PackageKind: "*", MinVersion: "1.0.0"}, 0, now); err == nil {
		t.Fatal("expected rule revision conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current != 1 {
			t.Fatalf("unexpected rule conflict: %v", err)
		}
	}
	rule2, err := s.PutMinSupported(ctx, domain.MinSupported{Channel: "release", Platform: "windows-x86_64", PackageKind: "*", MinVersion: "1.1.0"}, 1, now)
	if err != nil || rule2.Revision != 2 || rule2.MinVersion != "1.1.0" {
		t.Fatalf("update rule: %+v err=%v", rule2, err)
	}
	// Revoke/restore/force/delete.
	revoked, err := s.RevokeVersion(ctx, "1.2.3", nil, domain.RevocationData{Reason: "bad", Impact: "impact"}, now)
	if err != nil || revoked.Status != domain.StatusRevoked || revoked.RevokedAt == nil || revoked.RevokeReason == nil || *revoked.RevokeReason != "bad" || revoked.RevocationImpact == nil {
		t.Fatalf("revoke wrong: %+v err=%v", revoked, err)
	}
	if _, err := s.SetForceUpdate(ctx, "1.2.3", true, now); err != nil {
		t.Fatal(err)
	}
	restored, err := s.RestoreVersion(ctx, "1.2.3", now.Add(time.Minute))
	if err != nil || restored.Status != domain.StatusPublished || restored.RevokedAt != nil || restored.RevocationImpact != nil || restored.PublishedAt == nil {
		t.Fatalf("restore wrong: %+v err=%v", restored, err)
	}
	deleted, err := s.DeleteVersion(ctx, "1.2.3")
	if err != nil || len(deleted.Artifacts) != 1 {
		t.Fatalf("delete wrong: %+v err=%v", deleted, err)
	}
	if _, err := s.GetVersion(ctx, "1.2.3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found after delete, got %v", err)
	}
	plans, _ := s.ListAllPlans(ctx)
	if len(plans) != 0 {
		t.Fatalf("plans not cascaded: %+v", plans)
	}
	// Audit ordering newest first.
	_, _ = s.AppendAudit(ctx, domain.AuditLog{Operator: "a", Action: "first", Before: json.RawMessage(`{"x":1}`), CreatedAt: now})
	_, _ = s.AppendAudit(ctx, domain.AuditLog{Operator: "b", Action: "second", CreatedAt: now.Add(time.Second)})
	logs, err := s.ListAuditLogs(ctx, 0)
	if err != nil || len(logs) != 2 || logs[0].Action != "second" || string(logs[1].Before) != `{"x":1}` {
		t.Fatalf("audit logs wrong: %+v err=%v", logs, err)
	}
}

func strPtrStore(s string) *string { return &s }

func TestMemoryStoreReleaseTasksAndPublishGuards(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	sha := strings.Repeat("a", 64)
	artifact := domain.Artifact{ID: "art-1", Platform: "windows", Architecture: "x86_64", Kind: "installer", Filename: "a.exe", SizeBytes: 5, SHA256: sha, IsPublic: true, Ready: false, Roles: []string{"full", "repair"}}
	if _, err := s.CreateVersion(ctx, domain.Version{Version: "1.0.0", Title: "t", Status: domain.StatusPending}, []string{"release"}, []domain.Artifact{artifact}); err != nil {
		t.Fatal(err)
	}
	tasks := []domain.ReleaseTask{
		{ID: "t1", Version: "1.0.0", Plugin: domain.PluginAssetsStage, Position: 0, Required: true, State: domain.TaskPending, CreatedAt: now, UpdatedAt: now},
		{ID: "t2", Version: "1.0.0", Plugin: domain.PluginArtifactVerify, Position: 1, Required: true, State: domain.TaskPending, CreatedAt: now, UpdatedAt: now},
		{ID: "t3", Version: "1.0.0", Plugin: domain.PluginAssetsPrune, Position: 2, Required: false, State: domain.TaskPending, CreatedAt: now, UpdatedAt: now},
	}
	if err := s.CreateReleaseTasks(ctx, tasks); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateReleaseTasks(ctx, []domain.ReleaseTask{{ID: "t1", Version: "1.0.0", Plugin: "other"}}); err == nil {
		t.Fatal("expected duplicate task id error")
	}
	list, err := s.ListReleaseTasks(ctx, "1.0.0")
	if err != nil || len(list) != 3 || list[0].ID != "t1" || list[2].ID != "t3" {
		t.Fatalf("tasks = %+v err=%v", list, err)
	}
	claimed, err := s.ClaimReleaseTask(ctx, "t1", now)
	if err != nil || claimed.State != domain.TaskRunning || claimed.Attempts != 1 {
		t.Fatalf("claim = %+v err=%v", claimed, err)
	}
	if _, err := s.ClaimReleaseTask(ctx, "t1", now); !errors.Is(err, ErrTaskNotPending) {
		t.Fatalf("second claim err = %v", err)
	}
	if _, err := s.RetryReleaseTask(ctx, "t1", now); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("retry running err = %v", err)
	}
	failed, err := s.FinishReleaseTask(ctx, "t1", domain.TaskFailed, "boom", "log line", now)
	if err != nil || failed.State != domain.TaskFailed || failed.LastError != "boom" || failed.Log != "log line" || failed.FinishedAt == nil {
		t.Fatalf("finish failed = %+v err=%v", failed, err)
	}
	if _, err := s.FinishReleaseTask(ctx, "t1", domain.TaskSucceeded, "", "", now); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("finish failed task err = %v", err)
	}
	retried, err := s.RetryReleaseTask(ctx, "t1", now.Add(time.Second))
	if err != nil || retried.State != domain.TaskPending || retried.Attempts != 1 || retried.LastError != "" || retried.FinishedAt != nil {
		t.Fatalf("retry = %+v err=%v", retried, err)
	}
	if _, err := s.ClaimReleaseTask(ctx, "t1", now); err != nil {
		t.Fatal(err)
	}
	done, err := s.FinishReleaseTask(ctx, "t1", domain.TaskSucceeded, "ignored", "ok", now)
	if err != nil || done.State != domain.TaskSucceeded || done.LastError != "" || done.Log != "ok" {
		t.Fatalf("finish succeeded = %+v err=%v", done, err)
	}
	if _, err := s.RetryReleaseTask(ctx, "t1", now); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("retry succeeded err = %v", err)
	}
	// Stage updates fill sha and ready; stage failure marks ready false.
	updates := []domain.StageArtifactUpdate{{Filename: "a.exe", SizeBytes: 9, SHA256: strings.Repeat("b", 64), RelativePath: "dist/1.0.0/a.exe", ContentType: "x/y", Stored: true}}
	v, err := s.UpdateArtifactsAfterStage(ctx, "1.0.0", updates, now)
	if err != nil || !v.Artifacts[0].Ready || v.Artifacts[0].SHA256 != strings.Repeat("b", 64) || v.Artifacts[0].SizeBytes != 9 {
		t.Fatalf("stage update = %+v err=%v", v, err)
	}
	v, err = s.UpdateArtifactsAfterStage(ctx, "1.0.0", []domain.StageArtifactUpdate{{Filename: "a.exe", Stored: false}}, now)
	if err != nil || v.Artifacts[0].Ready {
		t.Fatalf("failed stage update = %+v err=%v", v, err)
	}
	v, err = s.UpdateArtifactsReadiness(ctx, "1.0.0", map[string]bool{"a.exe": true}, now)
	if err != nil || !v.Artifacts[0].Ready {
		t.Fatalf("readiness update = %+v err=%v", v, err)
	}
	// Pending -> published transition.
	published, err := s.PublishPendingVersion(ctx, "1.0.0", now)
	if err != nil || !published {
		t.Fatalf("publish = %v err=%v", published, err)
	}
	v, _ = s.GetVersion(ctx, "1.0.0")
	if v.Status != domain.StatusPublished || v.PublishedAt == nil || v.Revision != 2 {
		t.Fatalf("published version = %+v", v)
	}
	if again, _ := s.PublishPendingVersion(ctx, "1.0.0", now); again {
		t.Fatal("published twice")
	}
	// Revoked guard: revoke a pending version, then publish/update must refuse.
	if _, err := s.CreateVersion(ctx, domain.Version{Version: "2.0.0", Title: "t", Status: domain.StatusPending}, []string{"release"}, []domain.Artifact{artifact}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateReleaseTasks(ctx, []domain.ReleaseTask{{ID: "u1", Version: "2.0.0", Plugin: domain.PluginAssetsStage, Position: 0, Required: true, State: domain.TaskPending}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeVersion(ctx, "2.0.0", nil, domain.RevocationData{Reason: "bad"}, now); err != nil {
		t.Fatal(err)
	}
	if published, err := s.PublishPendingVersion(ctx, "2.0.0", now); err != nil || published {
		t.Fatalf("revoked version published: %v err=%v", published, err)
	}
	if _, err := s.UpdateArtifactsAfterStage(ctx, "2.0.0", updates, now); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("stage update on revoked err = %v", err)
	}
	if _, err := s.UpdateArtifactsReadiness(ctx, "2.0.0", map[string]bool{"a.exe": true}, now); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("readiness update on revoked err = %v", err)
	}
	v, _ = s.GetVersion(ctx, "2.0.0")
	if v.Status != domain.StatusRevoked || v.PublishedAt != nil {
		t.Fatalf("revoked version changed: %+v", v)
	}
	// Deleting a version cascades release tasks.
	if _, err := s.DeleteVersion(ctx, "2.0.0"); err != nil {
		t.Fatal(err)
	}
	if tasks, _ := s.ListReleaseTasks(ctx, "2.0.0"); len(tasks) != 0 {
		t.Fatalf("tasks not cascaded: %+v", tasks)
	}
}
