// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const articleColumns = `id, lang, source_url, source_title, author, image_url, source_published_at,
	source_hash, title, summary, body_html, disclosure, translation::text, revision, status,
	published_at, updated_at, withdrawn_at, withdraw_reason`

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

// Ping verifies database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Close releases the database pool.
func (s *PostgresStore) Close() {
	s.pool.Close()
}

// PublishArticle implements Store inside a single transaction. A
// transaction-scoped advisory lock keyed by (id, lang) serializes concurrent
// publishers even when the row does not exist yet; the row is also locked with
// FOR UPDATE when present.
func (s *PostgresStore) PublishArticle(ctx context.Context, in PublishInput, now time.Time) (PublishOutcome, error) {
	outcome := PublishOutcome{}
	err := s.withArticleTx(ctx, in.ID, in.Lang, func(tx pgx.Tx) error {
		current, err := loadArticleForUpdate(ctx, tx, in.ID, in.Lang)
		if err != nil {
			return err
		}
		article, snapshot, change, changed, changeKind := planPublish(current, in, now)
		if !changed {
			outcome = PublishOutcome{Article: domain.CloneArticle(article), Changed: false}
			return nil
		}
		if current == nil {
			if err := insertArticle(ctx, tx, article); err != nil {
				return err
			}
		} else {
			if err := updateArticle(ctx, tx, article); err != nil {
				return err
			}
		}
		if err := insertSnapshot(ctx, tx, snapshot); err != nil {
			return err
		}
		if _, err := insertChange(ctx, tx, change); err != nil {
			return err
		}
		outcome = PublishOutcome{Article: domain.CloneArticle(article), Changed: true, ChangeKind: changeKind}
		return nil
	})
	if err != nil {
		return PublishOutcome{}, err
	}
	return outcome, nil
}

// WithdrawArticle implements Store.
func (s *PostgresStore) WithdrawArticle(ctx context.Context, id, lang, reason string, expectedRevision *int, now time.Time) (WithdrawOutcome, error) {
	outcome := WithdrawOutcome{}
	err := s.withArticleTx(ctx, id, lang, func(tx pgx.Tx) error {
		current, err := loadArticleForUpdate(ctx, tx, id, lang)
		if err != nil {
			return err
		}
		if current == nil {
			return ErrNotFound
		}
		article, snapshot, change, changed, err := planWithdraw(*current, reason, expectedRevision, now)
		if err != nil {
			return err
		}
		if !changed {
			outcome = WithdrawOutcome{Article: domain.CloneArticle(article), Changed: false}
			return nil
		}
		if err := updateWithdrawState(ctx, tx, article); err != nil {
			return err
		}
		if err := insertSnapshot(ctx, tx, snapshot); err != nil {
			return err
		}
		if _, err := insertChange(ctx, tx, change); err != nil {
			return err
		}
		outcome = WithdrawOutcome{Article: domain.CloneArticle(article), Changed: true}
		return nil
	})
	if err != nil {
		return WithdrawOutcome{}, err
	}
	return outcome, nil
}

// RestoreRevision implements Store.
func (s *PostgresStore) RestoreRevision(ctx context.Context, id, lang string, revision int, now time.Time) (PublishOutcome, error) {
	outcome := PublishOutcome{}
	err := s.withArticleTx(ctx, id, lang, func(tx pgx.Tx) error {
		current, err := loadArticleForUpdate(ctx, tx, id, lang)
		if err != nil {
			return err
		}
		if current == nil {
			return ErrNotFound
		}
		target, err := loadRevision(ctx, tx, id, lang, revision)
		if err != nil {
			return err
		}
		article, snapshot, change, changed, changeKind := planRestore(*current, target, now)
		if !changed {
			outcome = PublishOutcome{Article: domain.CloneArticle(article), Changed: false}
			return nil
		}
		if err := updateRestoredContent(ctx, tx, article); err != nil {
			return err
		}
		if err := insertSnapshot(ctx, tx, snapshot); err != nil {
			return err
		}
		if _, err := insertChange(ctx, tx, change); err != nil {
			return err
		}
		outcome = PublishOutcome{Article: domain.CloneArticle(article), Changed: true, ChangeKind: changeKind}
		return nil
	})
	if err != nil {
		return PublishOutcome{}, err
	}
	return outcome, nil
}

// GetArticle implements Store.
func (s *PostgresStore) GetArticle(ctx context.Context, id, lang string) (domain.Article, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+articleColumns+` FROM news.articles WHERE id = $1 AND lang = $2`, id, lang)
	article, err := scanArticle(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Article{}, ErrNotFound
	}
	if err != nil {
		return domain.Article{}, err
	}
	return article, nil
}

// ListPublished implements Store.
func (s *PostgresStore) ListPublished(ctx context.Context, lang string, limit int, after *domain.Cursor) ([]domain.Article, error) {
	args := []any{lang}
	where := `lang = $1 AND status = 'published'`
	if after != nil {
		where += ` AND (published_at, id) < ($2, $3)`
		args = append(args, after.PublishedAt.UTC(), after.ID)
	}
	args = append(args, limit)
	query := fmt.Sprintf(`SELECT %s FROM news.articles WHERE %s ORDER BY published_at DESC, id DESC LIMIT $%d`,
		articleColumns, where, len(args))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.Article, 0)
	for rows.Next() {
		article, err := scanArticle(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, article)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// ListChanges implements Store.
func (s *PostgresStore) ListChanges(ctx context.Context, lang string, since time.Time, limit int) ([]domain.NewsChange, error) {
	rows, err := s.pool.Query(ctx, `SELECT seq, article_id, lang, revision, change_kind, changed_at
		FROM news.news_changes
		WHERE lang = $1 AND changed_at > $2
		ORDER BY changed_at ASC, seq ASC
		LIMIT $3`, lang, since.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changes := make([]domain.NewsChange, 0)
	for rows.Next() {
		var c domain.NewsChange
		if err := rows.Scan(&c.Seq, &c.ArticleID, &c.Lang, &c.Revision, &c.ChangeKind, &c.ChangedAt); err != nil {
			return nil, err
		}
		c.ChangedAt = c.ChangedAt.UTC()
		changes = append(changes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return changes, nil
}

func (s *PostgresStore) withArticleTx(ctx context.Context, id, lang string, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, "news-article:"+id+"\x1f"+lang); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func loadArticleForUpdate(ctx context.Context, tx pgx.Tx, id, lang string) (*domain.Article, error) {
	row := tx.QueryRow(ctx, `SELECT `+articleColumns+` FROM news.articles WHERE id = $1 AND lang = $2 FOR UPDATE`, id, lang)
	article, err := scanArticle(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &article, nil
}

func loadRevision(ctx context.Context, tx pgx.Tx, id, lang string, revision int) (domain.ArticleRevision, error) {
	row := tx.QueryRow(ctx, `SELECT id, lang, revision, title, summary, body_html, source_hash,
		translation::text, status, created_at
		FROM news.article_revisions WHERE id = $1 AND lang = $2 AND revision = $3`, id, lang, revision)
	var rev domain.ArticleRevision
	var translationRaw string
	err := row.Scan(&rev.ID, &rev.Lang, &rev.Revision, &rev.Title, &rev.Summary, &rev.BodyHTML,
		&rev.SourceHash, &translationRaw, &rev.Status, &rev.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ArticleRevision{}, ErrRevisionNotFound
	}
	if err != nil {
		return domain.ArticleRevision{}, err
	}
	if err := json.Unmarshal([]byte(translationRaw), &rev.Translation); err != nil {
		return domain.ArticleRevision{}, fmt.Errorf("decode translation: %w", err)
	}
	rev.CreatedAt = rev.CreatedAt.UTC()
	rev.Translation.TranslatedAt = rev.Translation.TranslatedAt.UTC()
	return rev, nil
}

func scanArticle(scanner interface{ Scan(...any) error }) (domain.Article, error) {
	var a domain.Article
	var imageURL, withdrawReason sql.NullString
	var withdrawnAt sql.NullTime
	var translationRaw string
	err := scanner.Scan(
		&a.ID, &a.Lang, &a.SourceURL, &a.SourceTitle, &a.Author, &imageURL,
		&a.SourcePublishedAt, &a.SourceHash, &a.Title, &a.Summary, &a.BodyHTML,
		&a.Disclosure, &translationRaw, &a.Revision, &a.Status, &a.PublishedAt,
		&a.UpdatedAt, &withdrawnAt, &withdrawReason,
	)
	if err != nil {
		return domain.Article{}, err
	}
	if imageURL.Valid {
		v := imageURL.String
		a.ImageURL = &v
	}
	if withdrawnAt.Valid {
		t := withdrawnAt.Time.UTC()
		a.WithdrawnAt = &t
	}
	if withdrawReason.Valid {
		v := withdrawReason.String
		a.WithdrawReason = &v
	}
	if err := json.Unmarshal([]byte(translationRaw), &a.Translation); err != nil {
		return domain.Article{}, fmt.Errorf("decode translation: %w", err)
	}
	a.SourcePublishedAt = a.SourcePublishedAt.UTC()
	a.PublishedAt = a.PublishedAt.UTC()
	a.UpdatedAt = a.UpdatedAt.UTC()
	a.Translation.TranslatedAt = a.Translation.TranslatedAt.UTC()
	return a, nil
}

func translationParam(t domain.Translation) (string, error) {
	raw, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("marshal translation: %w", err)
	}
	return string(raw), nil
}

func insertArticle(ctx context.Context, tx pgx.Tx, a domain.Article) error {
	translation, err := translationParam(a.Translation)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO news.articles
		(id, lang, source_url, source_title, author, image_url, source_published_at,
		 source_hash, title, summary, body_html, disclosure, translation, revision,
		 status, published_at, updated_at, withdrawn_at, withdraw_reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14,$15,$16,$17,$18,$19)`,
		a.ID, a.Lang, a.SourceURL, a.SourceTitle, a.Author, nullableString(a.ImageURL), a.SourcePublishedAt,
		a.SourceHash, a.Title, a.Summary, a.BodyHTML, a.Disclosure, translation, a.Revision,
		a.Status, a.PublishedAt, a.UpdatedAt, nullableTime(a.WithdrawnAt), nullableString(a.WithdrawReason))
	return err
}

func updateArticle(ctx context.Context, tx pgx.Tx, a domain.Article) error {
	translation, err := translationParam(a.Translation)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE news.articles SET
		source_url = $3, source_title = $4, author = $5, image_url = $6,
		source_published_at = $7, source_hash = $8, title = $9, summary = $10,
		body_html = $11, disclosure = $12, translation = $13::jsonb, revision = $14,
		status = $15, published_at = $16, updated_at = $17, withdrawn_at = $18,
		withdraw_reason = $19
		WHERE id = $1 AND lang = $2`,
		a.ID, a.Lang, a.SourceURL, a.SourceTitle, a.Author, nullableString(a.ImageURL), a.SourcePublishedAt,
		a.SourceHash, a.Title, a.Summary, a.BodyHTML, a.Disclosure, translation, a.Revision,
		a.Status, a.PublishedAt, a.UpdatedAt, nullableTime(a.WithdrawnAt), nullableString(a.WithdrawReason))
	return err
}

func updateWithdrawState(ctx context.Context, tx pgx.Tx, a domain.Article) error {
	_, err := tx.Exec(ctx, `UPDATE news.articles SET
		status = $3, revision = $4, updated_at = $5, withdrawn_at = $6, withdraw_reason = $7
		WHERE id = $1 AND lang = $2`,
		a.ID, a.Lang, a.Status, a.Revision, a.UpdatedAt, nullableTime(a.WithdrawnAt), nullableString(a.WithdrawReason))
	return err
}

func updateRestoredContent(ctx context.Context, tx pgx.Tx, a domain.Article) error {
	translation, err := translationParam(a.Translation)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE news.articles SET
		title = $3, summary = $4, body_html = $5, source_hash = $6, translation = $7::jsonb,
		revision = $8, status = $9, updated_at = $10, withdrawn_at = $11, withdraw_reason = $12
		WHERE id = $1 AND lang = $2`,
		a.ID, a.Lang, a.Title, a.Summary, a.BodyHTML, a.SourceHash, translation,
		a.Revision, a.Status, a.UpdatedAt, nullableTime(a.WithdrawnAt), nullableString(a.WithdrawReason))
	return err
}

func insertSnapshot(ctx context.Context, tx pgx.Tx, rev domain.ArticleRevision) error {
	translation, err := translationParam(rev.Translation)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO news.article_revisions
		(id, lang, revision, title, summary, body_html, source_hash, translation, status, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10)`,
		rev.ID, rev.Lang, rev.Revision, rev.Title, rev.Summary, rev.BodyHTML,
		rev.SourceHash, translation, rev.Status, rev.CreatedAt)
	return err
}

func insertChange(ctx context.Context, tx pgx.Tx, change *domain.NewsChange) (int64, error) {
	var seq int64
	err := tx.QueryRow(ctx, `INSERT INTO news.news_changes
		(article_id, lang, revision, change_kind, changed_at)
		VALUES ($1,$2,$3,$4,$5) RETURNING seq`,
		change.ArticleID, change.Lang, change.Revision, change.ChangeKind, change.ChangedAt.UTC()).Scan(&seq)
	return seq, err
}

var _ Store = (*PostgresStore)(nil)

func nullableString(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullableTime(v *time.Time) any {
	if v == nil {
		return nil
	}
	return v.UTC()
}
