// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// MachineTranslation mirrors the MachineTranslation schema of news.v1.yaml.
type MachineTranslation struct {
	Kind          string    `json:"kind"`
	Provider      string    `json:"provider,omitempty"`
	Model         string    `json:"model,omitempty"`
	PromptVersion string    `json:"prompt_version,omitempty"`
	TranslatedAt  time.Time `json:"translated_at"`
}

// NewsItem mirrors the NewsItem schema of news.v1.yaml.
type NewsItem struct {
	ID          string             `json:"id"`
	Lang        string             `json:"lang"`
	Title       string             `json:"title"`
	Summary     string             `json:"summary"`
	Author      string             `json:"author"`
	SourceURL   string             `json:"source_url"`
	ImageURL    *string            `json:"image_url,omitempty"`
	PublishedAt time.Time          `json:"published_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Revision    int                `json:"revision"`
	Translation MachineTranslation `json:"translation"`
	Disclosure  string             `json:"disclosure"`
}

// NewsFeed mirrors the NewsFeed schema of news.v1.yaml.
type NewsFeed struct {
	Items      []NewsItem `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

// NewsSource mirrors the source attribution object of NewsArticle.
type NewsSource struct {
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	PublishedAt time.Time `json:"published_at"`
}

// NewsArticle mirrors the NewsArticle schema of news.v1.yaml.
type NewsArticle struct {
	NewsItem
	BodyHTML      string     `json:"body_html"`
	Source        NewsSource `json:"source"`
	LicenseNotice string     `json:"license_notice"`
}

// NewsChangeItem mirrors the NewsChange schema of news.v1.yaml.
type NewsChangeItem struct {
	ID         string    `json:"id"`
	Lang       string    `json:"lang"`
	Revision   int       `json:"revision"`
	ChangeKind string    `json:"change_kind"`
	ChangedAt  time.Time `json:"changed_at"`
}

// NewsChanges mirrors the NewsChanges schema of news.v1.yaml.
type NewsChanges struct {
	Changes   []NewsChangeItem `json:"changes"`
	NextSince string           `json:"next_since"`
}

func translationFromDomain(t domain.Translation) MachineTranslation {
	return MachineTranslation{
		Kind:          t.Kind,
		Provider:      t.Provider,
		Model:         t.Model,
		PromptVersion: t.PromptVersion,
		TranslatedAt:  t.TranslatedAt.UTC(),
	}
}

func newsItemFromArticle(a domain.Article) NewsItem {
	var imageURL *string
	if a.ImageURL != nil {
		v := *a.ImageURL
		imageURL = &v
	}
	return NewsItem{
		ID:          a.ID,
		Lang:        a.Lang,
		Title:       a.Title,
		Summary:     a.Summary,
		Author:      a.Author,
		SourceURL:   a.SourceURL,
		ImageURL:    imageURL,
		PublishedAt: a.PublishedAt.UTC(),
		UpdatedAt:   a.UpdatedAt.UTC(),
		Revision:    a.Revision,
		Translation: translationFromDomain(a.Translation),
		Disclosure:  a.Disclosure,
	}
}

type feedCursorPayload struct {
	PublishedAt string `json:"published_at"`
	ID          string `json:"id"`
}

func encodeCursor(publishedAt time.Time, id string) string {
	raw, _ := json.Marshal(feedCursorPayload{
		PublishedAt: publishedAt.UTC().Format(time.RFC3339Nano),
		ID:          id,
	})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(raw string) (*domain.Cursor, *servicekit.APIError) {
	if len(raw) > 512 {
		return nil, invalidRequest("cursor is too long")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, invalidRequest("cursor is malformed")
	}
	var payload feedCursorPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, invalidRequest("cursor is malformed")
	}
	if !domain.ValidID(payload.ID) {
		return nil, invalidRequest("cursor is malformed")
	}
	publishedAt, err := time.Parse(time.RFC3339Nano, payload.PublishedAt)
	if err != nil {
		return nil, invalidRequest("cursor is malformed")
	}
	return &domain.Cursor{PublishedAt: publishedAt.UTC(), ID: payload.ID}, nil
}

func (h *Handler) handleFeed(c *echo.Context) error {
	lang, apiErr := parseLangQuery(c, h.opts.DefaultLang)
	if apiErr != nil {
		return apiErr
	}
	limit, apiErr := parseLimitQuery(c, DefaultFeedLimit, MaxFeedLimit)
	if apiErr != nil {
		return apiErr
	}
	var cursor *domain.Cursor
	if raw := strings.TrimSpace(c.Request().URL.Query().Get("cursor")); raw != "" {
		cursor, apiErr = decodeCursor(raw)
		if apiErr != nil {
			return apiErr
		}
	}
	ctx := c.Request().Context()
	items, err := h.store.ListPublished(ctx, lang, limit+1, cursor)
	if err != nil {
		return mapStoreError(err)
	}
	var nextCursor *string
	if len(items) > limit {
		items = items[:limit]
		next := encodeCursor(items[len(items)-1].PublishedAt, items[len(items)-1].ID)
		nextCursor = &next
	}
	out := make([]NewsItem, 0, len(items))
	for _, article := range items {
		out = append(out, newsItemFromArticle(article))
	}
	return writeCacheableJSON(c, FeedCacheControl, NewsFeed{Items: out, NextCursor: nextCursor})
}

func (h *Handler) handleArticle(c *echo.Context) error {
	lang, apiErr := parseLangQuery(c, h.opts.DefaultLang)
	if apiErr != nil {
		return apiErr
	}
	id := c.Param("id")
	if !domain.ValidID(id) {
		return servicekit.NotFound("not_found", "article not found")
	}
	article, err := h.store.GetArticle(c.Request().Context(), id, lang)
	if errors.Is(err, store.ErrNotFound) {
		return servicekit.NotFound("not_found", "article not found")
	}
	if err != nil {
		return mapStoreError(err)
	}
	if article.Status != domain.StatusPublished {
		return servicekit.NotFound("not_found", "article not found")
	}
	resp := NewsArticle{
		NewsItem: newsItemFromArticle(article),
		BodyHTML: article.BodyHTML,
		Source: NewsSource{
			URL:         article.SourceURL,
			Title:       article.SourceTitle,
			PublishedAt: article.SourcePublishedAt.UTC(),
		},
		LicenseNotice: domain.LicenseNotice(article.SourceURL, article.Disclosure),
	}
	return writeCacheableJSON(c, FeedCacheControl, resp)
}

func (h *Handler) handleChanges(c *echo.Context) error {
	lang, apiErr := parseLangQuery(c, h.opts.DefaultLang)
	if apiErr != nil {
		return apiErr
	}
	q := c.Request().URL.Query()
	if !q.Has("since") {
		return invalidRequest("since is required")
	}
	rawSince := strings.TrimSpace(q.Get("since"))
	if rawSince == "" {
		return invalidRequest("since is required")
	}
	since, err := time.Parse(time.RFC3339, rawSince)
	if err != nil {
		return invalidRequest("since must be an RFC 3339 date-time")
	}
	since = since.UTC()
	limit, apiErr := parseLimitQuery(c, DefaultChangesLimit, MaxChangesLimit)
	if apiErr != nil {
		return apiErr
	}
	changes, err := h.store.ListChanges(c.Request().Context(), lang, since, limit)
	if err != nil {
		return mapStoreError(err)
	}
	out := make([]NewsChangeItem, 0, len(changes))
	nextSince := since
	for _, ch := range changes {
		out = append(out, NewsChangeItem{
			ID:         ch.ArticleID,
			Lang:       ch.Lang,
			Revision:   ch.Revision,
			ChangeKind: ch.ChangeKind,
			ChangedAt:  ch.ChangedAt.UTC(),
		})
		if ch.ChangedAt.After(nextSince) {
			nextSince = ch.ChangedAt.UTC()
		}
	}
	return writeCacheableJSON(c, ChangesCacheControl, NewsChanges{
		Changes:   out,
		NextSince: nextSince.UTC().Format(time.RFC3339Nano),
	})
}
