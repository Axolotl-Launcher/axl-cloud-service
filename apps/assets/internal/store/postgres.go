// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const blobColumns = `version, filename, size_bytes, sha256, relative_path, content_type,
	release_tag, release_id, channels, signature_of, is_signature, state, revoked,
	revoked_at, created_at, updated_at`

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

func (s *PostgresStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }
func (s *PostgresStore) Close()                         { s.pool.Close() }

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBlob(row rowScanner) (Blob, error) {
	var (
		b           Blob
		channelsRaw []byte
	)
	err := row.Scan(
		&b.Version, &b.Filename, &b.SizeBytes, &b.SHA256, &b.RelativePath, &b.ContentType,
		&b.ReleaseTag, &b.ReleaseID, &channelsRaw, &b.SignatureOf, &b.IsSignature,
		&b.State, &b.Revoked, &b.RevokedAt, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		return Blob{}, err
	}
	if len(channelsRaw) > 0 {
		if err := json.Unmarshal(channelsRaw, &b.Channels); err != nil {
			return Blob{}, fmt.Errorf("decode channels: %w", err)
		}
	}
	if b.Channels == nil {
		b.Channels = []string{}
	}
	b.CreatedAt = b.CreatedAt.UTC()
	b.UpdatedAt = b.UpdatedAt.UTC()
	if b.RevokedAt != nil {
		t := b.RevokedAt.UTC()
		b.RevokedAt = &t
	}
	if b.ReleaseTag != nil {
		v := *b.ReleaseTag
		b.ReleaseTag = &v
	}
	if b.ReleaseID != nil {
		v := *b.ReleaseID
		b.ReleaseID = &v
	}
	if b.SignatureOf != nil {
		v := *b.SignatureOf
		b.SignatureOf = &v
	}
	return b, nil
}

func (s *PostgresStore) GetBlob(ctx context.Context, version, filename string) (Blob, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+blobColumns+` FROM assets.blobs WHERE version = $1 AND filename = $2`, version, filename)
	b, err := scanBlob(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Blob{}, ErrNotFound
	}
	if err != nil {
		return Blob{}, fmt.Errorf("query blob: %w", err)
	}
	return b, nil
}

func (s *PostgresStore) ListBlobsByVersion(ctx context.Context, version string) ([]Blob, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+blobColumns+` FROM assets.blobs WHERE version = $1 ORDER BY filename`, version)
	if err != nil {
		return nil, fmt.Errorf("list blobs by version: %w", err)
	}
	defer rows.Close()
	out := make([]Blob, 0)
	for rows.Next() {
		b, err := scanBlob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan blob: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list blobs by version: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) ListBlobs(ctx context.Context) ([]Blob, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+blobColumns+` FROM assets.blobs ORDER BY version, filename`)
	if err != nil {
		return nil, fmt.Errorf("list blobs: %w", err)
	}
	defer rows.Close()
	out := make([]Blob, 0)
	for rows.Next() {
		b, err := scanBlob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan blob: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list blobs: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) StageBlobs(ctx context.Context, in StageInput, now time.Time) ([]Blob, error) {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing := make(map[string]Blob)
	rows, err := tx.Query(ctx, `SELECT `+blobColumns+` FROM assets.blobs WHERE version = $1 FOR UPDATE`, in.Version)
	if err != nil {
		return nil, fmt.Errorf("load existing blobs: %w", err)
	}
	for rows.Next() {
		b, err := scanBlob(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan existing blob: %w", err)
		}
		existing[b.Filename] = b
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("load existing blobs: %w", err)
	}
	rows.Close()

	out := make([]Blob, 0, len(in.Blobs))
	for _, sb := range in.Blobs {
		ex, found := existing[sb.Filename]
		channels := mergeChannels(nil, in.Channels)
		createdAt := now
		var releaseTag *string
		var releaseID *int64
		if found {
			channels = mergeChannels(ex.Channels, in.Channels)
			createdAt = ex.CreatedAt.UTC()
			releaseTag = ex.ReleaseTag
			releaseID = ex.ReleaseID
		}
		if in.ReleaseTag != nil {
			v := *in.ReleaseTag
			releaseTag = &v
		}
		if in.ReleaseID != nil {
			v := *in.ReleaseID
			releaseID = &v
		}
		if channels == nil {
			channels = []string{}
		}
		channelsJSON, err := json.Marshal(channels)
		if err != nil {
			return nil, fmt.Errorf("encode channels: %w", err)
		}
		var signatureOf *string
		if sb.SignatureOf != nil {
			v := *sb.SignatureOf
			signatureOf = &v
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO assets.blobs (
				version, filename, size_bytes, sha256, relative_path, content_type,
				release_tag, release_id, channels, signature_of, is_signature,
				state, revoked, revoked_at, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, FALSE, NULL, $13, $14)
			ON CONFLICT (version, filename) DO UPDATE SET
				size_bytes = EXCLUDED.size_bytes,
				sha256 = EXCLUDED.sha256,
				relative_path = EXCLUDED.relative_path,
				content_type = EXCLUDED.content_type,
				release_tag = EXCLUDED.release_tag,
				release_id = EXCLUDED.release_id,
				channels = EXCLUDED.channels,
				signature_of = EXCLUDED.signature_of,
				is_signature = EXCLUDED.is_signature,
				state = $12,
				revoked = FALSE,
				revoked_at = NULL,
				updated_at = EXCLUDED.updated_at
			RETURNING `+blobColumns,
			in.Version, sb.Filename, sb.SizeBytes, sb.SHA256, sb.RelativePath, sb.ContentType,
			releaseTag, releaseID, channelsJSON, signatureOf, sb.IsSignature,
			StateStored, createdAt, now,
		)
		b, err := scanBlob(row)
		if err != nil {
			return nil, fmt.Errorf("upsert blob %s: %w", sb.Filename, err)
		}
		out = append(out, b)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit stage: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) RegisterPrunedBlobs(ctx context.Context, in StageInput, revoked bool, now time.Time) (int, int, error) {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	registered, existing := 0, 0
	for _, sb := range in.Blobs {
		channels := mergeChannels(nil, in.Channels)
		if channels == nil {
			channels = []string{}
		}
		channelsJSON, err := json.Marshal(channels)
		if err != nil {
			return 0, 0, fmt.Errorf("encode channels: %w", err)
		}
		var signatureOf *string
		if sb.SignatureOf != nil {
			v := *sb.SignatureOf
			signatureOf = &v
		}
		var revokedAt *time.Time
		if revoked {
			at := now
			revokedAt = &at
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO assets.blobs (
				version, filename, size_bytes, sha256, relative_path, content_type,
				release_tag, release_id, channels, signature_of, is_signature,
				state, revoked, revoked_at, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT (version, filename) DO NOTHING`,
			in.Version, sb.Filename, sb.SizeBytes, sb.SHA256, sb.RelativePath, sb.ContentType,
			in.ReleaseTag, in.ReleaseID, channelsJSON, signatureOf, sb.IsSignature,
			StatePruned, revoked, revokedAt, now, now,
		)
		if err != nil {
			return 0, 0, fmt.Errorf("register pruned blob %s: %w", sb.Filename, err)
		}
		if tag.RowsAffected() == 1 {
			registered++
		} else {
			existing++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("commit register pruned: %w", err)
	}
	return registered, existing, nil
}

func (s *PostgresStore) MarkVersionRevoked(ctx context.Context, version string, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assets.blobs
		SET revoked = TRUE,
		    revoked_at = COALESCE(revoked_at, $2),
		    updated_at = $2
		WHERE version = $1`, version, now.UTC())
	if err != nil {
		return 0, fmt.Errorf("revoke version: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (s *PostgresStore) MarkVersionRestored(ctx context.Context, version string, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assets.blobs
		SET revoked = FALSE,
		    revoked_at = NULL,
		    updated_at = $2
		WHERE version = $1`, version, now.UTC())
	if err != nil {
		return 0, fmt.Errorf("restore version: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (s *PostgresStore) MarkPruned(ctx context.Context, version, filename string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assets.blobs
		SET state = $3, updated_at = $4
		WHERE version = $1 AND filename = $2`, version, filename, StatePruned, now.UTC())
	if err != nil {
		return fmt.Errorf("mark blob pruned: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) DeleteVersion(ctx context.Context, version string) ([]Blob, error) {
	rows, err := s.pool.Query(ctx, `DELETE FROM assets.blobs WHERE version = $1 RETURNING `+blobColumns, version)
	if err != nil {
		return nil, fmt.Errorf("delete version blobs: %w", err)
	}
	defer rows.Close()
	removed := make([]Blob, 0)
	for rows.Next() {
		b, err := scanBlob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan deleted blob: %w", err)
		}
		removed = append(removed, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("delete version blobs: %w", err)
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i].Filename < removed[j].Filename })
	return removed, nil
}
