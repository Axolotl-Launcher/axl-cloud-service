// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
)

// planPublish computes the next article state and the rows to write for a
// publish call. The logic is shared by MemoryStore and PostgresStore so both
// implementations expose identical revision and idempotency semantics.
//
// Rules:
//   - No existing row: revision 1, status published, change kind published,
//     published_at = input.PublishedAt or now.
//   - Existing row with the same source_hash: no-op (changed=false); works for
//     published and withdrawn rows alike.
//   - Existing published row with a new source_hash: revision+1, status
//     published, change kind updated, published_at preserved.
//   - Existing withdrawn row with a new source_hash: revision+1, status
//     published, change kind published, published_at = input.PublishedAt or
//     now, withdrawal metadata cleared.
func planPublish(current *domain.Article, in PublishInput, now time.Time) (domain.Article, domain.ArticleRevision, *domain.NewsChange, bool, string) {
	now = now.UTC()
	if current != nil && in.SourceHash == current.SourceHash {
		return domain.CloneArticle(*current), domain.ArticleRevision{}, nil, false, ""
	}

	var article domain.Article
	changeKind := domain.ChangeKindPublished
	if current == nil {
		publishedAt := now
		if in.PublishedAt != nil {
			publishedAt = in.PublishedAt.UTC()
		}
		article = domain.Article{
			ID:                in.ID,
			Lang:              in.Lang,
			SourceURL:         in.SourceURL,
			SourceTitle:       in.SourceTitle,
			Author:            in.Author,
			ImageURL:          cloneStringPtr(in.ImageURL),
			SourcePublishedAt: in.SourcePublishedAt.UTC(),
			SourceHash:        in.SourceHash,
			Title:             in.Title,
			Summary:           in.Summary,
			BodyHTML:          in.BodyHTML,
			Disclosure:        in.Disclosure,
			Translation:       normalizeTranslation(in.Translation),
			Revision:          1,
			Status:            domain.StatusPublished,
			PublishedAt:       publishedAt,
			UpdatedAt:         now,
		}
	} else {
		article = domain.CloneArticle(*current)
		article.SourceURL = in.SourceURL
		article.SourceTitle = in.SourceTitle
		article.Author = in.Author
		article.ImageURL = cloneStringPtr(in.ImageURL)
		article.SourcePublishedAt = in.SourcePublishedAt.UTC()
		article.SourceHash = in.SourceHash
		article.Title = in.Title
		article.Summary = in.Summary
		article.BodyHTML = in.BodyHTML
		article.Disclosure = in.Disclosure
		article.Translation = normalizeTranslation(in.Translation)
		article.Revision = current.Revision + 1
		article.Status = domain.StatusPublished
		article.UpdatedAt = now
		article.WithdrawnAt = nil
		article.WithdrawReason = nil
		if current.Status == domain.StatusWithdrawn {
			changeKind = domain.ChangeKindPublished
			publishedAt := now
			if in.PublishedAt != nil {
				publishedAt = in.PublishedAt.UTC()
			}
			article.PublishedAt = publishedAt
		} else {
			changeKind = domain.ChangeKindUpdated
			article.PublishedAt = current.PublishedAt.UTC()
		}
	}

	snapshot := domain.ArticleRevision{
		ID:          article.ID,
		Lang:        article.Lang,
		Revision:    article.Revision,
		Title:       article.Title,
		Summary:     article.Summary,
		BodyHTML:    article.BodyHTML,
		SourceHash:  article.SourceHash,
		Translation: article.Translation,
		Status:      article.Status,
		CreatedAt:   now,
	}
	change := &domain.NewsChange{
		ArticleID:  article.ID,
		Lang:       article.Lang,
		Revision:   article.Revision,
		ChangeKind: changeKind,
		ChangedAt:  now,
	}
	return article, snapshot, change, true, changeKind
}

// planWithdraw computes the withdrawn state and rows to write for a withdraw
// call. Withdrawing increments the revision and stores a withdrawn snapshot.
func planWithdraw(current domain.Article, reason string, expectedRevision *int, now time.Time) (domain.Article, domain.ArticleRevision, *domain.NewsChange, bool, error) {
	if expectedRevision != nil && *expectedRevision != current.Revision {
		return domain.Article{}, domain.ArticleRevision{}, nil, false, &RevisionConflictError{Current: current.Revision}
	}
	if current.Status == domain.StatusWithdrawn {
		return domain.CloneArticle(current), domain.ArticleRevision{}, nil, false, nil
	}
	now = now.UTC()
	article := domain.CloneArticle(current)
	article.Status = domain.StatusWithdrawn
	article.Revision = current.Revision + 1
	article.UpdatedAt = now
	withdrawnAt := now
	article.WithdrawnAt = &withdrawnAt
	if reason != "" {
		r := reason
		article.WithdrawReason = &r
	} else {
		article.WithdrawReason = nil
	}
	snapshot := domain.ArticleRevision{
		ID:          article.ID,
		Lang:        article.Lang,
		Revision:    article.Revision,
		Title:       article.Title,
		Summary:     article.Summary,
		BodyHTML:    article.BodyHTML,
		SourceHash:  article.SourceHash,
		Translation: article.Translation,
		Status:      article.Status,
		CreatedAt:   now,
	}
	change := &domain.NewsChange{
		ArticleID:  article.ID,
		Lang:       article.Lang,
		Revision:   article.Revision,
		ChangeKind: domain.ChangeKindWithdrawn,
		ChangedAt:  now,
	}
	return article, snapshot, change, true, nil
}

// planRestore rolls back the localized content fields (title, summary,
// body_html, source_hash, translation) to a stored snapshot as a new revision.
// Source metadata that is not part of the snapshot (URLs, author, source
// publication time, disclosure) stays at the current value.
func planRestore(current domain.Article, target domain.ArticleRevision, now time.Time) (domain.Article, domain.ArticleRevision, *domain.NewsChange, bool, string) {
	now = now.UTC()
	if target.Revision == current.Revision && current.Status == domain.StatusPublished {
		return domain.CloneArticle(current), domain.ArticleRevision{}, nil, false, ""
	}
	article := domain.CloneArticle(current)
	article.Title = target.Title
	article.Summary = target.Summary
	article.BodyHTML = target.BodyHTML
	article.SourceHash = target.SourceHash
	article.Translation = normalizeTranslation(target.Translation)
	article.Revision = current.Revision + 1
	article.Status = domain.StatusPublished
	article.UpdatedAt = now
	article.WithdrawnAt = nil
	article.WithdrawReason = nil
	changeKind := domain.ChangeKindUpdated
	if current.Status == domain.StatusWithdrawn {
		changeKind = domain.ChangeKindPublished
	}
	snapshot := domain.ArticleRevision{
		ID:          article.ID,
		Lang:        article.Lang,
		Revision:    article.Revision,
		Title:       article.Title,
		Summary:     article.Summary,
		BodyHTML:    article.BodyHTML,
		SourceHash:  article.SourceHash,
		Translation: article.Translation,
		Status:      article.Status,
		CreatedAt:   now,
	}
	change := &domain.NewsChange{
		ArticleID:  article.ID,
		Lang:       article.Lang,
		Revision:   article.Revision,
		ChangeKind: changeKind,
		ChangedAt:  now,
	}
	return article, snapshot, change, true, changeKind
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func normalizeTranslation(t domain.Translation) domain.Translation {
	t.Kind = domain.TranslationKindMachine
	t.TranslatedAt = t.TranslatedAt.UTC()
	return t
}
