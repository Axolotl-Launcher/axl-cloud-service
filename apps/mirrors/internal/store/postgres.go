// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const mirrorColumns = `id, name, public_base_url, regions::text, asns::text, isps::text, weight, enabled,
	token_hash, kind, last_seen_at, agent_version, capacity_bytes, used_bytes, created_at, updated_at, revision`

const artifactColumns = `mirror_id, artifact_id, version, filename, state, reported_at, purge_requested_at, purged_at`

// PostgresStore is the pgx-backed Store implementation.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore connects to PostgreSQL using dsn. The caller is expected to
// run Migrate before serving traffic.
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

var _ Store = (*PostgresStore)(nil)

// Ping checks database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Close closes the connection pool.
func (s *PostgresStore) Close() { s.pool.Close() }

type rowScanner interface {
	Scan(dest ...any) error
}

func normalizeMirror(m domain.Mirror) domain.Mirror {
	if m.Regions == nil {
		m.Regions = []string{}
	}
	if m.ASNs == nil {
		m.ASNs = []int64{}
	}
	if m.ISPs == nil {
		m.ISPs = []string{}
	}
	m.CreatedAt = m.CreatedAt.UTC()
	m.UpdatedAt = m.UpdatedAt.UTC()
	if m.LastSeenAt != nil {
		t := m.LastSeenAt.UTC()
		m.LastSeenAt = &t
	}
	return m
}

func scanMirror(row rowScanner) (domain.Mirror, error) {
	var m domain.Mirror
	var regionsJSON, asnsJSON, ispsJSON string
	if err := row.Scan(
		&m.ID, &m.Name, &m.PublicBaseURL, &regionsJSON, &asnsJSON, &ispsJSON,
		&m.Weight, &m.Enabled, &m.TokenHash, &m.Kind, &m.LastSeenAt, &m.AgentVersion,
		&m.CapacityBytes, &m.UsedBytes, &m.CreatedAt, &m.UpdatedAt, &m.Revision,
	); err != nil {
		return domain.Mirror{}, err
	}
	if err := json.Unmarshal([]byte(regionsJSON), &m.Regions); err != nil {
		return domain.Mirror{}, fmt.Errorf("decode mirror regions: %w", err)
	}
	if err := json.Unmarshal([]byte(asnsJSON), &m.ASNs); err != nil {
		return domain.Mirror{}, fmt.Errorf("decode mirror asns: %w", err)
	}
	if err := json.Unmarshal([]byte(ispsJSON), &m.ISPs); err != nil {
		return domain.Mirror{}, fmt.Errorf("decode mirror isps: %w", err)
	}
	return normalizeMirror(m), nil
}

func scanArtifact(row rowScanner) (domain.MirrorArtifact, error) {
	var a domain.MirrorArtifact
	if err := row.Scan(
		&a.MirrorID, &a.ArtifactID, &a.Version, &a.Filename, &a.State,
		&a.ReportedAt, &a.PurgeRequestedAt, &a.PurgedAt,
	); err != nil {
		return domain.MirrorArtifact{}, err
	}
	a.ReportedAt = a.ReportedAt.UTC()
	if a.PurgeRequestedAt != nil {
		t := a.PurgeRequestedAt.UTC()
		a.PurgeRequestedAt = &t
	}
	if a.PurgedAt != nil {
		t := a.PurgedAt.UTC()
		a.PurgedAt = &t
	}
	return a, nil
}

func marshalJSONList(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func insertAudit(ctx context.Context, tx pgx.Tx, audit domain.AuditEntry, fallbackNow time.Time) error {
	if audit.Action == "" {
		return nil
	}
	createdAt := audit.CreatedAt
	if createdAt.IsZero() {
		createdAt = fallbackNow
	}
	var before, after any
	if len(audit.Before) > 0 {
		before = string(audit.Before)
	}
	if len(audit.After) > 0 {
		after = string(audit.After)
	}
	_, err := tx.Exec(ctx, `INSERT INTO mirrors.mirror_audit (actor, action, mirror_id, before, after, created_at)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6)`,
		audit.Actor, audit.Action, audit.MirrorID, before, after, createdAt.UTC())
	return err
}

// CreateMirror inserts a mirror and its audit entry in one transaction.
func (s *PostgresStore) CreateMirror(ctx context.Context, mirror domain.Mirror, audit domain.AuditEntry) (domain.Mirror, error) {
	m := normalizeMirror(mirror)
	if m.Revision <= 0 {
		m.Revision = 1
	}
	regions, err := marshalJSONList(m.Regions)
	if err != nil {
		return domain.Mirror{}, err
	}
	asns, err := marshalJSONList(m.ASNs)
	if err != nil {
		return domain.Mirror{}, err
	}
	isps, err := marshalJSONList(m.ISPs)
	if err != nil {
		return domain.Mirror{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Mirror{}, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO mirrors.mirrors
		(id, name, public_base_url, regions, asns, isps, weight, enabled, token_hash, kind,
		 last_seen_at, agent_version, capacity_bytes, used_bytes, created_at, updated_at, revision)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6::jsonb, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		m.ID, m.Name, m.PublicBaseURL, regions, asns, isps, m.Weight, m.Enabled, m.TokenHash, m.Kind,
		m.LastSeenAt, m.AgentVersion, m.CapacityBytes, m.UsedBytes, m.CreatedAt, m.UpdatedAt, m.Revision)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Mirror{}, ErrAlreadyExists
		}
		return domain.Mirror{}, err
	}
	if audit.Action != "" {
		audit.MirrorID = m.ID
		if err := insertAudit(ctx, tx, audit, m.CreatedAt); err != nil {
			return domain.Mirror{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Mirror{}, err
	}
	return m, nil
}

// GetMirror returns a mirror by id.
func (s *PostgresStore) GetMirror(ctx context.Context, id string) (domain.Mirror, error) {
	m, err := scanMirror(s.pool.QueryRow(ctx, `SELECT `+mirrorColumns+` FROM mirrors.mirrors WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Mirror{}, ErrNotFound
	}
	return m, err
}

// GetMirrorByTokenHash returns a mirror by its agent token hash.
func (s *PostgresStore) GetMirrorByTokenHash(ctx context.Context, tokenHash string) (domain.Mirror, error) {
	m, err := scanMirror(s.pool.QueryRow(ctx, `SELECT `+mirrorColumns+` FROM mirrors.mirrors WHERE token_hash = $1`, tokenHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Mirror{}, ErrNotFound
	}
	return m, err
}

// ListMirrors returns all mirrors ordered by id.
func (s *PostgresStore) ListMirrors(ctx context.Context) ([]domain.Mirror, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+mirrorColumns+` FROM mirrors.mirrors ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Mirror{}
	for rows.Next() {
		m, err := scanMirror(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpdateMirror applies a patch inside a transaction with an optional
// optimistic revision check and records the audit entry.
func (s *PostgresStore) UpdateMirror(ctx context.Context, id string, expectedRevision *int, patch domain.MirrorPatch, audit domain.AuditEntry, now time.Time) (domain.Mirror, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Mirror{}, err
	}
	defer tx.Rollback(ctx)
	current, err := scanMirror(tx.QueryRow(ctx, `SELECT `+mirrorColumns+` FROM mirrors.mirrors WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Mirror{}, ErrNotFound
	}
	if err != nil {
		return domain.Mirror{}, err
	}
	if expectedRevision != nil && *expectedRevision != current.Revision {
		return domain.Mirror{}, &RevisionConflict{Current: current.Revision}
	}
	updated := normalizeMirror(domain.ApplyMirrorPatch(current, patch, now))
	regions, err := marshalJSONList(updated.Regions)
	if err != nil {
		return domain.Mirror{}, err
	}
	asns, err := marshalJSONList(updated.ASNs)
	if err != nil {
		return domain.Mirror{}, err
	}
	isps, err := marshalJSONList(updated.ISPs)
	if err != nil {
		return domain.Mirror{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE mirrors.mirrors SET
		name = $2, public_base_url = $3, regions = $4::jsonb, asns = $5::jsonb, isps = $6::jsonb,
		weight = $7, enabled = $8, kind = $9, token_hash = $10, updated_at = $11, revision = $12
		WHERE id = $1`,
		updated.ID, updated.Name, updated.PublicBaseURL, regions, asns, isps,
		updated.Weight, updated.Enabled, updated.Kind, updated.TokenHash, updated.UpdatedAt, updated.Revision)
	if err != nil {
		return domain.Mirror{}, err
	}
	if audit.Action != "" {
		audit.MirrorID = id
		if err := insertAudit(ctx, tx, audit, now); err != nil {
			return domain.Mirror{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Mirror{}, err
	}
	return updated, nil
}

// DeleteMirror removes a mirror (cascading mirror_artifacts) and records the
// audit entry in one transaction.
func (s *PostgresStore) DeleteMirror(ctx context.Context, id string, audit domain.AuditEntry) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM mirrors.mirrors WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if audit.Action != "" {
		audit.MirrorID = id
		if err := insertAudit(ctx, tx, audit, time.Now().UTC()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// RecordHeartbeat updates mirror liveness, agent version and optional
// capacity fields.
func (s *PostgresStore) RecordHeartbeat(ctx context.Context, id string, now time.Time, agentVersion string, capacityBytes, usedBytes *int64) (domain.Mirror, error) {
	var capacity, used any
	if capacityBytes != nil {
		capacity = *capacityBytes
	}
	if usedBytes != nil {
		used = *usedBytes
	}
	m, err := scanMirror(s.pool.QueryRow(ctx, `UPDATE mirrors.mirrors SET
		last_seen_at = $2, agent_version = $3,
		capacity_bytes = COALESCE($4::bigint, capacity_bytes),
		used_bytes = COALESCE($5::bigint, used_bytes)
		WHERE id = $1 RETURNING `+mirrorColumns,
		id, now.UTC(), agentVersion, capacity, used))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Mirror{}, ErrNotFound
	}
	return m, err
}

// TouchMirrorSeen updates only last_seen_at for a mirror.
func (s *PostgresStore) TouchMirrorSeen(ctx context.Context, id string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE mirrors.mirrors SET last_seen_at = $2 WHERE id = $1`, id, now.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListMirrorArtifacts returns the tracked artifact rows of a mirror ordered
// by artifact id.
func (s *PostgresStore) ListMirrorArtifacts(ctx context.Context, mirrorID string) ([]domain.MirrorArtifact, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+artifactColumns+` FROM mirrors.mirror_artifacts WHERE mirror_id = $1 ORDER BY artifact_id`, mirrorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.MirrorArtifact{}
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAvailableArtifactsForArtifact returns eligible mirror copies of one
// artifact keyed by mirror id.
func (s *PostgresStore) ListAvailableArtifactsForArtifact(ctx context.Context, artifactID string) (map[string]domain.MirrorArtifact, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+artifactColumns+` FROM mirrors.mirror_artifacts
		WHERE artifact_id = $1 AND state = 'available' AND purge_requested_at IS NULL AND purged_at IS NULL`, artifactID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]domain.MirrorArtifact{}
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out[a.MirrorID] = a
	}
	return out, rows.Err()
}

// ListArtifactCounts aggregates artifact states per mirror.
func (s *PostgresStore) ListArtifactCounts(ctx context.Context) (map[string]domain.ArtifactCounts, error) {
	rows, err := s.pool.Query(ctx, `SELECT mirror_id,
			COUNT(*)::int,
			COUNT(*) FILTER (WHERE state = 'available')::int,
			COUNT(*) FILTER (WHERE state = 'pending')::int,
			COUNT(*) FILTER (WHERE state = 'failed')::int,
			COUNT(*) FILTER (WHERE state = 'purged')::int,
			COUNT(*) FILTER (WHERE purge_requested_at IS NOT NULL AND purged_at IS NULL)::int
		FROM mirrors.mirror_artifacts GROUP BY mirror_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]domain.ArtifactCounts{}
	for rows.Next() {
		var mirrorID string
		var c domain.ArtifactCounts
		if err := rows.Scan(&mirrorID, &c.Total, &c.Available, &c.Pending, &c.Failed, &c.Purged, &c.PendingPurge); err != nil {
			return nil, err
		}
		out[mirrorID] = c
	}
	return out, rows.Err()
}

// UpsertMirrorArtifacts records per-artifact reports for a mirror.
func (s *PostgresStore) UpsertMirrorArtifacts(ctx context.Context, mirrorID string, reports []domain.ArtifactReport, now time.Time) error {
	if len(reports) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	reportedAt := now.UTC()
	for _, rep := range reports {
		_, err := tx.Exec(ctx, `INSERT INTO mirrors.mirror_artifacts
			(mirror_id, artifact_id, version, filename, state, reported_at, purge_requested_at, purged_at)
			VALUES ($1, $2, $3, $4, $5, $6, NULL, CASE WHEN $5 = 'purged' THEN $6::timestamptz ELSE NULL END)
			ON CONFLICT (mirror_id, artifact_id) DO UPDATE SET
				version = EXCLUDED.version,
				filename = EXCLUDED.filename,
				state = EXCLUDED.state,
				reported_at = EXCLUDED.reported_at,
				purged_at = CASE
					WHEN EXCLUDED.state = 'purged' THEN COALESCE(mirrors.mirror_artifacts.purged_at, EXCLUDED.reported_at)
					WHEN $7::boolean THEN NULL
					ELSE mirrors.mirror_artifacts.purged_at
				END,
				purge_requested_at = CASE
					WHEN $7::boolean THEN NULL
					ELSE mirrors.mirror_artifacts.purge_requested_at
				END`,
			mirrorID, rep.ArtifactID, rep.Version, rep.Filename, rep.State, reportedAt, rep.ClearPurge)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// RequestPurge marks purge_requested_at once for each listed artifact row.
func (s *PostgresStore) RequestPurge(ctx context.Context, mirrorID string, artifactIDs []string, now time.Time) error {
	if len(artifactIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE mirrors.mirror_artifacts
		SET purge_requested_at = COALESCE(purge_requested_at, $3)
		WHERE mirror_id = $1 AND artifact_id = ANY($2)`,
		mirrorID, artifactIDs, now.UTC())
	return err
}

// PurgeAck records a completed purge for each listed artifact row.
func (s *PostgresStore) PurgeAck(ctx context.Context, mirrorID string, artifactIDs []string, completedAt time.Time) error {
	if len(artifactIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE mirrors.mirror_artifacts
		SET state = 'purged', purged_at = COALESCE(purged_at, $3)
		WHERE mirror_id = $1 AND artifact_id = ANY($2)`,
		mirrorID, artifactIDs, completedAt.UTC())
	return err
}

// ListPendingPurges returns unacknowledged purge requests across mirrors.
func (s *PostgresStore) ListPendingPurges(ctx context.Context) ([]domain.PendingPurge, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.mirror_id, m.name, a.artifact_id, a.version, a.filename, a.state,
			a.purge_requested_at, a.reported_at
		FROM mirrors.mirror_artifacts a
		JOIN mirrors.mirrors m ON m.id = a.mirror_id
		WHERE a.purge_requested_at IS NOT NULL AND a.purged_at IS NULL
		ORDER BY a.mirror_id, a.artifact_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.PendingPurge{}
	for rows.Next() {
		var p domain.PendingPurge
		if err := rows.Scan(&p.MirrorID, &p.MirrorName, &p.ArtifactID, &p.Version, &p.Filename, &p.State,
			&p.PurgeRequestedAt, &p.ReportedAt); err != nil {
			return nil, err
		}
		p.PurgeRequestedAt = p.PurgeRequestedAt.UTC()
		p.ReportedAt = p.ReportedAt.UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListAudit returns audit entries newest first, optionally filtered by mirror
// id.
func (s *PostgresStore) ListAudit(ctx context.Context, mirrorID string, limit int) ([]domain.AuditEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	query := `SELECT id, actor, action, mirror_id, before::text, after::text, created_at FROM mirrors.mirror_audit`
	args := []any{}
	if mirrorID != "" {
		query += ` WHERE mirror_id = $1`
		args = append(args, mirrorID)
	}
	query += fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AuditEntry{}
	for rows.Next() {
		var entry domain.AuditEntry
		var before, after *string
		if err := rows.Scan(&entry.ID, &entry.Actor, &entry.Action, &entry.MirrorID, &before, &after, &entry.CreatedAt); err != nil {
			return nil, err
		}
		if before != nil {
			entry.Before = json.RawMessage(*before)
		}
		if after != nil {
			entry.After = json.RawMessage(*after)
		}
		entry.CreatedAt = entry.CreatedAt.UTC()
		out = append(out, entry)
	}
	return out, rows.Err()
}

func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return false
}
