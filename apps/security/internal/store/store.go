// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store contains the persistence interfaces and implementations for
// the security service: an in-memory store for tests and development and a
// PostgreSQL store using pgx with embedded goose migrations.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
)

// Store sentinel errors.
var (
	ErrAdvisoryNotFound   = errors.New("advisory not found")
	ErrRuleNotFound       = errors.New("rule not found")
	ErrAdvisoryRevoked    = errors.New("advisory revoked")
	ErrRulesLimitExceeded = errors.New("rules per advisory limit exceeded")
)

// Audit action names recorded in audit_logs.
const (
	AuditActionCreateAdvisory    = "create_advisory"
	AuditActionUpdateAdvisory    = "update_advisory"
	AuditActionRevokeAdvisory    = "revoke_advisory"
	AuditActionCreateRule        = "create_rule"
	AuditActionUpdateRule        = "update_rule"
	AuditActionRevokeRule        = "revoke_rule"
	AuditActionRevokeRuleCascade = "revoke_rule_cascade"
)

// Audit entity types.
const (
	EntityTypeAdvisory = "advisory"
	EntityTypeRule     = "rule"
)

// RevisionConflict reports an optimistic concurrency conflict. Revoked is
// true when the current resource is already revoked and therefore cannot be
// modified, in which case Current still carries the current revision.
type RevisionConflict struct {
	Current int
	Revoked bool
}

// Error implements the error interface.
func (e *RevisionConflict) Error() string {
	if e.Revoked {
		return fmt.Sprintf("resource is revoked at revision %d", e.Current)
	}
	return fmt.Sprintf("revision conflict: current revision is %d", e.Current)
}

// FeedSnapshot is a consistent snapshot of the public feed content.
type FeedSnapshot struct {
	RulesRevision int64
	UpdatedAt     time.Time
	Advisories    []domain.Advisory
	Rules         []domain.Rule
}

// MutationMeta carries the audit metadata and timestamp of a mutation.
type MutationMeta struct {
	Actor     string
	RequestID string
	Now       time.Time
}

// Store is the persistence interface implemented by MemoryStore and
// PostgresStore. Both implementations expose identical semantics: every
// advisory or rule mutation bumps the monotonic rules_revision exactly once
// and writes audit rows with before/after snapshots atomically.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	Snapshot(ctx context.Context) (FeedSnapshot, error)

	ListAdvisories(ctx context.Context) ([]domain.Advisory, error)
	GetAdvisory(ctx context.Context, id string) (domain.Advisory, error)
	CreateAdvisory(ctx context.Context, meta MutationMeta, input domain.AdvisoryInput) (domain.Advisory, error)
	UpdateAdvisory(ctx context.Context, meta MutationMeta, id string, expectedRevision int, input domain.AdvisoryInput) (domain.Advisory, error)
	RevokeAdvisory(ctx context.Context, meta MutationMeta, id string, expectedRevision int) (domain.Advisory, error)

	ListRules(ctx context.Context) ([]domain.Rule, error)
	GetRule(ctx context.Context, id string) (domain.Rule, error)
	CreateRule(ctx context.Context, meta MutationMeta, input domain.RuleInput) (domain.Rule, error)
	UpdateRule(ctx context.Context, meta MutationMeta, id string, expectedRevision int, input domain.RuleInput) (domain.Rule, error)
	RevokeRule(ctx context.Context, meta MutationMeta, id string, expectedRevision int) (domain.Rule, error)

	ListAuditLogs(ctx context.Context, entityType, entityID string) ([]domain.AuditLog, error)
}
