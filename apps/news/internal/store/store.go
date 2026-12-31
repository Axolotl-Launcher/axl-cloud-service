// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store contains the persistence interfaces and implementations for
// the news service: an in-memory store for tests and development and a
// PostgreSQL store using pgx with embedded goose migrations.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
)

// Store sentinel errors.
var (
	ErrNotFound         = errors.New("not found")
	ErrRevisionNotFound = errors.New("revision not found")
)

// RevisionConflictError reports that an expected revision did not match the
// current article revision.
type RevisionConflictError struct {
	Current int
}

func (e *RevisionConflictError) Error() string {
	return fmt.Sprintf("revision conflict: current revision is %d", e.Current)
}

// PublishInput is a fully validated article payload ready to be persisted.
type PublishInput struct {
	ID                string
	Lang              string
	SourceURL         string
	SourceTitle       string
	Author            string
	ImageURL          *string
	SourcePublishedAt time.Time
	SourceHash        string
	Title             string
	Summary           string
	BodyHTML          string
	Disclosure        string
	Translation       domain.Translation
	PublishedAt       *time.Time
}

// PublishOutcome is returned by PublishArticle and RestoreRevision.
type PublishOutcome struct {
	Article    domain.Article
	Changed    bool
	ChangeKind string
}

// WithdrawOutcome is returned by WithdrawArticle.
type WithdrawOutcome struct {
	Article domain.Article
	Changed bool
}

// Store is the persistence contract implemented by MemoryStore and
// PostgresStore. Both implementations expose identical semantics.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	// PublishArticle creates or updates an article revision atomically and
	// records a change feed entry when the source hash changed.
	PublishArticle(ctx context.Context, in PublishInput, now time.Time) (PublishOutcome, error)
	// WithdrawArticle marks an article withdrawn. Already withdrawn articles
	// are an idempotent no-op.
	WithdrawArticle(ctx context.Context, id, lang, reason string, expectedRevision *int, now time.Time) (WithdrawOutcome, error)
	// RestoreRevision creates a new published revision from a stored snapshot.
	RestoreRevision(ctx context.Context, id, lang string, revision int, now time.Time) (PublishOutcome, error)

	// GetArticle returns the current row including withdrawn articles.
	GetArticle(ctx context.Context, id, lang string) (domain.Article, error)
	// ListPublished returns up to limit published articles ordered by
	// published_at DESC, id DESC, strictly after the optional cursor.
	ListPublished(ctx context.Context, lang string, limit int, after *domain.Cursor) ([]domain.Article, error)
	// ListChanges returns up to limit change entries with changed_at strictly
	// after since, ordered by changed_at ASC, seq ASC.
	ListChanges(ctx context.Context, lang string, since time.Time, limit int) ([]domain.NewsChange, error)
}
