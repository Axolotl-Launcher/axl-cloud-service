// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/id"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore is the pgx-backed Store implementation. It stores all data
// in the security schema.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore connects to PostgreSQL using dsn. The caller is expected
// to run Migrate before serving traffic.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	if dsn == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *PostgresStore) Close() {
	s.pool.Close()
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const advisoryColumns = `id, title, summary, severity, impact, remediation, reference_urls::text, status,
	published_at, revised_at, revoked_at, revision, created_at, updated_at`

func scanAdvisory(row pgx.Row) (domain.Advisory, error) {
	var (
		a                domain.Advisory
		severity, status string
		referencesJSON   string
	)
	if err := row.Scan(
		&a.ID, &a.Title, &a.Summary, &severity, &a.Impact, &a.Remediation, &referencesJSON, &status,
		&a.PublishedAt, &a.RevisedAt, &a.RevokedAt, &a.Revision, &a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return domain.Advisory{}, err
	}
	a.Severity = domain.AdvisorySeverity(severity)
	a.Status = domain.AdvisoryStatus(status)
	refs := []string{}
	if referencesJSON != "" {
		if err := json.Unmarshal([]byte(referencesJSON), &refs); err != nil {
			return domain.Advisory{}, fmt.Errorf("decode advisory references: %w", err)
		}
	}
	a.References = refs
	a.PublishedAt = a.PublishedAt.UTC().Truncate(time.Second)
	a.RevisedAt = normalizeTimePtr(a.RevisedAt)
	a.RevokedAt = normalizeTimePtr(a.RevokedAt)
	a.CreatedAt = a.CreatedAt.UTC().Truncate(time.Second)
	a.UpdatedAt = a.UpdatedAt.UTC().Truncate(time.Second)
	return a, nil
}

const ruleColumns = `id, advisory_id, action, "match"::text, remediation::text, status, revision,
	created_at, updated_at, revoked_at`

func scanRule(row pgx.Row) (domain.Rule, error) {
	var (
		r                                          domain.Rule
		action, matchJSON, remediationJSON, status string
	)
	if err := row.Scan(
		&r.ID, &r.AdvisoryID, &action, &matchJSON, &remediationJSON, &status, &r.Revision,
		&r.CreatedAt, &r.UpdatedAt, &r.RevokedAt,
	); err != nil {
		return domain.Rule{}, err
	}
	r.Action = domain.Action(action)
	r.Status = domain.RuleStatus(status)
	if err := json.Unmarshal([]byte(matchJSON), &r.Match); err != nil {
		return domain.Rule{}, fmt.Errorf("decode rule match: %w", err)
	}
	if err := json.Unmarshal([]byte(remediationJSON), &r.Remediation); err != nil {
		return domain.Rule{}, fmt.Errorf("decode rule remediation: %w", err)
	}
	r.CreatedAt = r.CreatedAt.UTC().Truncate(time.Second)
	r.UpdatedAt = r.UpdatedAt.UTC().Truncate(time.Second)
	r.RevokedAt = normalizeTimePtr(r.RevokedAt)
	return r, nil
}

func queryAdvisories(ctx context.Context, q queryer) ([]domain.Advisory, error) {
	rows, err := q.Query(ctx, `SELECT `+advisoryColumns+` FROM security.advisories ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Advisory{}
	for rows.Next() {
		a, err := scanAdvisory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func queryRules(ctx context.Context, q queryer) ([]domain.Rule, error) {
	rows, err := q.Query(ctx, `SELECT `+ruleColumns+` FROM security.rules ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func jsonbParam(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

func requiredJSON(raw []byte, fallback string) string {
	if len(raw) == 0 {
		return fallback
	}
	return string(raw)
}

func (s *PostgresStore) withTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func lockFeed(ctx context.Context, tx pgx.Tx) error {
	var rev int64
	err := tx.QueryRow(ctx, `SELECT rules_revision FROM security.feed_meta WHERE id = 1 FOR UPDATE`).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("security.feed_meta is not initialized; run migrations")
	}
	return err
}

func bumpFeed(ctx context.Context, tx pgx.Tx, now time.Time) error {
	_, err := tx.Exec(ctx,
		`UPDATE security.feed_meta SET rules_revision = rules_revision + 1, updated_at = $1 WHERE id = 1`,
		now)
	return err
}

func insertAudit(ctx context.Context, tx pgx.Tx, meta MutationMeta, action, entityType, entityID string, before, after any) error {
	entry, err := newAuditEntry(meta, action, entityType, entityID, before, after)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO security.audit_logs
		(actor, action, entity_type, entity_id, before, after, request_id, created_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, $8)`,
		entry.Actor, entry.Action, entry.EntityType, entry.EntityID,
		jsonbParam(entry.Before), jsonbParam(entry.After), entry.RequestID, entry.CreatedAt)
	return err
}

func (s *PostgresStore) Snapshot(ctx context.Context) (FeedSnapshot, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return FeedSnapshot{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var (
		rev       int64
		updatedAt time.Time
	)
	if err := tx.QueryRow(ctx, `SELECT rules_revision, updated_at FROM security.feed_meta WHERE id = 1`).Scan(&rev, &updatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return FeedSnapshot{}, fmt.Errorf("security.feed_meta is not initialized; run migrations")
		}
		return FeedSnapshot{}, err
	}
	advisories, err := queryAdvisories(ctx, tx)
	if err != nil {
		return FeedSnapshot{}, err
	}
	rules, err := queryRules(ctx, tx)
	if err != nil {
		return FeedSnapshot{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return FeedSnapshot{}, err
	}
	return FeedSnapshot{
		RulesRevision: rev,
		UpdatedAt:     updatedAt.UTC().Truncate(time.Second),
		Advisories:    advisories,
		Rules:         rules,
	}, nil
}

func (s *PostgresStore) ListAdvisories(ctx context.Context) ([]domain.Advisory, error) {
	return queryAdvisories(ctx, s.pool)
}

func (s *PostgresStore) GetAdvisory(ctx context.Context, advisoryID string) (domain.Advisory, error) {
	a, err := scanAdvisory(s.pool.QueryRow(ctx, `SELECT `+advisoryColumns+` FROM security.advisories WHERE id = $1`, advisoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Advisory{}, ErrAdvisoryNotFound
	}
	if err != nil {
		return domain.Advisory{}, err
	}
	return a, nil
}

func (s *PostgresStore) CreateAdvisory(ctx context.Context, meta MutationMeta, input domain.AdvisoryInput) (domain.Advisory, error) {
	var created domain.Advisory
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		meta = normalizeMeta(meta)
		now := meta.Now
		newID, err := id.New("adv_", now)
		if err != nil {
			return err
		}
		refs := input.References
		if refs == nil {
			refs = []string{}
		}
		refsJSON, err := json.Marshal(refs)
		if err != nil {
			return err
		}
		a := domain.Advisory{
			ID:          newID,
			Title:       input.Title,
			Summary:     input.Summary,
			Severity:    input.Severity,
			Impact:      input.Impact,
			Remediation: input.Remediation,
			References:  append([]string{}, refs...),
			Status:      domain.AdvisoryStatusActive,
			PublishedAt: now,
			Revision:    1,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		_, err = tx.Exec(ctx, `INSERT INTO security.advisories
			(id, title, summary, severity, impact, remediation, reference_urls, status, published_at, revised_at, revoked_at, revision, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11, $12, $13, $14)`,
			a.ID, a.Title, a.Summary, string(a.Severity), a.Impact, a.Remediation, string(refsJSON), string(a.Status),
			a.PublishedAt, a.RevisedAt, a.RevokedAt, a.Revision, a.CreatedAt, a.UpdatedAt)
		if err != nil {
			return err
		}
		if err := insertAudit(ctx, tx, meta, AuditActionCreateAdvisory, EntityTypeAdvisory, a.ID, nil, a); err != nil {
			return err
		}
		if err := bumpFeed(ctx, tx, now); err != nil {
			return err
		}
		created = a
		return nil
	})
	if err != nil {
		return domain.Advisory{}, err
	}
	return created, nil
}

func (s *PostgresStore) UpdateAdvisory(ctx context.Context, meta MutationMeta, advisoryID string, expectedRevision int, input domain.AdvisoryInput) (domain.Advisory, error) {
	var updated domain.Advisory
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		current, err := scanAdvisory(tx.QueryRow(ctx, `SELECT `+advisoryColumns+` FROM security.advisories WHERE id = $1 FOR UPDATE`, advisoryID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAdvisoryNotFound
		}
		if err != nil {
			return err
		}
		if current.Revision != expectedRevision || current.Status == domain.AdvisoryStatusRevoked {
			return &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.AdvisoryStatusRevoked}
		}
		meta = normalizeMeta(meta)
		now := meta.Now
		refs := input.References
		if refs == nil {
			refs = []string{}
		}
		refsJSON, err := json.Marshal(refs)
		if err != nil {
			return err
		}
		revisedAt := now
		updated = current
		updated.Title = input.Title
		updated.Summary = input.Summary
		updated.Severity = input.Severity
		updated.Impact = input.Impact
		updated.Remediation = input.Remediation
		updated.References = append([]string{}, refs...)
		updated.Status = domain.AdvisoryStatusRevised
		updated.RevisedAt = &revisedAt
		updated.UpdatedAt = now
		updated.Revision = current.Revision + 1
		_, err = tx.Exec(ctx, `UPDATE security.advisories SET
			title = $2, summary = $3, severity = $4, impact = $5, remediation = $6, reference_urls = $7::jsonb,
			status = $8, revised_at = $9, updated_at = $10, revision = $11
			WHERE id = $1`,
			updated.ID, updated.Title, updated.Summary, string(updated.Severity), updated.Impact, updated.Remediation,
			string(refsJSON), string(updated.Status), now, updated.UpdatedAt, updated.Revision)
		if err != nil {
			return err
		}
		if err := insertAudit(ctx, tx, meta, AuditActionUpdateAdvisory, EntityTypeAdvisory, updated.ID, current, updated); err != nil {
			return err
		}
		return bumpFeed(ctx, tx, now)
	})
	if err != nil {
		return domain.Advisory{}, err
	}
	return updated, nil
}

func (s *PostgresStore) RevokeAdvisory(ctx context.Context, meta MutationMeta, advisoryID string, expectedRevision int) (domain.Advisory, error) {
	var updated domain.Advisory
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		current, err := scanAdvisory(tx.QueryRow(ctx, `SELECT `+advisoryColumns+` FROM security.advisories WHERE id = $1 FOR UPDATE`, advisoryID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAdvisoryNotFound
		}
		if err != nil {
			return err
		}
		if current.Revision != expectedRevision || current.Status == domain.AdvisoryStatusRevoked {
			return &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.AdvisoryStatusRevoked}
		}
		meta = normalizeMeta(meta)
		now := meta.Now
		revokedAt := now
		updated = current
		updated.Status = domain.AdvisoryStatusRevoked
		updated.RevokedAt = &revokedAt
		updated.UpdatedAt = now
		updated.Revision = current.Revision + 1
		_, err = tx.Exec(ctx, `UPDATE security.advisories SET status = 'revoked', revoked_at = $2, updated_at = $2, revision = $3 WHERE id = $1`,
			updated.ID, now, updated.Revision)
		if err != nil {
			return err
		}

		rows, err := tx.Query(ctx, `SELECT `+ruleColumns+` FROM security.rules WHERE advisory_id = $1 AND status = 'active' ORDER BY id ASC FOR UPDATE`, advisoryID)
		if err != nil {
			return err
		}
		activeRules := []domain.Rule{}
		for rows.Next() {
			r, err := scanRule(rows)
			if err != nil {
				rows.Close()
				return err
			}
			activeRules = append(activeRules, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		for _, before := range activeRules {
			after := before
			after.Status = domain.RuleStatusRevoked
			after.RevokedAt = &revokedAt
			after.UpdatedAt = now
			after.Revision = before.Revision + 1
			if _, err := tx.Exec(ctx, `UPDATE security.rules SET status = 'revoked', revoked_at = $2, updated_at = $2, revision = $3 WHERE id = $1`,
				after.ID, now, after.Revision); err != nil {
				return err
			}
			if err := insertAudit(ctx, tx, meta, AuditActionRevokeRuleCascade, EntityTypeRule, after.ID, before, after); err != nil {
				return err
			}
		}
		if err := insertAudit(ctx, tx, meta, AuditActionRevokeAdvisory, EntityTypeAdvisory, updated.ID, current, updated); err != nil {
			return err
		}
		return bumpFeed(ctx, tx, now)
	})
	if err != nil {
		return domain.Advisory{}, err
	}
	return updated, nil
}

func (s *PostgresStore) ListRules(ctx context.Context) ([]domain.Rule, error) {
	return queryRules(ctx, s.pool)
}

func (s *PostgresStore) GetRule(ctx context.Context, ruleID string) (domain.Rule, error) {
	r, err := scanRule(s.pool.QueryRow(ctx, `SELECT `+ruleColumns+` FROM security.rules WHERE id = $1`, ruleID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Rule{}, ErrRuleNotFound
	}
	if err != nil {
		return domain.Rule{}, err
	}
	return r, nil
}

func (s *PostgresStore) countActiveRules(ctx context.Context, tx pgx.Tx, advisoryID, excludeRuleID string) (int, error) {
	var count int
	err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM security.rules WHERE advisory_id = $1 AND status = 'active' AND id <> $2`,
		advisoryID, excludeRuleID).Scan(&count)
	return count, err
}

func (s *PostgresStore) CreateRule(ctx context.Context, meta MutationMeta, input domain.RuleInput) (domain.Rule, error) {
	var created domain.Rule
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		advisory, err := scanAdvisory(tx.QueryRow(ctx, `SELECT `+advisoryColumns+` FROM security.advisories WHERE id = $1 FOR UPDATE`, input.AdvisoryID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAdvisoryNotFound
		}
		if err != nil {
			return err
		}
		if advisory.Status == domain.AdvisoryStatusRevoked {
			return ErrAdvisoryRevoked
		}
		count, err := s.countActiveRules(ctx, tx, input.AdvisoryID, "")
		if err != nil {
			return err
		}
		if count >= domain.MaxRulesPerAdvisory {
			return ErrRulesLimitExceeded
		}
		meta = normalizeMeta(meta)
		now := meta.Now
		newID, err := id.New("rule_", now)
		if err != nil {
			return err
		}
		matchJSON, err := json.Marshal(input.Match)
		if err != nil {
			return fmt.Errorf("marshal rule match: %w", err)
		}
		remediationJSON, err := json.Marshal(input.Remediation)
		if err != nil {
			return fmt.Errorf("marshal rule remediation: %w", err)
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
		_, err = tx.Exec(ctx, `INSERT INTO security.rules
			(id, advisory_id, action, "match", remediation, status, revision, created_at, updated_at, revoked_at)
			VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6, $7, $8, $9, $10)`,
			r.ID, r.AdvisoryID, string(r.Action), requiredJSON(matchJSON, "{}"), requiredJSON(remediationJSON, "{}"),
			string(r.Status), r.Revision, r.CreatedAt, r.UpdatedAt, r.RevokedAt)
		if err != nil {
			return err
		}
		if err := insertAudit(ctx, tx, meta, AuditActionCreateRule, EntityTypeRule, r.ID, nil, r); err != nil {
			return err
		}
		if err := bumpFeed(ctx, tx, now); err != nil {
			return err
		}
		created = r
		return nil
	})
	if err != nil {
		return domain.Rule{}, err
	}
	return created, nil
}

func (s *PostgresStore) UpdateRule(ctx context.Context, meta MutationMeta, ruleID string, expectedRevision int, input domain.RuleInput) (domain.Rule, error) {
	var updated domain.Rule
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		current, err := scanRule(tx.QueryRow(ctx, `SELECT `+ruleColumns+` FROM security.rules WHERE id = $1 FOR UPDATE`, ruleID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRuleNotFound
		}
		if err != nil {
			return err
		}
		if current.Revision != expectedRevision || current.Status == domain.RuleStatusRevoked {
			return &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.RuleStatusRevoked}
		}
		advisory, err := scanAdvisory(tx.QueryRow(ctx, `SELECT `+advisoryColumns+` FROM security.advisories WHERE id = $1 FOR UPDATE`, input.AdvisoryID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAdvisoryNotFound
		}
		if err != nil {
			return err
		}
		if advisory.Status == domain.AdvisoryStatusRevoked {
			return ErrAdvisoryRevoked
		}
		if input.AdvisoryID != current.AdvisoryID {
			count, err := s.countActiveRules(ctx, tx, input.AdvisoryID, ruleID)
			if err != nil {
				return err
			}
			if count >= domain.MaxRulesPerAdvisory {
				return ErrRulesLimitExceeded
			}
		}
		meta = normalizeMeta(meta)
		now := meta.Now
		matchJSON, err := json.Marshal(input.Match)
		if err != nil {
			return fmt.Errorf("marshal rule match: %w", err)
		}
		remediationJSON, err := json.Marshal(input.Remediation)
		if err != nil {
			return fmt.Errorf("marshal rule remediation: %w", err)
		}
		updated = current
		updated.AdvisoryID = input.AdvisoryID
		updated.Action = input.Action
		updated.Match = input.Match
		updated.Remediation = cloneRemediation(input.Remediation)
		updated.UpdatedAt = now
		updated.Revision = current.Revision + 1
		_, err = tx.Exec(ctx, `UPDATE security.rules SET
			advisory_id = $2, action = $3, "match" = $4::jsonb, remediation = $5::jsonb, updated_at = $6, revision = $7
			WHERE id = $1`,
			updated.ID, updated.AdvisoryID, string(updated.Action),
			requiredJSON(matchJSON, "{}"), requiredJSON(remediationJSON, "{}"), updated.UpdatedAt, updated.Revision)
		if err != nil {
			return err
		}
		if err := insertAudit(ctx, tx, meta, AuditActionUpdateRule, EntityTypeRule, updated.ID, current, updated); err != nil {
			return err
		}
		return bumpFeed(ctx, tx, now)
	})
	if err != nil {
		return domain.Rule{}, err
	}
	return updated, nil
}

func (s *PostgresStore) RevokeRule(ctx context.Context, meta MutationMeta, ruleID string, expectedRevision int) (domain.Rule, error) {
	var updated domain.Rule
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		current, err := scanRule(tx.QueryRow(ctx, `SELECT `+ruleColumns+` FROM security.rules WHERE id = $1 FOR UPDATE`, ruleID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRuleNotFound
		}
		if err != nil {
			return err
		}
		if current.Revision != expectedRevision || current.Status == domain.RuleStatusRevoked {
			return &RevisionConflict{Current: current.Revision, Revoked: current.Status == domain.RuleStatusRevoked}
		}
		meta = normalizeMeta(meta)
		now := meta.Now
		revokedAt := now
		updated = current
		updated.Status = domain.RuleStatusRevoked
		updated.RevokedAt = &revokedAt
		updated.UpdatedAt = now
		updated.Revision = current.Revision + 1
		_, err = tx.Exec(ctx, `UPDATE security.rules SET status = 'revoked', revoked_at = $2, updated_at = $2, revision = $3 WHERE id = $1`,
			updated.ID, now, updated.Revision)
		if err != nil {
			return err
		}
		if err := insertAudit(ctx, tx, meta, AuditActionRevokeRule, EntityTypeRule, updated.ID, current, updated); err != nil {
			return err
		}
		return bumpFeed(ctx, tx, now)
	})
	if err != nil {
		return domain.Rule{}, err
	}
	return updated, nil
}

func (s *PostgresStore) ListAuditLogs(ctx context.Context, entityType, entityID string) ([]domain.AuditLog, error) {
	query := `SELECT id, actor, action, entity_type, entity_id, COALESCE(before::text, ''), COALESCE(after::text, ''), request_id, created_at
		FROM security.audit_logs`
	conds := make([]string, 0, 2)
	args := make([]any, 0, 2)
	if entityType != "" {
		args = append(args, entityType)
		conds = append(conds, fmt.Sprintf("entity_type = $%d", len(args)))
	}
	if entityID != "" {
		args = append(args, entityID)
		conds = append(conds, fmt.Sprintf("entity_id = $%d", len(args)))
	}
	if len(conds) > 0 {
		query += " WHERE " + conds[0]
		for _, cond := range conds[1:] {
			query += " AND " + cond
		}
	}
	query += " ORDER BY id ASC"
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AuditLog{}
	for rows.Next() {
		var (
			entry                 domain.AuditLog
			beforeJSON, afterJSON string
		)
		if err := rows.Scan(&entry.ID, &entry.Actor, &entry.Action, &entry.EntityType, &entry.EntityID,
			&beforeJSON, &afterJSON, &entry.RequestID, &entry.CreatedAt); err != nil {
			return nil, err
		}
		if beforeJSON != "" {
			entry.Before = json.RawMessage(beforeJSON)
		}
		if afterJSON != "" {
			entry.After = json.RawMessage(afterJSON)
		}
		entry.CreatedAt = entry.CreatedAt.UTC().Truncate(time.Second)
		out = append(out, entry)
	}
	return out, rows.Err()
}
