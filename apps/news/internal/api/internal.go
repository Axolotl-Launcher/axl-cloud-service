// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

type publishResponse struct {
	ID          string    `json:"id"`
	Lang        string    `json:"lang"`
	Revision    int       `json:"revision"`
	Status      string    `json:"status"`
	Changed     bool      `json:"changed"`
	ChangeKind  string    `json:"change_kind,omitempty"`
	PublishedAt time.Time `json:"published_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type withdrawResponse struct {
	ID          string     `json:"id"`
	Lang        string     `json:"lang"`
	Status      string     `json:"status"`
	Revision    int        `json:"revision"`
	Changed     bool       `json:"changed"`
	WithdrawnAt *time.Time `json:"withdrawn_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type internalArticleResponse struct {
	ID                string             `json:"id"`
	Lang              string             `json:"lang"`
	SourceURL         string             `json:"source_url"`
	SourceTitle       string             `json:"source_title"`
	Author            string             `json:"author"`
	ImageURL          *string            `json:"image_url"`
	SourcePublishedAt time.Time          `json:"source_published_at"`
	SourceHash        string             `json:"source_hash"`
	Title             string             `json:"title"`
	Summary           string             `json:"summary"`
	BodyHTML          string             `json:"body_html"`
	Disclosure        string             `json:"disclosure"`
	Translation       MachineTranslation `json:"translation"`
	Revision          int                `json:"revision"`
	Status            string             `json:"status"`
	PublishedAt       time.Time          `json:"published_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
	WithdrawnAt       *time.Time         `json:"withdrawn_at"`
	WithdrawReason    *string            `json:"withdraw_reason"`
}

func (h *Handler) handlePublish(c *echo.Context) error {
	var req publishRequest
	if apiErr := readJSONBody(c, MaxInternalBodyBytes, &req, false); apiErr != nil {
		return apiErr
	}
	input, apiErr := validatePublishRequest(req, h.opts.DefaultLang)
	if apiErr != nil {
		return apiErr
	}
	outcome, err := h.store.PublishArticle(c.Request().Context(), input, h.now())
	if err != nil {
		return mapStoreError(err)
	}
	return writeJSON(c, http.StatusOK, publishResponse{
		ID:          outcome.Article.ID,
		Lang:        outcome.Article.Lang,
		Revision:    outcome.Article.Revision,
		Status:      outcome.Article.Status,
		Changed:     outcome.Changed,
		ChangeKind:  outcome.ChangeKind,
		PublishedAt: outcome.Article.PublishedAt.UTC(),
		UpdatedAt:   outcome.Article.UpdatedAt.UTC(),
	})
}

func (h *Handler) handleWithdraw(c *echo.Context) error {
	id := c.Param("id")
	if !domain.ValidID(id) {
		return servicekit.NotFound("not_found", "article not found")
	}
	var req withdrawRequest
	if apiErr := readJSONBody(c, 64*1024, &req, true); apiErr != nil {
		return apiErr
	}
	lang, apiErr := parseDefaultLang(req.Lang, h.opts.DefaultLang)
	if apiErr != nil {
		return apiErr
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > maxWithdrawReason {
		return invalidRequest("reason must be at most 1000 characters")
	}
	if req.Revision != nil && *req.Revision < 1 {
		return invalidRequest("revision must be a positive integer")
	}
	outcome, err := h.store.WithdrawArticle(c.Request().Context(), id, lang, reason, req.Revision, h.now())
	if err != nil {
		return mapStoreError(err)
	}
	return writeJSON(c, http.StatusOK, withdrawResponse{
		ID:          outcome.Article.ID,
		Lang:        outcome.Article.Lang,
		Status:      outcome.Article.Status,
		Revision:    outcome.Article.Revision,
		Changed:     outcome.Changed,
		WithdrawnAt: utcTimePtr(outcome.Article.WithdrawnAt),
		UpdatedAt:   outcome.Article.UpdatedAt.UTC(),
	})
}

func (h *Handler) handleRestore(c *echo.Context) error {
	id := c.Param("id")
	if !domain.ValidID(id) {
		return servicekit.NotFound("not_found", "article not found")
	}
	revision, err := strconv.Atoi(c.Param("revision"))
	if err != nil || revision < 1 {
		return invalidRequest("revision must be a positive integer")
	}
	var req restoreRequest
	if apiErr := readJSONBody(c, 64*1024, &req, true); apiErr != nil {
		return apiErr
	}
	rawLang := req.Lang
	if strings.TrimSpace(rawLang) == "" {
		rawLang = c.QueryParam("lang")
	}
	lang, apiErr := parseDefaultLang(rawLang, h.opts.DefaultLang)
	if apiErr != nil {
		return apiErr
	}
	outcome, err := h.store.RestoreRevision(c.Request().Context(), id, lang, revision, h.now())
	if err != nil {
		return mapStoreError(err)
	}
	return writeJSON(c, http.StatusOK, publishResponse{
		ID:          outcome.Article.ID,
		Lang:        outcome.Article.Lang,
		Revision:    outcome.Article.Revision,
		Status:      outcome.Article.Status,
		Changed:     outcome.Changed,
		ChangeKind:  outcome.ChangeKind,
		PublishedAt: outcome.Article.PublishedAt.UTC(),
		UpdatedAt:   outcome.Article.UpdatedAt.UTC(),
	})
}

func (h *Handler) handleGetInternalArticle(c *echo.Context) error {
	id := c.Param("id")
	if !domain.ValidID(id) {
		return servicekit.NotFound("not_found", "article not found")
	}
	lang := h.opts.DefaultLang
	if c.Request().URL.Query().Has("lang") {
		parsed, apiErr := parseLangQuery(c, h.opts.DefaultLang)
		if apiErr != nil {
			return apiErr
		}
		lang = parsed
	}
	article, err := h.store.GetArticle(c.Request().Context(), id, lang)
	if err != nil {
		return mapStoreError(err)
	}
	var imageURL *string
	if article.ImageURL != nil {
		v := *article.ImageURL
		imageURL = &v
	}
	return writeJSON(c, http.StatusOK, internalArticleResponse{
		ID:                article.ID,
		Lang:              article.Lang,
		SourceURL:         article.SourceURL,
		SourceTitle:       article.SourceTitle,
		Author:            article.Author,
		ImageURL:          imageURL,
		SourcePublishedAt: article.SourcePublishedAt.UTC(),
		SourceHash:        article.SourceHash,
		Title:             article.Title,
		Summary:           article.Summary,
		BodyHTML:          article.BodyHTML,
		Disclosure:        article.Disclosure,
		Translation:       translationFromDomain(article.Translation),
		Revision:          article.Revision,
		Status:            article.Status,
		PublishedAt:       article.PublishedAt.UTC(),
		UpdatedAt:         article.UpdatedAt.UTC(),
		WithdrawnAt:       utcTimePtr(article.WithdrawnAt),
		WithdrawReason:    article.WithdrawReason,
	})
}

func utcTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
