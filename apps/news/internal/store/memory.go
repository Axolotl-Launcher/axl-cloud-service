// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
)

type articleKey struct {
	ID   string
	Lang string
}

// MemoryStore is a concurrency-safe in-memory Store used for tests and local
// development when DATABASE_URL is not configured.
type MemoryStore struct {
	mu        sync.Mutex
	articles  map[articleKey]domain.Article
	revisions map[articleKey]map[int]domain.ArticleRevision
	changes   []domain.NewsChange
	nextSeq   int64
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		articles:  map[articleKey]domain.Article{},
		revisions: map[articleKey]map[int]domain.ArticleRevision{},
		nextSeq:   1,
	}
}

// Ping always succeeds for the in-memory store.
func (s *MemoryStore) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// Close is a no-op for the in-memory store.
func (s *MemoryStore) Close() {}

// PublishArticle implements Store.
func (s *MemoryStore) PublishArticle(ctx context.Context, in PublishInput, now time.Time) (PublishOutcome, error) {
	if err := ctx.Err(); err != nil {
		return PublishOutcome{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := articleKey{ID: in.ID, Lang: in.Lang}
	var current *domain.Article
	if existing, ok := s.articles[key]; ok {
		current = &existing
	}
	article, snapshot, change, changed, changeKind := planPublish(current, in, now)
	if !changed {
		return PublishOutcome{Article: domain.CloneArticle(article), Changed: false}, nil
	}
	s.articles[key] = domain.CloneArticle(article)
	s.recordSnapshot(key, snapshot)
	s.appendChangeLocked(change)
	return PublishOutcome{Article: domain.CloneArticle(article), Changed: true, ChangeKind: changeKind}, nil
}

// WithdrawArticle implements Store.
func (s *MemoryStore) WithdrawArticle(ctx context.Context, id, lang, reason string, expectedRevision *int, now time.Time) (WithdrawOutcome, error) {
	if err := ctx.Err(); err != nil {
		return WithdrawOutcome{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := articleKey{ID: id, Lang: lang}
	current, ok := s.articles[key]
	if !ok {
		return WithdrawOutcome{}, ErrNotFound
	}
	article, snapshot, change, changed, err := planWithdraw(current, reason, expectedRevision, now)
	if err != nil {
		return WithdrawOutcome{}, err
	}
	if !changed {
		return WithdrawOutcome{Article: domain.CloneArticle(article), Changed: false}, nil
	}
	s.articles[key] = domain.CloneArticle(article)
	s.recordSnapshot(key, snapshot)
	s.appendChangeLocked(change)
	return WithdrawOutcome{Article: domain.CloneArticle(article), Changed: true}, nil
}

// RestoreRevision implements Store.
func (s *MemoryStore) RestoreRevision(ctx context.Context, id, lang string, revision int, now time.Time) (PublishOutcome, error) {
	if err := ctx.Err(); err != nil {
		return PublishOutcome{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := articleKey{ID: id, Lang: lang}
	current, ok := s.articles[key]
	if !ok {
		return PublishOutcome{}, ErrNotFound
	}
	target, ok := s.revisions[key][revision]
	if !ok {
		return PublishOutcome{}, ErrRevisionNotFound
	}
	article, snapshot, change, changed, changeKind := planRestore(current, target, now)
	if !changed {
		return PublishOutcome{Article: domain.CloneArticle(article), Changed: false}, nil
	}
	s.articles[key] = domain.CloneArticle(article)
	s.recordSnapshot(key, snapshot)
	s.appendChangeLocked(change)
	return PublishOutcome{Article: domain.CloneArticle(article), Changed: true, ChangeKind: changeKind}, nil
}

// GetArticle implements Store.
func (s *MemoryStore) GetArticle(ctx context.Context, id, lang string) (domain.Article, error) {
	if err := ctx.Err(); err != nil {
		return domain.Article{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	article, ok := s.articles[articleKey{ID: id, Lang: lang}]
	if !ok {
		return domain.Article{}, ErrNotFound
	}
	return domain.CloneArticle(article), nil
}

// ListPublished implements Store.
func (s *MemoryStore) ListPublished(ctx context.Context, lang string, limit int, after *domain.Cursor) ([]domain.Article, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	items := make([]domain.Article, 0)
	for _, a := range s.articles {
		if a.Lang != lang || a.Status != domain.StatusPublished {
			continue
		}
		if after != nil {
			if a.PublishedAt.After(after.PublishedAt) {
				continue
			}
			if a.PublishedAt.Equal(after.PublishedAt) && a.ID >= after.ID {
				continue
			}
		}
		items = append(items, domain.CloneArticle(a))
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].PublishedAt.Equal(items[j].PublishedAt) {
			return items[i].PublishedAt.After(items[j].PublishedAt)
		}
		return items[i].ID > items[j].ID
	})
	if limit >= 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// ListChanges implements Store.
func (s *MemoryStore) ListChanges(ctx context.Context, lang string, since time.Time, limit int) ([]domain.NewsChange, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	since = since.UTC()
	out := make([]domain.NewsChange, 0)
	for _, c := range s.changes {
		if c.Lang != lang || !c.ChangedAt.After(since) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ChangedAt.Equal(out[j].ChangedAt) {
			return out[i].ChangedAt.Before(out[j].ChangedAt)
		}
		return out[i].Seq < out[j].Seq
	})
	if limit >= 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryStore) recordSnapshot(key articleKey, snapshot domain.ArticleRevision) {
	byRevision := s.revisions[key]
	if byRevision == nil {
		byRevision = map[int]domain.ArticleRevision{}
		s.revisions[key] = byRevision
	}
	byRevision[snapshot.Revision] = snapshot
}

func (s *MemoryStore) appendChangeLocked(change *domain.NewsChange) {
	c := *change
	c.Seq = s.nextSeq
	s.nextSeq++
	s.changes = append(s.changes, c)
}

var _ Store = (*MemoryStore)(nil)
