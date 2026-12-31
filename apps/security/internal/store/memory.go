// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/id"
)

// MemoryStore is a concurrency-safe in-memory Store used for tests and local
// development when DATABASE_URL is not configured.
type MemoryStore struct {
	mu            sync.RWMutex
	advisories    map[string]domain.Advisory
	rules         map[string]domain.Rule
	audits        []domain.AuditLog
	nextAuditID   int64
	rulesRevision int64
	updatedAt     time.Time
}

// NewMemoryStore returns an empty memory store initialized at the current
// time.
func NewMemoryStore() *MemoryStore {
	return NewMemoryStoreAt(time.Now())
}

// NewMemoryStoreAt returns an empty memory store whose initial feed revision
// is 0 and whose initial feed issued_at is now (truncated to seconds).
func NewMemoryStoreAt(now time.Time) *MemoryStore {
	return &MemoryStore{
		advisories:  map[string]domain.Advisory{},
		rules:       map[string]domain.Rule{},
		audits:      []domain.AuditLog{},
		nextAuditID: 1,
		updatedAt:   normalizeNow(now),
	}
}

func (s *MemoryStore) Ping(ctx context.Context) error {
	return ctx.Err()
}

func (s *MemoryStore) Close() {}

func (s *MemoryStore) appendAuditLocked(entry domain.AuditLog) {
	entry.ID = s.nextAuditID
	s.nextAuditID++
	s.audits = append(s.audits, cloneAudit(entry))
}

func (s *MemoryStore) bumpFeedLocked(now time.Time) {
	s.rulesRevision++
	s.updatedAt = now
}

func (s *MemoryStore) activeRuleCountLocked(advisoryID, excludeRuleID string) int {
	count := 0
	for ruleID, r := range s.rules {
		if r.AdvisoryID == advisoryID && r.Status == domain.RuleStatusActive && ruleID != excludeRuleID {
			count++
		}
	}
	return count
}

func (s *MemoryStore) Snapshot(ctx context.Context) (FeedSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return FeedSnapshot{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	advisories := make([]domain.Advisory, 0, len(s.advisories))
	for _, a := range s.advisories {
		advisories = append(advisories, cloneAdvisory(a))
	}
	sort.Slice(advisories, func(i, j int) bool { return advisories[i].ID < advisories[j].ID })
	rules := make([]domain.Rule, 0, len(s.rules))
	for _, r := range s.rules {
		rules = append(rules, cloneRule(r))
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	return FeedSnapshot{
		RulesRevision: s.rulesRevision,
		UpdatedAt:     s.updatedAt,
		Advisories:    advisories,
		Rules:         rules,
	}, nil
}

func (s *MemoryStore) ListAdvisories(ctx context.Context) ([]domain.Advisory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Advisory, 0, len(s.advisories))
	for _, a := range s.advisories {
		out = append(out, cloneAdvisory(a))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *MemoryStore) GetAdvisory(ctx context.Context, advisoryID string) (domain.Advisory, error) {
	if err := ctx.Err(); err != nil {
		return domain.Advisory{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.advisories[advisoryID]
	if !ok {
		return domain.Advisory{}, ErrAdvisoryNotFound
	}
	return cloneAdvisory(a), nil
}

func (s *MemoryStore) CreateAdvisory(ctx context.Context, meta MutationMeta, input domain.AdvisoryInput) (domain.Advisory, error) {
	if err := ctx.Err(); err != nil {
		return domain.Advisory{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta = normalizeMeta(meta)
	now := meta.Now
	newID, err := id.New("adv_", now)
	if err != nil {
		return domain.Advisory{}, err
	}
	refs := make([]string, len(input.References))
	copy(refs, input.References)
	a := domain.Advisory{
		ID:          newID,
		Title:       input.Title,
		Summary:     input.Summary,
		Severity:    input.Severity,
		Impact:      input.Impact,
		Remediation: input.Remediation,
		References:  refs,
		Status:      domain.AdvisoryStatusActive,
		PublishedAt: now,
		Revision:    1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	audit, err := newAuditEntry(meta, AuditActionCreateAdvisory, EntityTypeAdvisory, a.ID, nil, a)
	if err != nil {
		return domain.Advisory{}, err
	}
	s.advisories[a.ID] = cloneAdvisory(a)
	s.appendAuditLocked(audit)
	s.bumpFeedLocked(now)
	return cloneAdvisory(a), nil
}

func (s *MemoryStore) UpdateAdvisory(ctx context.Context, meta MutationMeta, advisoryID string, expectedRevision int, input domain.AdvisoryInput) (domain.Advisory, error) {
	if err := ctx.Err(); err != nil {
		return domain.Advisory{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.advisories[advisoryID]
	if !ok {
		return domain.Advisory{}, ErrAdvisoryNotFound
	}
	if current.Revision != expectedRevision || current.Status == domain.AdvisoryStatusRevoked {
		return domain.Advisory{}, &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.AdvisoryStatusRevoked}
	}
	meta = normalizeMeta(meta)
	now := meta.Now
	refs := make([]string, len(input.References))
	copy(refs, input.References)
	revisedAt := now
	updated := current
	updated.Title = input.Title
	updated.Summary = input.Summary
	updated.Severity = input.Severity
	updated.Impact = input.Impact
	updated.Remediation = input.Remediation
	updated.References = refs
	updated.Status = domain.AdvisoryStatusRevised
	updated.RevisedAt = &revisedAt
	updated.UpdatedAt = now
	updated.Revision = current.Revision + 1
	audit, err := newAuditEntry(meta, AuditActionUpdateAdvisory, EntityTypeAdvisory, updated.ID, cloneAdvisory(current), updated)
	if err != nil {
		return domain.Advisory{}, err
	}
	s.advisories[updated.ID] = cloneAdvisory(updated)
	s.appendAuditLocked(audit)
	s.bumpFeedLocked(now)
	return cloneAdvisory(updated), nil
}

func (s *MemoryStore) RevokeAdvisory(ctx context.Context, meta MutationMeta, advisoryID string, expectedRevision int) (domain.Advisory, error) {
	if err := ctx.Err(); err != nil {
		return domain.Advisory{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.advisories[advisoryID]
	if !ok {
		return domain.Advisory{}, ErrAdvisoryNotFound
	}
	if current.Revision != expectedRevision || current.Status == domain.AdvisoryStatusRevoked {
		return domain.Advisory{}, &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.AdvisoryStatusRevoked}
	}
	meta = normalizeMeta(meta)
	now := meta.Now
	revokedAt := now
	updated := current
	updated.Status = domain.AdvisoryStatusRevoked
	updated.RevokedAt = &revokedAt
	updated.UpdatedAt = now
	updated.Revision = current.Revision + 1

	// Collect the active rules of this advisory in deterministic ID order.
	activeIDs := make([]string, 0)
	for _, r := range s.rules {
		if r.AdvisoryID == advisoryID && r.Status == domain.RuleStatusActive {
			activeIDs = append(activeIDs, r.ID)
		}
	}
	sort.Strings(activeIDs)
	cascadedAudits := make([]domain.AuditLog, 0, len(activeIDs))
	cascaded := make([]domain.Rule, 0, len(activeIDs))
	for _, ruleID := range activeIDs {
		before := s.rules[ruleID]
		after := before
		after.Status = domain.RuleStatusRevoked
		after.RevokedAt = &revokedAt
		after.UpdatedAt = now
		after.Revision = before.Revision + 1
		audit, err := newAuditEntry(meta, AuditActionRevokeRuleCascade, EntityTypeRule, after.ID, cloneRule(before), cloneRule(after))
		if err != nil {
			return domain.Advisory{}, err
		}
		cascaded = append(cascaded, after)
		cascadedAudits = append(cascadedAudits, audit)
	}
	advisoryAudit, err := newAuditEntry(meta, AuditActionRevokeAdvisory, EntityTypeAdvisory, updated.ID, cloneAdvisory(current), updated)
	if err != nil {
		return domain.Advisory{}, err
	}
	s.advisories[updated.ID] = cloneAdvisory(updated)
	for i, after := range cascaded {
		s.rules[after.ID] = cloneRule(after)
		s.appendAuditLocked(cascadedAudits[i])
	}
	s.appendAuditLocked(advisoryAudit)
	s.bumpFeedLocked(now)
	return cloneAdvisory(updated), nil
}

func (s *MemoryStore) ListRules(ctx context.Context) ([]domain.Rule, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Rule, 0, len(s.rules))
	for _, r := range s.rules {
		out = append(out, cloneRule(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *MemoryStore) GetRule(ctx context.Context, ruleID string) (domain.Rule, error) {
	if err := ctx.Err(); err != nil {
		return domain.Rule{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.rules[ruleID]
	if !ok {
		return domain.Rule{}, ErrRuleNotFound
	}
	return cloneRule(r), nil
}

func (s *MemoryStore) CreateRule(ctx context.Context, meta MutationMeta, input domain.RuleInput) (domain.Rule, error) {
	if err := ctx.Err(); err != nil {
		return domain.Rule{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	advisory, ok := s.advisories[input.AdvisoryID]
	if !ok {
		return domain.Rule{}, ErrAdvisoryNotFound
	}
	if advisory.Status == domain.AdvisoryStatusRevoked {
		return domain.Rule{}, ErrAdvisoryRevoked
	}
	if s.activeRuleCountLocked(input.AdvisoryID, "") >= domain.MaxRulesPerAdvisory {
		return domain.Rule{}, ErrRulesLimitExceeded
	}
	meta = normalizeMeta(meta)
	now := meta.Now
	newID, err := id.New("rule_", now)
	if err != nil {
		return domain.Rule{}, err
	}
	r := domain.Rule{
		ID:          newID,
		AdvisoryID:  input.AdvisoryID,
		Action:      input.Action,
		Match:       input.Match,
		Remediation: cloneRemediation(input.Remediation),
		Status:      domain.RuleStatusActive,
		Revision:    1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	audit, err := newAuditEntry(meta, AuditActionCreateRule, EntityTypeRule, r.ID, nil, cloneRule(r))
	if err != nil {
		return domain.Rule{}, err
	}
	s.rules[r.ID] = cloneRule(r)
	s.appendAuditLocked(audit)
	s.bumpFeedLocked(now)
	return cloneRule(r), nil
}

func (s *MemoryStore) UpdateRule(ctx context.Context, meta MutationMeta, ruleID string, expectedRevision int, input domain.RuleInput) (domain.Rule, error) {
	if err := ctx.Err(); err != nil {
		return domain.Rule{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.rules[ruleID]
	if !ok {
		return domain.Rule{}, ErrRuleNotFound
	}
	if current.Revision != expectedRevision || current.Status == domain.RuleStatusRevoked {
		return domain.Rule{}, &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.RuleStatusRevoked}
	}
	advisory, ok := s.advisories[input.AdvisoryID]
	if !ok {
		return domain.Rule{}, ErrAdvisoryNotFound
	}
	if advisory.Status == domain.AdvisoryStatusRevoked {
		return domain.Rule{}, ErrAdvisoryRevoked
	}
	if input.AdvisoryID != current.AdvisoryID && s.activeRuleCountLocked(input.AdvisoryID, ruleID) >= domain.MaxRulesPerAdvisory {
		return domain.Rule{}, ErrRulesLimitExceeded
	}
	meta = normalizeMeta(meta)
	now := meta.Now
	updated := current
	updated.AdvisoryID = input.AdvisoryID
	updated.Action = input.Action
	updated.Match = input.Match
	updated.Remediation = cloneRemediation(input.Remediation)
	updated.UpdatedAt = now
	updated.Revision = current.Revision + 1
	audit, err := newAuditEntry(meta, AuditActionUpdateRule, EntityTypeRule, updated.ID, cloneRule(current), cloneRule(updated))
	if err != nil {
		return domain.Rule{}, err
	}
	s.rules[updated.ID] = cloneRule(updated)
	s.appendAuditLocked(audit)
	s.bumpFeedLocked(now)
	return cloneRule(updated), nil
}

func (s *MemoryStore) RevokeRule(ctx context.Context, meta MutationMeta, ruleID string, expectedRevision int) (domain.Rule, error) {
	if err := ctx.Err(); err != nil {
		return domain.Rule{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.rules[ruleID]
	if !ok {
		return domain.Rule{}, ErrRuleNotFound
	}
	if current.Revision != expectedRevision || current.Status == domain.RuleStatusRevoked {
		return domain.Rule{}, &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.RuleStatusRevoked}
	}
	meta = normalizeMeta(meta)
	now := meta.Now
	revokedAt := now
	updated := current
	updated.Status = domain.RuleStatusRevoked
	updated.RevokedAt = &revokedAt
	updated.UpdatedAt = now
	updated.Revision = current.Revision + 1
	audit, err := newAuditEntry(meta, AuditActionRevokeRule, EntityTypeRule, updated.ID, cloneRule(current), cloneRule(updated))
	if err != nil {
		return domain.Rule{}, err
	}
	s.rules[updated.ID] = cloneRule(updated)
	s.appendAuditLocked(audit)
	s.bumpFeedLocked(now)
	return cloneRule(updated), nil
}

func (s *MemoryStore) ListAuditLogs(ctx context.Context, entityType, entityID string) ([]domain.AuditLog, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.AuditLog, 0, len(s.audits))
	for _, a := range s.audits {
		if entityType != "" && a.EntityType != entityType {
			continue
		}
		if entityID != "" && a.EntityID != entityID {
			continue
		}
		out = append(out, cloneAudit(a))
	}
	return out, nil
}
