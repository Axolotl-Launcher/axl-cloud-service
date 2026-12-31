// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
)

func testExpr(t *testing.T, raw string) rule.Expr {
	t.Helper()
	expr, err := rule.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse expr: %v", err)
	}
	return expr
}

func testAdvisoryInput() domain.AdvisoryInput {
	return domain.AdvisoryInput{
		Title:       "Example advisory",
		Summary:     "summary",
		Severity:    domain.SeverityHigh,
		Impact:      "impact",
		Remediation: "upgrade",
		References:  []string{"https://example.com/advisory"},
	}
}

func testRuleInput(t *testing.T, advisoryID, action, rangeExpr string) domain.RuleInput {
	t.Helper()
	return domain.RuleInput{
		AdvisoryID: advisoryID,
		Action:     domain.Action(action),
		Match:      testExpr(t, `{"predicate":{"component":"minecraft","version_range":"`+rangeExpr+`"}}`),
		Remediation: domain.Remediation{
			Message: "Upgrade the affected component.",
			FixedVersions: []domain.FixedVersion{
				{Component: "minecraft", Version: "1.21.1"},
			},
			DisableComponent: &domain.DisableComponent{Component: "mod", ModID: "example-mod", Hint: "Disable it"},
			RestoreHint:      "Re-enable it later",
		},
	}
}

func TestMemoryStoreAdvisoryAndRuleLifecycle(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	s := NewMemoryStoreAt(base)

	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.RulesRevision != 0 || !snap.UpdatedAt.Equal(base) || len(snap.Advisories) != 0 || len(snap.Rules) != 0 {
		t.Fatalf("initial snapshot wrong: %+v", snap)
	}
	if _, err := s.GetAdvisory(ctx, "missing"); !errors.Is(err, ErrAdvisoryNotFound) {
		t.Fatalf("GetAdvisory missing = %v", err)
	}
	if _, err := s.GetRule(ctx, "missing"); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("GetRule missing = %v", err)
	}

	meta1 := MutationMeta{Actor: "alice", RequestID: "req-1", Now: base.Add(time.Second)}
	adv, err := s.CreateAdvisory(ctx, meta1, testAdvisoryInput())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(adv.ID, "adv_") || len(adv.ID) != len("adv_")+26 {
		t.Fatalf("advisory id = %q", adv.ID)
	}
	if adv.Status != domain.AdvisoryStatusActive || adv.Revision != 1 || !adv.PublishedAt.Equal(meta1.Now) || adv.RevisedAt != nil || adv.RevokedAt != nil {
		t.Fatalf("created advisory wrong: %+v", adv)
	}
	snap, _ = s.Snapshot(ctx)
	if snap.RulesRevision != 1 || !snap.UpdatedAt.Equal(meta1.Now) {
		t.Fatalf("snapshot after create: %+v", snap)
	}
	audits, err := s.ListAuditLogs(ctx, EntityTypeAdvisory, adv.ID)
	if err != nil || len(audits) != 1 {
		t.Fatalf("audits after create = %+v err=%v", audits, err)
	}
	if audits[0].Action != AuditActionCreateAdvisory || audits[0].Actor != "alice" || audits[0].RequestID != "req-1" || audits[0].Before != nil || len(audits[0].After) == 0 {
		t.Fatalf("create audit wrong: %+v", audits[0])
	}

	// Revision conflict and revocation conflict.
	if _, err := s.UpdateAdvisory(ctx, meta1, adv.ID, 9, testAdvisoryInput()); err == nil {
		t.Fatal("expected revision conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current != 1 || conflict.Revoked {
			t.Fatalf("conflict = %#v", err)
		}
	}
	updatedInput := testAdvisoryInput()
	updatedInput.Title = "Revised title"
	updatedInput.References = []string{"https://example.com/a", "https://example.com/b"}
	meta2 := MutationMeta{Actor: "bob", RequestID: "req-2", Now: base.Add(2 * time.Second)}
	updated, err := s.UpdateAdvisory(ctx, meta2, adv.ID, 1, updatedInput)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != domain.AdvisoryStatusRevised || updated.Revision != 2 || updated.Title != "Revised title" || updated.RevisedAt == nil || !updated.RevisedAt.Equal(meta2.Now) {
		t.Fatalf("updated advisory wrong: %+v", updated)
	}
	audits, _ = s.ListAuditLogs(ctx, EntityTypeAdvisory, adv.ID)
	if len(audits) != 2 || audits[1].Action != AuditActionUpdateAdvisory || len(audits[1].Before) == 0 || len(audits[1].After) == 0 {
		t.Fatalf("update audit wrong: %+v", audits)
	}

	// Rules require an existing non-revoked advisory.
	if _, err := s.CreateRule(ctx, meta2, testRuleInput(t, "adv_missing", "warn", ">=1.20.0")); !errors.Is(err, ErrAdvisoryNotFound) {
		t.Fatalf("create rule missing advisory = %v", err)
	}
	meta3 := MutationMeta{Actor: "carol", RequestID: "req-3", Now: base.Add(3 * time.Second)}
	rule1, err := s.CreateRule(ctx, meta3, testRuleInput(t, adv.ID, "warn", ">=1.20.0 <1.21.0"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rule1.ID, "rule_") || len(rule1.ID) != len("rule_")+26 {
		t.Fatalf("rule id = %q", rule1.ID)
	}
	if rule1.Status != domain.RuleStatusActive || rule1.Revision != 1 || rule1.RevokedAt != nil {
		t.Fatalf("created rule wrong: %+v", rule1)
	}
	if _, err := s.UpdateRule(ctx, meta3, rule1.ID, 5, testRuleInput(t, adv.ID, "warn", ">=1.20.0")); err == nil {
		t.Fatal("expected rule revision conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current != 1 || conflict.Revoked {
			t.Fatalf("rule conflict = %#v", err)
		}
	}
	meta4 := MutationMeta{Actor: "carol", RequestID: "req-4", Now: base.Add(4 * time.Second)}
	rule1Updated, err := s.UpdateRule(ctx, meta4, rule1.ID, 1, testRuleInput(t, adv.ID, "block_install", ">=1.20.1"))
	if err != nil {
		t.Fatal(err)
	}
	if rule1Updated.Revision != 2 || rule1Updated.Action != domain.ActionBlockInstall || rule1Updated.Remediation.Message == "" {
		t.Fatalf("updated rule wrong: %+v", rule1Updated)
	}

	// Second advisory and rule for cascade revoke testing.
	adv2, err := s.CreateAdvisory(ctx, MutationMeta{Actor: "alice", RequestID: "req-5", Now: base.Add(5 * time.Second)}, testAdvisoryInput())
	if err != nil {
		t.Fatal(err)
	}
	rule2, err := s.CreateRule(ctx, MutationMeta{Actor: "alice", RequestID: "req-6", Now: base.Add(6 * time.Second)}, testRuleInput(t, adv2.ID, "block_launch", ">=1.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	rule1InAdv2, err := s.CreateRule(ctx, MutationMeta{Actor: "alice", RequestID: "req-7", Now: base.Add(7 * time.Second)}, testRuleInput(t, adv.ID, "warn", ">=1.0.0"))
	if err != nil {
		t.Fatal(err)
	}

	// Move rule1 to a missing/revoked advisory.
	if _, err := s.UpdateRule(ctx, meta4, rule1.ID, 2, testRuleInput(t, "adv_missing", "warn", ">=1.0.0")); !errors.Is(err, ErrAdvisoryNotFound) {
		t.Fatalf("move to missing advisory = %v", err)
	}

	// Revoke advisory cascades its active rules and bumps feed revision once.
	before, _ := s.Snapshot(ctx)
	revokeTime := base.Add(8 * time.Second)
	revokedAdv, err := s.RevokeAdvisory(ctx, MutationMeta{Actor: "dave", RequestID: "req-8", Now: revokeTime}, adv.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if revokedAdv.Status != domain.AdvisoryStatusRevoked || revokedAdv.Revision != 3 || revokedAdv.RevokedAt == nil || !revokedAdv.RevokedAt.Equal(revokeTime) {
		t.Fatalf("revoked advisory wrong: %+v", revokedAdv)
	}
	after, _ := s.Snapshot(ctx)
	if after.RulesRevision != before.RulesRevision+1 {
		t.Fatalf("feed revision after cascade = %d, want %d", after.RulesRevision, before.RulesRevision+1)
	}
	for _, id := range []string{rule1.ID, rule1InAdv2.ID} {
		r, err := s.GetRule(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != domain.RuleStatusRevoked || r.RevokedAt == nil || !r.RevokedAt.Equal(revokeTime) {
			t.Fatalf("cascaded rule %s wrong: %+v", id, r)
		}
		if r.Revision != 3 && r.Revision != 2 {
			t.Fatalf("cascaded rule %s revision = %d", id, r.Revision)
		}
	}
	rule2After, _ := s.GetRule(ctx, rule2.ID)
	if rule2After.Status != domain.RuleStatusActive {
		t.Fatalf("unrelated rule should stay active: %+v", rule2After)
	}
	// Revoking again conflicts as revoked.
	if _, err := s.RevokeAdvisory(ctx, meta4, adv.ID, 3); err == nil {
		t.Fatal("expected revoked conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || !conflict.Revoked || conflict.Current != 3 {
			t.Fatalf("double revoke conflict = %#v", err)
		}
	}
	// Revoked advisory cannot be edited or receive rules.
	if _, err := s.UpdateAdvisory(ctx, meta4, adv.ID, 3, testAdvisoryInput()); err == nil {
		t.Fatal("expected revoked advisory edit conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || !conflict.Revoked || conflict.Current != 3 {
			t.Fatalf("revoked edit conflict = %#v", err)
		}
	}
	if _, err := s.CreateRule(ctx, meta4, testRuleInput(t, adv.ID, "warn", ">=1.0.0")); !errors.Is(err, ErrAdvisoryRevoked) {
		t.Fatalf("create rule on revoked advisory = %v", err)
	}

	// Audit rows for the cascade.
	allAudits, _ := s.ListAuditLogs(ctx, "", "")
	cascadeCount := 0
	revokeAdvCount := 0
	for _, a := range allAudits {
		if a.EntityID == adv.ID && a.Action == AuditActionRevokeAdvisory {
			revokeAdvCount++
		}
		if a.EntityType == EntityTypeRule && a.Action == AuditActionRevokeRuleCascade {
			cascadeCount++
		}
	}
	if revokeAdvCount != 1 || cascadeCount != 2 {
		t.Fatalf("cascade audits wrong: revokeAdv=%d cascade=%d", revokeAdvCount, cascadeCount)
	}

	// Explicit rule revoke.
	if _, err := s.RevokeRule(ctx, meta4, rule2.ID, 7); err == nil {
		t.Fatal("expected rule revision conflict")
	}
	rule2Revoked, err := s.RevokeRule(ctx, MutationMeta{Actor: "erin", RequestID: "req-9", Now: base.Add(9 * time.Second)}, rule2.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if rule2Revoked.Status != domain.RuleStatusRevoked || rule2Revoked.Revision != 2 || rule2Revoked.RevokedAt == nil {
		t.Fatalf("revoked rule wrong: %+v", rule2Revoked)
	}
	if _, err := s.RevokeRule(ctx, meta4, rule2.ID, 2); err == nil {
		t.Fatal("expected already revoked conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || !conflict.Revoked || conflict.Current != 2 {
			t.Fatalf("double rule revoke conflict = %#v", err)
		}
	}
	if _, err := s.UpdateRule(ctx, meta4, rule2.ID, 2, testRuleInput(t, adv2.ID, "warn", ">=1.0.0")); err == nil {
		t.Fatal("expected revoked rule edit conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || !conflict.Revoked || conflict.Current != 2 {
			t.Fatalf("revoked rule edit conflict = %#v", err)
		}
	}

	// Lists are sorted by ID and include revoked entities.
	advisories, _ := s.ListAdvisories(ctx)
	if len(advisories) != 2 || advisories[0].ID >= advisories[1].ID {
		t.Fatalf("advisory list not sorted: %+v", advisories)
	}
	rules, _ := s.ListRules(ctx)
	if len(rules) != 3 {
		t.Fatalf("expected 3 rules, got %d", len(rules))
	}
	for i := 1; i < len(rules); i++ {
		if rules[i-1].ID >= rules[i].ID {
			t.Fatalf("rule list not sorted: %+v", rules)
		}
	}

	// Returned copies are isolated from store state.
	updated.References[0] = "mutated"
	fetched, _ := s.GetAdvisory(ctx, adv.ID)
	if fetched.References[0] == "mutated" {
		t.Fatal("store returned an aliased references slice")
	}
}

func TestMemoryStoreRulesLimitAndRevocationFreesSlot(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	s := NewMemoryStoreAt(now)
	adv, err := s.CreateAdvisory(ctx, MutationMeta{Actor: "admin", RequestID: "r", Now: now}, testAdvisoryInput())
	if err != nil {
		t.Fatal(err)
	}
	created := make([]domain.Rule, 0, domain.MaxRulesPerAdvisory)
	for i := 0; i < domain.MaxRulesPerAdvisory; i++ {
		r, err := s.CreateRule(ctx, MutationMeta{Actor: "admin", RequestID: "r", Now: now.Add(time.Duration(i+1) * time.Second)}, testRuleInput(t, adv.ID, "warn", ">=1.0.0"))
		if err != nil {
			t.Fatalf("create rule %d: %v", i, err)
		}
		created = append(created, r)
	}
	if _, err := s.CreateRule(ctx, MutationMeta{Actor: "admin", RequestID: "r", Now: now}, testRuleInput(t, adv.ID, "warn", ">=1.0.0")); !errors.Is(err, ErrRulesLimitExceeded) {
		t.Fatalf("51st rule error = %v", err)
	}
	// Revoking one active rule frees a slot.
	if _, err := s.RevokeRule(ctx, MutationMeta{Actor: "admin", RequestID: "r", Now: now}, created[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRule(ctx, MutationMeta{Actor: "admin", RequestID: "r", Now: now}, testRuleInput(t, adv.ID, "warn", ">=1.0.0")); err != nil {
		t.Fatalf("create rule after revoke should succeed: %v", err)
	}
}

func TestMemoryStoreContextCancellation(t *testing.T) {
	s := NewMemoryStoreAt(time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Snapshot(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Snapshot canceled = %v", err)
	}
	if _, err := s.CreateAdvisory(ctx, MutationMeta{}, testAdvisoryInput()); !errors.Is(err, context.Canceled) {
		t.Fatalf("CreateAdvisory canceled = %v", err)
	}
	if err := s.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ping canceled = %v", err)
	}
}
