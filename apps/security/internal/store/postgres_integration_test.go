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

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
)

// TestPostgresStoreIntegration exercises the PostgreSQL store when
// TEST_DATABASE_URL is set. It is skipped otherwise so unit test runs never
// require a database.
func TestPostgresStoreIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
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
	initial, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	meta := MutationMeta{Actor: "integration", RequestID: "it-create-adv", Now: now}
	adv, err := s.CreateAdvisory(ctx, meta, testAdvisoryInput())
	if err != nil {
		t.Fatalf("create advisory: %v", err)
	}
	if !strings.HasPrefix(adv.ID, "adv_") || len(adv.ID) != len("adv_")+26 {
		t.Fatalf("advisory id = %q", adv.ID)
	}
	if adv.Status != domain.AdvisoryStatusActive || adv.Revision != 1 {
		t.Fatalf("created advisory = %+v", adv)
	}
	if _, err := s.GetAdvisory(ctx, "adv_missing_integration"); !errors.Is(err, ErrAdvisoryNotFound) {
		t.Fatalf("GetAdvisory missing = %v", err)
	}
	if _, err := s.GetRule(ctx, "rule_missing_integration"); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("GetRule missing = %v", err)
	}
	afterCreate, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterCreate.RulesRevision <= initial.RulesRevision {
		t.Fatalf("feed revision did not increase: before=%d after=%d", initial.RulesRevision, afterCreate.RulesRevision)
	}
	if !afterCreate.UpdatedAt.Equal(now) {
		t.Fatalf("updated_at = %v, want %v", afterCreate.UpdatedAt, now)
	}

	// Update advisory and conflict handling.
	if _, err := s.UpdateAdvisory(ctx, meta, adv.ID, 9, testAdvisoryInput()); err == nil {
		t.Fatal("expected revision conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current != 1 || conflict.Revoked {
			t.Fatalf("update conflict = %#v", err)
		}
	}
	revisedInput := testAdvisoryInput()
	revisedInput.Title = "Integration revised title"
	revisedInput.References = []string{"https://example.com/a", "https://example.com/b"}
	revised, err := s.UpdateAdvisory(ctx, MutationMeta{Actor: "integration", RequestID: "it-update-adv", Now: now.Add(time.Second)}, adv.ID, 1, revisedInput)
	if err != nil {
		t.Fatalf("update advisory: %v", err)
	}
	if revised.Status != domain.AdvisoryStatusRevised || revised.Revision != 2 || revised.RevisedAt == nil || len(revised.References) != 2 {
		t.Fatalf("revised advisory = %+v", revised)
	}

	// Rules: missing advisory, create, conflict, update.
	if _, err := s.CreateRule(ctx, meta, testRuleInput(t, "adv_missing_integration", "warn", ">=1.0.0")); !errors.Is(err, ErrAdvisoryNotFound) {
		t.Fatalf("create rule missing advisory = %v", err)
	}
	rule1, err := s.CreateRule(ctx, MutationMeta{Actor: "integration", RequestID: "it-create-rule", Now: now.Add(2 * time.Second)}, testRuleInput(t, adv.ID, "warn", ">=1.20.0 <1.21.0"))
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	if rule1.Status != domain.RuleStatusActive || rule1.Revision != 1 || rule1.Match.Eval(rule.Inventory{Minecraft: "1.20.1"}) == false {
		t.Fatalf("created rule = %+v", rule1)
	}
	if _, err := s.UpdateRule(ctx, meta, rule1.ID, 4, testRuleInput(t, adv.ID, "warn", ">=1.0.0")); err == nil {
		t.Fatal("expected rule revision conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current != 1 {
			t.Fatalf("rule update conflict = %#v", err)
		}
	}
	rule1Updated, err := s.UpdateRule(ctx, MutationMeta{Actor: "integration", RequestID: "it-update-rule", Now: now.Add(3 * time.Second)}, rule1.ID, 1, testRuleInput(t, adv.ID, "block_install", ">=1.20.1"))
	if err != nil {
		t.Fatalf("update rule: %v", err)
	}
	if rule1Updated.Revision != 2 || rule1Updated.Action != domain.ActionBlockInstall || !rule1Updated.Match.Eval(rule.Inventory{Minecraft: "1.20.1"}) {
		t.Fatalf("updated rule = %+v", rule1Updated)
	}

	// Second advisory with a second rule, then cascade revoke the first.
	adv2, err := s.CreateAdvisory(ctx, MutationMeta{Actor: "integration", RequestID: "it-create-adv2", Now: now.Add(4 * time.Second)}, testAdvisoryInput())
	if err != nil {
		t.Fatal(err)
	}
	rule2, err := s.CreateRule(ctx, MutationMeta{Actor: "integration", RequestID: "it-create-rule2", Now: now.Add(5 * time.Second)}, testRuleInput(t, adv2.ID, "block_launch", ">=1.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := s.RevokeAdvisory(ctx, MutationMeta{Actor: "integration", RequestID: "it-revoke-adv", Now: now.Add(6 * time.Second)}, adv.ID, 2)
	if err != nil {
		t.Fatalf("revoke advisory: %v", err)
	}
	if revoked.Status != domain.AdvisoryStatusRevoked || revoked.Revision != 3 || revoked.RevokedAt == nil {
		t.Fatalf("revoked advisory = %+v", revoked)
	}
	cascaded, err := s.GetRule(ctx, rule1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cascaded.Status != domain.RuleStatusRevoked || cascaded.Revision != 3 || cascaded.RevokedAt == nil {
		t.Fatalf("cascaded rule = %+v", cascaded)
	}
	rule2Fetched, err := s.GetRule(ctx, rule2.ID)
	if err != nil || rule2Fetched.Status != domain.RuleStatusActive {
		t.Fatalf("rule2 = %+v err=%v", rule2Fetched, err)
	}
	if _, err := s.RevokeAdvisory(ctx, meta, adv.ID, 3); err == nil {
		t.Fatal("expected already revoked conflict")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || !conflict.Revoked || conflict.Current != 3 {
			t.Fatalf("double revoke conflict = %#v", err)
		}
	}
	if _, err := s.UpdateAdvisory(ctx, meta, adv.ID, 3, revisedInput); err == nil {
		t.Fatal("expected revoked edit conflict")
	}
	if _, err := s.CreateRule(ctx, meta, testRuleInput(t, adv.ID, "warn", ">=1.0.0")); !errors.Is(err, ErrAdvisoryRevoked) {
		t.Fatalf("create rule on revoked advisory = %v", err)
	}

	// Explicit rule revoke.
	rule2Revoked, err := s.RevokeRule(ctx, MutationMeta{Actor: "integration", RequestID: "it-revoke-rule", Now: now.Add(7 * time.Second)}, rule2.ID, 1)
	if err != nil {
		t.Fatalf("revoke rule: %v", err)
	}
	if rule2Revoked.Status != domain.RuleStatusRevoked || rule2Revoked.Revision != 2 {
		t.Fatalf("revoked rule = %+v", rule2Revoked)
	}

	// Audit trail.
	advAudits, err := s.ListAuditLogs(ctx, EntityTypeAdvisory, adv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(advAudits) < 3 {
		t.Fatalf("expected create/update/revoke audits, got %d", len(advAudits))
	}
	for _, a := range advAudits {
		if a.Actor != "integration" || a.RequestID == "" || a.Before == nil && a.Action != AuditActionCreateAdvisory || len(a.After) == 0 {
			t.Fatalf("audit row incomplete: %+v", a)
		}
	}
	ruleAudits, err := s.ListAuditLogs(ctx, EntityTypeRule, rule1.ID)
	if err != nil || len(ruleAudits) < 3 {
		t.Fatalf("rule audits = %d err=%v", len(ruleAudits), err)
	}

	// Snapshot contains both advisories and all rules, sorted by id.
	finalSnap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if finalSnap.RulesRevision <= afterCreate.RulesRevision {
		t.Fatalf("feed revision not monotonic: %d -> %d", afterCreate.RulesRevision, finalSnap.RulesRevision)
	}
	advisories, err := s.ListAdvisories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(advisories); i++ {
		if advisories[i-1].ID > advisories[i].ID {
			t.Fatalf("advisories not sorted")
		}
	}
	rules, err := s.ListRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(rules); i++ {
		if rules[i-1].ID > rules[i].ID {
			t.Fatalf("rules not sorted")
		}
	}
}
