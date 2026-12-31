// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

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

func (s *PostgresStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *PostgresStore) Close() {
	s.pool.Close()
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}

func (s *PostgresStore) ListChannels(ctx context.Context) ([]domain.Channel, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, display_name, allows_prerelease, sort_order FROM updates.channels ORDER BY sort_order, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Channel{}
	for rows.Next() {
		var c domain.Channel
		if err := rows.Scan(&c.Key, &c.DisplayName, &c.AllowsPrerelease, &c.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const versionColumns = `version, version_core, title, notes, status, force_update,
	minimum_version, release_tag, release_id, published_at, revoked_at,
	revoke_reason, revocation_title, revocation_impact, revocation_remediation,
	revocation_advisory_url, revision, created_at, updated_at`

func scanVersionRow(row pgx.Row) (domain.Version, error) {
	var v domain.Version
	err := row.Scan(
		&v.Version, &v.VersionCore, &v.Title, &v.Notes, &v.Status, &v.ForceUpdate,
		&v.MinimumVersion, &v.ReleaseTag, &v.ReleaseID, &v.PublishedAt, &v.RevokedAt,
		&v.RevokeReason, &v.RevocationTitle, &v.RevocationImpact, &v.RevocationRemediation,
		&v.RevocationAdvisoryURL, &v.Revision, &v.CreatedAt, &v.UpdatedAt,
	)
	if err != nil {
		return domain.Version{}, err
	}
	v.Channels = []string{}
	v.Artifacts = []domain.Artifact{}
	v.CreatedAt = v.CreatedAt.UTC()
	v.UpdatedAt = v.UpdatedAt.UTC()
	if v.PublishedAt != nil {
		t := v.PublishedAt.UTC()
		v.PublishedAt = &t
	}
	if v.RevokedAt != nil {
		t := v.RevokedAt.UTC()
		v.RevokedAt = &t
	}
	return v, nil
}

func (s *PostgresStore) loadChannelsForVersions(ctx context.Context, versions map[string]*domain.Version) error {
	rows, err := s.pool.Query(ctx, `SELECT vc.version, vc.channel FROM updates.version_channels vc JOIN updates.channels c ON c.key = vc.channel ORDER BY c.sort_order, c.key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var version, channel string
		if err := rows.Scan(&version, &channel); err != nil {
			return err
		}
		if v, ok := versions[version]; ok {
			v.Channels = append(v.Channels, channel)
		}
	}
	return rows.Err()
}

func (s *PostgresStore) loadArtifactsForVersions(ctx context.Context, versions map[string]*domain.Version) error {
	rows, err := s.pool.Query(ctx, `SELECT id, version, platform, target_platforms::text, architecture, kind,
		variant, display_name, sort_order, is_public, filename, relative_path, size_bytes, sha256,
		signature, signature_filename, content_type, roles::text, install_method,
		instructions_url, upgrade_hint, ready, source_url
		FROM updates.artifacts ORDER BY version, position, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a domain.Artifact
		var targetJSON, rolesJSON string
		if err := rows.Scan(
			&a.ID, &a.Version, &a.Platform, &targetJSON, &a.Architecture, &a.Kind,
			&a.Variant, &a.DisplayName, &a.SortOrder, &a.IsPublic, &a.Filename, &a.RelativePath,
			&a.SizeBytes, &a.SHA256, &a.Signature, &a.SignatureFilename, &a.ContentType,
			&rolesJSON, &a.InstallMethod, &a.InstructionsURL, &a.UpgradeHint, &a.Ready, &a.SourceURL,
		); err != nil {
			return err
		}
		a.TargetPlatforms = []string{}
		if targetJSON != "" {
			if err := json.Unmarshal([]byte(targetJSON), &a.TargetPlatforms); err != nil {
				return fmt.Errorf("decode target_platforms: %w", err)
			}
		}
		a.Roles = []string{}
		if rolesJSON != "" {
			if err := json.Unmarshal([]byte(rolesJSON), &a.Roles); err != nil {
				return fmt.Errorf("decode roles: %w", err)
			}
		}
		if v, ok := versions[a.Version]; ok {
			v.Artifacts = append(v.Artifacts, a)
		}
	}
	return rows.Err()
}

func (s *PostgresStore) ListVersions(ctx context.Context) ([]domain.Version, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+versionColumns+` FROM updates.versions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byVersion := map[string]*domain.Version{}
	for rows.Next() {
		v, err := scanVersionRow(rows)
		if err != nil {
			return nil, err
		}
		copyV := v
		byVersion[v.Version] = &copyV
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.loadChannelsForVersions(ctx, byVersion); err != nil {
		return nil, err
	}
	if err := s.loadArtifactsForVersions(ctx, byVersion); err != nil {
		return nil, err
	}
	out := make([]domain.Version, 0, len(byVersion))
	for _, v := range byVersion {
		out = append(out, *v)
	}
	return out, nil
}

func (s *PostgresStore) GetVersion(ctx context.Context, version string) (domain.Version, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+versionColumns+` FROM updates.versions WHERE version = $1`, version)
	v, err := scanVersionRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	byVersion := map[string]*domain.Version{version: &v}
	// Load only rows for this version.
	crows, err := s.pool.Query(ctx, `SELECT vc.version, vc.channel FROM updates.version_channels vc JOIN updates.channels c ON c.key = vc.channel WHERE vc.version = $1 ORDER BY c.sort_order, c.key`, version)
	if err != nil {
		return domain.Version{}, err
	}
	for crows.Next() {
		var ver, channel string
		if err := crows.Scan(&ver, &channel); err != nil {
			crows.Close()
			return domain.Version{}, err
		}
		v.Channels = append(v.Channels, channel)
	}
	if err := crows.Err(); err != nil {
		crows.Close()
		return domain.Version{}, err
	}
	crows.Close()
	arows, err := s.pool.Query(ctx, `SELECT id, version, platform, target_platforms::text, architecture, kind,
		variant, display_name, sort_order, is_public, filename, relative_path, size_bytes, sha256,
		signature, signature_filename, content_type, roles::text, install_method,
		instructions_url, upgrade_hint, ready, source_url
		FROM updates.artifacts WHERE version = $1 ORDER BY position, id`, version)
	if err != nil {
		return domain.Version{}, err
	}
	defer arows.Close()
	for arows.Next() {
		var a domain.Artifact
		var targetJSON, rolesJSON string
		if err := arows.Scan(
			&a.ID, &a.Version, &a.Platform, &targetJSON, &a.Architecture, &a.Kind,
			&a.Variant, &a.DisplayName, &a.SortOrder, &a.IsPublic, &a.Filename, &a.RelativePath,
			&a.SizeBytes, &a.SHA256, &a.Signature, &a.SignatureFilename, &a.ContentType,
			&rolesJSON, &a.InstallMethod, &a.InstructionsURL, &a.UpgradeHint, &a.Ready, &a.SourceURL,
		); err != nil {
			return domain.Version{}, err
		}
		a.TargetPlatforms = []string{}
		if targetJSON != "" {
			if err := json.Unmarshal([]byte(targetJSON), &a.TargetPlatforms); err != nil {
				return domain.Version{}, err
			}
		}
		a.Roles = []string{}
		if rolesJSON != "" {
			if err := json.Unmarshal([]byte(rolesJSON), &a.Roles); err != nil {
				return domain.Version{}, err
			}
		}
		byVersion[version].Artifacts = append(byVersion[version].Artifacts, a)
	}
	if err := arows.Err(); err != nil {
		return domain.Version{}, err
	}
	_ = byVersion
	return v, nil
}

func (s *PostgresStore) CreateVersion(ctx context.Context, v domain.Version, channels []string, artifacts []domain.Artifact) (domain.Version, error) {
	v.Artifacts = append([]domain.Artifact(nil), artifacts...)
	v.Channels = normalizeChannelList(channels)
	v = prepareVersion(v, time.Now().UTC())

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `INSERT INTO updates.versions (`+versionColumns+`) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		v.Version, v.VersionCore, v.Title, v.Notes, v.Status, v.ForceUpdate,
		v.MinimumVersion, v.ReleaseTag, v.ReleaseID, v.PublishedAt, v.RevokedAt,
		v.RevokeReason, v.RevocationTitle, v.RevocationImpact, v.RevocationRemediation,
		v.RevocationAdvisoryURL, v.Revision, v.CreatedAt, v.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Version{}, ErrVersionExists
		}
		return domain.Version{}, err
	}
	for _, c := range v.Channels {
		if _, err := tx.Exec(ctx, `INSERT INTO updates.version_channels (version, channel) VALUES ($1,$2) ON CONFLICT DO NOTHING`, v.Version, c); err != nil {
			return domain.Version{}, err
		}
	}
	for i, a := range v.Artifacts {
		targetJSON, _ := json.Marshal(a.TargetPlatforms)
		rolesJSON, _ := json.Marshal(a.Roles)
		_, err := tx.Exec(ctx, `INSERT INTO updates.artifacts (
			id, version, position, platform, target_platforms, architecture, kind, variant, display_name,
			sort_order, is_public, filename, relative_path, size_bytes, sha256, signature,
			signature_filename, content_type, roles, install_method, instructions_url, upgrade_hint, ready, source_url
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
			a.ID, v.Version, i, a.Platform, string(targetJSON), a.Architecture, a.Kind, a.Variant, a.DisplayName,
			a.SortOrder, a.IsPublic, a.Filename, a.RelativePath, a.SizeBytes, a.SHA256, a.Signature,
			a.SignatureFilename, a.ContentType, string(rolesJSON), a.InstallMethod, a.InstructionsURL, a.UpgradeHint, a.Ready, a.SourceURL)
		if err != nil {
			if isUniqueViolation(err) {
				return domain.Version{}, fmt.Errorf("duplicate artifact: %w", err)
			}
			return domain.Version{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, v.Version)
}

func (s *PostgresStore) PatchVersion(ctx context.Context, version string, expectedRevision int, patch domain.VersionPatch, now time.Time) (domain.Version, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)

	var rev int
	err = tx.QueryRow(ctx, `SELECT revision FROM updates.versions WHERE version = $1 FOR UPDATE`, version).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	if rev != expectedRevision {
		return domain.Version{}, &RevisionConflict{Current: rev}
	}
	_, err = tx.Exec(ctx, `UPDATE updates.versions SET
		title = COALESCE($2, title),
		notes = COALESCE($3, notes),
		revision = revision + 1,
		updated_at = $4
		WHERE version = $1`, version, patch.Title, patch.Notes, now)
	if err != nil {
		return domain.Version{}, err
	}
	if patch.Channels != nil {
		normalized := normalizeChannelList(*patch.Channels)
		if _, err := tx.Exec(ctx, `DELETE FROM updates.version_channels WHERE version = $1`, version); err != nil {
			return domain.Version{}, err
		}
		for _, c := range normalized {
			if _, err := tx.Exec(ctx, `INSERT INTO updates.version_channels (version, channel) VALUES ($1,$2) ON CONFLICT DO NOTHING`, version, c); err != nil {
				return domain.Version{}, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, version)
}

func (s *PostgresStore) RevokeVersion(ctx context.Context, version string, expectedRevision *int, data domain.RevocationData, now time.Time) (domain.Version, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)

	var rev int
	err = tx.QueryRow(ctx, `SELECT revision FROM updates.versions WHERE version = $1 FOR UPDATE`, version).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	if expectedRevision != nil && rev != *expectedRevision {
		return domain.Version{}, &RevisionConflict{Current: rev}
	}
	_, err = tx.Exec(ctx, `UPDATE updates.versions SET
		status = 'revoked',
		revoked_at = $2,
		revoke_reason = $3,
		revocation_title = $4,
		revocation_impact = $5,
		revocation_remediation = $6,
		revocation_advisory_url = $7,
		revision = revision + 1,
		updated_at = $2
		WHERE version = $1`, version, now,
		optionalString(data.Reason), optionalString(data.Title), optionalString(data.Impact),
		optionalString(data.Remediation), optionalString(data.AdvisoryURL))
	if err != nil {
		return domain.Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, version)
}

func (s *PostgresStore) RestoreVersion(ctx context.Context, version string, now time.Time) (domain.Version, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)

	var rev int
	err = tx.QueryRow(ctx, `SELECT revision FROM updates.versions WHERE version = $1 FOR UPDATE`, version).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE updates.versions SET
		status = 'published',
		published_at = COALESCE(published_at, $2),
		revoked_at = NULL,
		revoke_reason = NULL,
		revocation_title = NULL,
		revocation_impact = NULL,
		revocation_remediation = NULL,
		revocation_advisory_url = NULL,
		revision = revision + 1,
		updated_at = $2
		WHERE version = $1`, version, now)
	if err != nil {
		return domain.Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, version)
}

func (s *PostgresStore) SetForceUpdate(ctx context.Context, version string, enabled bool, now time.Time) (domain.Version, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)

	var rev int
	var status string
	err = tx.QueryRow(ctx, `SELECT revision, status FROM updates.versions WHERE version = $1 FOR UPDATE`, version).Scan(&rev, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	if status != domain.StatusPublished && status != domain.StatusRevoked {
		return domain.Version{}, ErrInvalidState
	}
	_, err = tx.Exec(ctx, `UPDATE updates.versions SET force_update = $2, revision = revision + 1, updated_at = $3 WHERE version = $1`, version, enabled, now)
	if err != nil {
		return domain.Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, version)
}

func (s *PostgresStore) DeleteVersion(ctx context.Context, version string) (domain.Version, error) {
	prior, err := s.GetVersion(ctx, version)
	if err != nil {
		return domain.Version{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM updates.versions WHERE version = $1`, version)
	if err != nil {
		return domain.Version{}, err
	}
	if tag.RowsAffected() == 0 {
		return domain.Version{}, ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return prior, nil
}

const planColumns = `version, channel, platform, package_kind, normal_rate_bp, priority_rate_bp, paused, salt, created_at, updated_at`

func scanPlans(rows pgx.Rows) ([]domain.Plan, error) {
	defer rows.Close()
	out := []domain.Plan{}
	for rows.Next() {
		var p domain.Plan
		if err := rows.Scan(&p.Version, &p.Channel, &p.Platform, &p.PackageKind, &p.NormalRateBP, &p.PriorityRateBP, &p.Paused, &p.Salt, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.CreatedAt = p.CreatedAt.UTC()
		p.UpdatedAt = p.UpdatedAt.UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListAllPlans(ctx context.Context) ([]domain.Plan, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+planColumns+` FROM updates.plans ORDER BY version, channel, platform, package_kind`)
	if err != nil {
		return nil, err
	}
	return scanPlans(rows)
}

func (s *PostgresStore) ListPlans(ctx context.Context, version string) ([]domain.Plan, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+planColumns+` FROM updates.plans WHERE version = $1 ORDER BY channel, platform, package_kind`, version)
	if err != nil {
		return nil, err
	}
	return scanPlans(rows)
}

func (s *PostgresStore) PutPlan(ctx context.Context, plan domain.Plan, expectedRevision int, now time.Time) (domain.Plan, domain.Version, error) {
	if err := validatePlanRates(plan); err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	defer tx.Rollback(ctx)

	var rev int
	err = tx.QueryRow(ctx, `SELECT revision FROM updates.versions WHERE version = $1 FOR UPDATE`, plan.Version).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Plan{}, domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	if rev != expectedRevision {
		return domain.Plan{}, domain.Version{}, &RevisionConflict{Current: rev}
	}

	stored := domain.Plan{
		Version:        plan.Version,
		Channel:        plan.Channel,
		Platform:       plan.Platform,
		PackageKind:    plan.PackageKind,
		NormalRateBP:   plan.NormalRateBP,
		PriorityRateBP: plan.PriorityRateBP,
		Paused:         plan.Paused,
		UpdatedAt:      now,
	}
	var existingSalt string
	var existingCreated time.Time
	err = tx.QueryRow(ctx, `SELECT salt, created_at FROM updates.plans WHERE version=$1 AND channel=$2 AND platform=$3 AND package_kind=$4`,
		plan.Version, plan.Channel, plan.Platform, plan.PackageKind).Scan(&existingSalt, &existingCreated)
	switch {
	case err == nil:
		stored.Salt = existingSalt
		stored.CreatedAt = existingCreated.UTC()
		_, err = tx.Exec(ctx, `UPDATE updates.plans SET normal_rate_bp=$5, priority_rate_bp=$6, paused=$7, updated_at=$8
			WHERE version=$1 AND channel=$2 AND platform=$3 AND package_kind=$4`,
			plan.Version, plan.Channel, plan.Platform, plan.PackageKind, plan.NormalRateBP, plan.PriorityRateBP, plan.Paused, now)
		if err != nil {
			return domain.Plan{}, domain.Version{}, err
		}
	case errors.Is(err, pgx.ErrNoRows):
		stored.Salt = plan.Salt
		if stored.Salt == "" {
			stored.Salt = NewSalt()
		}
		stored.CreatedAt = now
		_, err = tx.Exec(ctx, `INSERT INTO updates.plans (`+planColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			plan.Version, plan.Channel, plan.Platform, plan.PackageKind, plan.NormalRateBP, plan.PriorityRateBP, plan.Paused, stored.Salt, stored.CreatedAt, stored.UpdatedAt)
		if err != nil {
			return domain.Plan{}, domain.Version{}, err
		}
	default:
		return domain.Plan{}, domain.Version{}, err
	}

	if _, err := tx.Exec(ctx, `INSERT INTO updates.version_channels (version, channel) VALUES ($1,$2) ON CONFLICT DO NOTHING`, plan.Version, plan.Channel); err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE updates.versions SET revision = revision + 1, updated_at = $2 WHERE version = $1`, plan.Version, now); err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	v, err := s.GetVersion(ctx, plan.Version)
	if err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	return stored, v, nil
}

func (s *PostgresStore) ListMinSupported(ctx context.Context) ([]domain.MinSupported, error) {
	rows, err := s.pool.Query(ctx, `SELECT channel, platform, package_kind, min_version, revision, updated_at FROM updates.min_supported ORDER BY channel, platform, package_kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.MinSupported{}
	for rows.Next() {
		var r domain.MinSupported
		if err := rows.Scan(&r.Channel, &r.Platform, &r.PackageKind, &r.MinVersion, &r.Revision, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.UpdatedAt = r.UpdatedAt.UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) PutMinSupported(ctx context.Context, rule domain.MinSupported, expectedRevision int, now time.Time) (domain.MinSupported, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MinSupported{}, err
	}
	defer tx.Rollback(ctx)

	var current int
	err = tx.QueryRow(ctx, `SELECT revision FROM updates.min_supported WHERE channel=$1 AND platform=$2 AND package_kind=$3 FOR UPDATE`,
		rule.Channel, rule.Platform, rule.PackageKind).Scan(&current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		current = 0
		if expectedRevision != 0 {
			return domain.MinSupported{}, &RevisionConflict{Current: 0}
		}
		stored := domain.MinSupported{
			Channel:     rule.Channel,
			Platform:    rule.Platform,
			PackageKind: rule.PackageKind,
			MinVersion:  rule.MinVersion,
			Revision:    1,
			UpdatedAt:   now,
		}
		_, err = tx.Exec(ctx, `INSERT INTO updates.min_supported (channel, platform, package_kind, min_version, revision, updated_at) VALUES ($1,$2,$3,$4,$5,$6)`,
			stored.Channel, stored.Platform, stored.PackageKind, stored.MinVersion, stored.Revision, stored.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return domain.MinSupported{}, &RevisionConflict{Current: 1}
			}
			return domain.MinSupported{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.MinSupported{}, err
		}
		return stored, nil
	case err != nil:
		return domain.MinSupported{}, err
	}
	if current != expectedRevision {
		return domain.MinSupported{}, &RevisionConflict{Current: current}
	}
	stored := domain.MinSupported{
		Channel:     rule.Channel,
		Platform:    rule.Platform,
		PackageKind: rule.PackageKind,
		MinVersion:  rule.MinVersion,
		Revision:    current + 1,
		UpdatedAt:   now,
	}
	if _, err := tx.Exec(ctx, `UPDATE updates.min_supported SET min_version=$4, revision=$5, updated_at=$6 WHERE channel=$1 AND platform=$2 AND package_kind=$3`,
		rule.Channel, rule.Platform, rule.PackageKind, stored.MinVersion, stored.Revision, stored.UpdatedAt); err != nil {
		return domain.MinSupported{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MinSupported{}, err
	}
	return stored, nil
}

func jsonbParam(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

func (s *PostgresStore) AppendAudit(ctx context.Context, entry domain.AuditLog) (domain.AuditLog, error) {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	entry.CreatedAt = entry.CreatedAt.UTC()
	err := s.pool.QueryRow(ctx, `INSERT INTO updates.audit_logs
		(operator, action, version, channel, reason, request_id, ip_address, before, after, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10) RETURNING id`,
		entry.Operator, entry.Action, entry.Version, entry.Channel, entry.Reason, entry.RequestID, entry.IPAddress,
		jsonbParam(entry.Before), jsonbParam(entry.After), entry.CreatedAt).Scan(&entry.ID)
	if err != nil {
		return domain.AuditLog{}, err
	}
	return entry, nil
}

func (s *PostgresStore) ListAuditLogs(ctx context.Context, limit int) ([]domain.AuditLog, error) {
	query := `SELECT id, operator, action, version, channel, reason, request_id, ip_address,
		COALESCE(before::text, ''), COALESCE(after::text, ''), created_at
		FROM updates.audit_logs ORDER BY created_at DESC, id DESC`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT $1`
		args = append(args, limit)
	}
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AuditLog{}
	for rows.Next() {
		var e domain.AuditLog
		var beforeJSON, afterJSON string
		if err := rows.Scan(&e.ID, &e.Operator, &e.Action, &e.Version, &e.Channel, &e.Reason, &e.RequestID, &e.IPAddress, &beforeJSON, &afterJSON, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.CreatedAt = e.CreatedAt.UTC()
		if beforeJSON != "" {
			e.Before = json.RawMessage(beforeJSON)
		}
		if afterJSON != "" {
			e.After = json.RawMessage(afterJSON)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// --- release tasks & publisher transitions ---

const taskColumns = `id, version, plugin, position, required, state, attempts, last_error, log, created_at, updated_at, finished_at`

func scanTaskRow(row pgx.Row) (domain.ReleaseTask, error) {
	var t domain.ReleaseTask
	err := row.Scan(&t.ID, &t.Version, &t.Plugin, &t.Position, &t.Required, &t.State, &t.Attempts, &t.LastError, &t.Log, &t.CreatedAt, &t.UpdatedAt, &t.FinishedAt)
	if err != nil {
		return domain.ReleaseTask{}, err
	}
	t.CreatedAt = t.CreatedAt.UTC()
	t.UpdatedAt = t.UpdatedAt.UTC()
	if t.FinishedAt != nil {
		f := t.FinishedAt.UTC()
		t.FinishedAt = &f
	}
	return t, nil
}

func scanTaskRows(rows pgx.Rows) ([]domain.ReleaseTask, error) {
	defer rows.Close()
	out := []domain.ReleaseTask{}
	for rows.Next() {
		t, err := scanTaskRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PostgresStore) CreateReleaseTasks(ctx context.Context, tasks []domain.ReleaseTask) error {
	now := time.Now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, t := range tasks {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM updates.versions WHERE version = $1`, t.Version).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		state := t.State
		if state == "" {
			state = domain.TaskPending
		}
		createdAt := t.CreatedAt
		if createdAt.IsZero() {
			createdAt = now
		}
		updatedAt := t.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = createdAt
		}
		_, err = tx.Exec(ctx, `INSERT INTO updates.release_tasks
			(id, version, plugin, position, required, state, attempts, last_error, log, created_at, updated_at, finished_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			t.ID, t.Version, t.Plugin, t.Position, t.Required, state, t.Attempts, t.LastError, t.Log, createdAt.UTC(), updatedAt.UTC(), t.FinishedAt)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ListReleaseTasks(ctx context.Context, version string) ([]domain.ReleaseTask, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+taskColumns+` FROM updates.release_tasks WHERE version = $1 ORDER BY position, id`, version)
	if err != nil {
		return nil, err
	}
	return scanTaskRows(rows)
}

func (s *PostgresStore) ListAllReleaseTasks(ctx context.Context) ([]domain.ReleaseTask, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+taskColumns+` FROM updates.release_tasks ORDER BY version, position, id`)
	if err != nil {
		return nil, err
	}
	return scanTaskRows(rows)
}

func (s *PostgresStore) GetReleaseTask(ctx context.Context, id string) (domain.ReleaseTask, error) {
	t, err := scanTaskRow(s.pool.QueryRow(ctx, `SELECT `+taskColumns+` FROM updates.release_tasks WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ReleaseTask{}, ErrNotFound
	}
	return t, err
}

func (s *PostgresStore) ClaimReleaseTask(ctx context.Context, id string, now time.Time) (domain.ReleaseTask, error) {
	now = nowUTC(now)
	t, err := scanTaskRow(s.pool.QueryRow(ctx, `UPDATE updates.release_tasks
		SET state = 'running', attempts = attempts + 1, updated_at = $2, finished_at = NULL
		WHERE id = $1 AND state = 'pending'
		RETURNING `+taskColumns, id, now))
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.ReleaseTask{}, err
	}
	if _, getErr := s.GetReleaseTask(ctx, id); getErr != nil {
		return domain.ReleaseTask{}, getErr
	}
	return domain.ReleaseTask{}, ErrTaskNotPending
}

func (s *PostgresStore) FinishReleaseTask(ctx context.Context, id, state, lastError, log string, now time.Time) (domain.ReleaseTask, error) {
	if state != domain.TaskSucceeded && state != domain.TaskFailed {
		return domain.ReleaseTask{}, fmt.Errorf("invalid terminal task state %q", state)
	}
	if state == domain.TaskSucceeded {
		lastError = ""
	}
	now = nowUTC(now)
	t, err := scanTaskRow(s.pool.QueryRow(ctx, `UPDATE updates.release_tasks
		SET state = $2, last_error = $3, log = $4, updated_at = $5, finished_at = $5
		WHERE id = $1 AND state = 'running'
		RETURNING `+taskColumns, id, state, lastError, log, now))
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.ReleaseTask{}, err
	}
	if _, getErr := s.GetReleaseTask(ctx, id); getErr != nil {
		return domain.ReleaseTask{}, getErr
	}
	return domain.ReleaseTask{}, ErrInvalidState
}

func (s *PostgresStore) RetryReleaseTask(ctx context.Context, id string, now time.Time) (domain.ReleaseTask, error) {
	now = nowUTC(now)
	t, err := scanTaskRow(s.pool.QueryRow(ctx, `UPDATE updates.release_tasks
		SET state = 'pending', last_error = '', finished_at = NULL, updated_at = $2
		WHERE id = $1 AND state = 'failed'
		RETURNING `+taskColumns, id, now))
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.ReleaseTask{}, err
	}
	if _, getErr := s.GetReleaseTask(ctx, id); getErr != nil {
		return domain.ReleaseTask{}, getErr
	}
	return domain.ReleaseTask{}, ErrTaskNotRetryable
}

func (s *PostgresStore) PublishPendingVersion(ctx context.Context, version string, now time.Time) (bool, error) {
	now = nowUTC(now)
	tag, err := s.pool.Exec(ctx, `UPDATE updates.versions
		SET status = 'published', published_at = COALESCE(published_at, $2), revision = revision + 1, updated_at = $2
		WHERE version = $1 AND status = 'pending'`, version, now)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *PostgresStore) UpdateArtifactsAfterStage(ctx context.Context, version string, updates []domain.StageArtifactUpdate, now time.Time) (domain.Version, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM updates.versions WHERE version = $1 FOR UPDATE`, version).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	if status == domain.StatusRevoked {
		return domain.Version{}, ErrInvalidState
	}
	byName := make(map[string]domain.StageArtifactUpdate, len(updates))
	for _, u := range updates {
		byName[u.Filename] = u
	}
	rows, err := tx.Query(ctx, `SELECT filename FROM updates.artifacts WHERE version = $1 ORDER BY position, id`, version)
	if err != nil {
		return domain.Version{}, err
	}
	filenames := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return domain.Version{}, err
		}
		filenames = append(filenames, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.Version{}, err
	}
	rows.Close()
	for _, name := range filenames {
		u, ok := byName[name]
		if ok && u.Stored {
			_, err = tx.Exec(ctx, `UPDATE updates.artifacts SET
				ready = TRUE,
				size_bytes = CASE WHEN $3 > 0 THEN $3 ELSE size_bytes END,
				sha256 = CASE WHEN $4 <> '' THEN $4 ELSE sha256 END,
				relative_path = CASE WHEN $5 <> '' THEN $5 ELSE relative_path END,
				content_type = CASE WHEN $6 <> '' THEN $6 ELSE content_type END
				WHERE version = $1 AND filename = $2`, version, name, u.SizeBytes, u.SHA256, u.RelativePath, u.ContentType)
		} else {
			_, err = tx.Exec(ctx, `UPDATE updates.artifacts SET ready = FALSE WHERE version = $1 AND filename = $2`, version, name)
		}
		if err != nil {
			return domain.Version{}, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE updates.versions SET updated_at = $2 WHERE version = $1`, version, now); err != nil {
		return domain.Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, version)
}

func (s *PostgresStore) UpdateArtifactsReadiness(ctx context.Context, version string, ready map[string]bool, now time.Time) (domain.Version, error) {
	now = nowUTC(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Version{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM updates.versions WHERE version = $1 FOR UPDATE`, version).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Version{}, ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	if status == domain.StatusRevoked {
		return domain.Version{}, ErrInvalidState
	}
	for filename, flag := range ready {
		if _, err := tx.Exec(ctx, `UPDATE updates.artifacts SET ready = $3 WHERE version = $1 AND filename = $2`, version, filename, flag); err != nil {
			return domain.Version{}, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE updates.versions SET updated_at = $2 WHERE version = $1`, version, now); err != nil {
		return domain.Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Version{}, err
	}
	return s.GetVersion(ctx, version)
}
