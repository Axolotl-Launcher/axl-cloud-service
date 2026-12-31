// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// Public API limits (from packages/contracts/spec/news.v1.yaml).
const (
	DefaultFeedLimit    = 24
	MaxFeedLimit        = 50
	DefaultChangesLimit = 50
	MaxChangesLimit     = 200
)

// Internal publish limits.
const (
	MaxBodyHTMLBytes = 2 * 1024 * 1024
	// MaxInternalBodyBytes leaves headroom over MaxBodyHTMLBytes for JSON
	// escaping and the remaining article metadata.
	MaxInternalBodyBytes = 8 * 1024 * 1024
	maxTitleRunes        = 300
	maxSummaryRunes      = 1000
	maxSourceTitleRunes  = 500
	maxAuthorRunes       = 300
	maxDisclosureRunes   = 2000
	maxURLBytes          = 2048
	maxWithdrawReason    = 1000
)

var sourceHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type publishRequest struct {
	Article    *publishArticleRequest `json:"article"`
	ChangeKind string                 `json:"change_kind"`
}

type publishArticleRequest struct {
	ID                string              `json:"id"`
	Lang              string              `json:"lang"`
	SourceURL         string              `json:"source_url"`
	SourceTitle       string              `json:"source_title"`
	Author            string              `json:"author"`
	ImageURL          *string             `json:"image_url"`
	SourcePublishedAt string              `json:"source_published_at"`
	SourceHash        string              `json:"source_hash"`
	Title             string              `json:"title"`
	Summary           string              `json:"summary"`
	BodyHTML          string              `json:"body_html"`
	Disclosure        string              `json:"disclosure"`
	Translation       *translationRequest `json:"translation"`
	PublishedAt       string              `json:"published_at"`
}

type translationRequest struct {
	Kind          string `json:"kind"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
	TranslatedAt  string `json:"translated_at"`
}

type withdrawRequest struct {
	Lang     string `json:"lang"`
	Reason   string `json:"reason"`
	Revision *int   `json:"revision"`
}

type restoreRequest struct {
	Lang string `json:"lang"`
}

func invalidRequest(message string) *servicekit.APIError {
	return servicekit.BadRequest("invalid_request", message)
}

func validateChangeKind(raw string) *servicekit.APIError {
	switch strings.TrimSpace(raw) {
	case "", domain.ChangeKindPublished, domain.ChangeKindUpdated:
		return nil
	default:
		return invalidRequest("change_kind must be \"published\" or \"updated\"")
	}
}

func validatePublishRequest(req publishRequest, defaultLang string) (store.PublishInput, *servicekit.APIError) {
	if req.Article == nil {
		return store.PublishInput{}, invalidRequest("article is required")
	}
	a := req.Article
	if !domain.ValidID(a.ID) {
		return store.PublishInput{}, invalidRequest("article.id must match [A-Za-z0-9][A-Za-z0-9._-]{0,190}")
	}

	lang := defaultLang
	if strings.TrimSpace(a.Lang) != "" {
		normalized, err := domain.NormalizeLang(a.Lang)
		if err != nil {
			return store.PublishInput{}, invalidRequest("article.lang must be a BCP 47 language tag of at most 35 characters")
		}
		lang = normalized
	}

	sourceURL, apiErr := validateHTTPURL("article.source_url", a.SourceURL)
	if apiErr != nil {
		return store.PublishInput{}, apiErr
	}
	if strings.TrimSpace(a.SourceTitle) == "" {
		return store.PublishInput{}, invalidRequest("article.source_title is required")
	}
	if utf8.RuneCountInString(a.SourceTitle) > maxSourceTitleRunes {
		return store.PublishInput{}, invalidRequest(fmt.Sprintf("article.source_title must be at most %d characters", maxSourceTitleRunes))
	}
	if utf8.RuneCountInString(a.Author) > maxAuthorRunes {
		return store.PublishInput{}, invalidRequest(fmt.Sprintf("article.author must be at most %d characters", maxAuthorRunes))
	}

	var imageURL *string
	if a.ImageURL != nil {
		validated, err := validateHTTPURL("article.image_url", *a.ImageURL)
		if err != nil {
			return store.PublishInput{}, err
		}
		imageURL = &validated
	}

	sourcePublishedAt, apiErr := parseRFC3339("article.source_published_at", a.SourcePublishedAt)
	if apiErr != nil {
		return store.PublishInput{}, apiErr
	}
	if !sourceHashPattern.MatchString(a.SourceHash) {
		return store.PublishInput{}, invalidRequest("article.source_hash must be a 64-character lowercase hexadecimal SHA-256 digest")
	}
	if strings.TrimSpace(a.Title) == "" {
		return store.PublishInput{}, invalidRequest("article.title is required")
	}
	if utf8.RuneCountInString(a.Title) > maxTitleRunes {
		return store.PublishInput{}, invalidRequest(fmt.Sprintf("article.title must be at most %d characters", maxTitleRunes))
	}
	if utf8.RuneCountInString(a.Summary) > maxSummaryRunes {
		return store.PublishInput{}, invalidRequest(fmt.Sprintf("article.summary must be at most %d characters", maxSummaryRunes))
	}
	if strings.TrimSpace(a.BodyHTML) == "" {
		return store.PublishInput{}, invalidRequest("article.body_html is required")
	}
	if len(a.BodyHTML) > MaxBodyHTMLBytes {
		return store.PublishInput{}, invalidRequest("article.body_html must not exceed 2 MiB")
	}
	if err := ValidateBodyHTML(a.BodyHTML); err != nil {
		return store.PublishInput{}, servicekit.BadRequest("unsafe_html", err.Error())
	}

	disclosure := a.Disclosure
	if strings.TrimSpace(disclosure) == "" {
		disclosure = domain.DefaultDisclosure
	}
	if utf8.RuneCountInString(disclosure) > maxDisclosureRunes {
		return store.PublishInput{}, invalidRequest(fmt.Sprintf("article.disclosure must be at most %d characters", maxDisclosureRunes))
	}

	if a.Translation == nil {
		return store.PublishInput{}, invalidRequest("article.translation is required")
	}
	t := a.Translation
	if t.Kind != domain.TranslationKindMachine {
		return store.PublishInput{}, invalidRequest("article.translation.kind must be \"machine\"")
	}
	if utf8.RuneCountInString(t.Provider) > 64 {
		return store.PublishInput{}, invalidRequest("article.translation.provider must be at most 64 characters")
	}
	if utf8.RuneCountInString(t.Model) > 128 {
		return store.PublishInput{}, invalidRequest("article.translation.model must be at most 128 characters")
	}
	if utf8.RuneCountInString(t.PromptVersion) > 64 {
		return store.PublishInput{}, invalidRequest("article.translation.prompt_version must be at most 64 characters")
	}
	translatedAt, apiErr := parseRFC3339("article.translation.translated_at", t.TranslatedAt)
	if apiErr != nil {
		return store.PublishInput{}, apiErr
	}

	var publishedAt *time.Time
	if strings.TrimSpace(a.PublishedAt) != "" {
		parsed, err := parseRFC3339("article.published_at", a.PublishedAt)
		if err != nil {
			return store.PublishInput{}, err
		}
		publishedAt = &parsed
	}
	if apiErr := validateChangeKind(req.ChangeKind); apiErr != nil {
		return store.PublishInput{}, apiErr
	}

	return store.PublishInput{
		ID:                a.ID,
		Lang:              lang,
		SourceURL:         sourceURL,
		SourceTitle:       a.SourceTitle,
		Author:            a.Author,
		ImageURL:          imageURL,
		SourcePublishedAt: sourcePublishedAt,
		SourceHash:        a.SourceHash,
		Title:             a.Title,
		Summary:           a.Summary,
		BodyHTML:          a.BodyHTML,
		Disclosure:        disclosure,
		Translation: domain.Translation{
			Kind:          domain.TranslationKindMachine,
			Provider:      t.Provider,
			Model:         t.Model,
			PromptVersion: t.PromptVersion,
			TranslatedAt:  translatedAt,
		},
		PublishedAt: publishedAt,
	}, nil
}

func validateHTTPURL(field, raw string) (string, *servicekit.APIError) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", invalidRequest(field + " is required")
	}
	if len(value) > maxURLBytes {
		return "", invalidRequest(fmt.Sprintf("%s must be at most %d bytes", field, maxURLBytes))
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return "", invalidRequest(field + " must be an absolute http or https URL")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return "", invalidRequest(field + " must be an absolute http or https URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", invalidRequest(field + " must be an absolute http or https URL")
	}
	return value, nil
}

func parseRFC3339(field, raw string) (time.Time, *servicekit.APIError) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, invalidRequest(field + " is required")
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, invalidRequest(field + " must be an RFC 3339 date-time")
	}
	return parsed.UTC(), nil
}

func readJSONBody(c *echo.Context, maxBytes int64, dst any, allowEmpty bool) *servicekit.APIError {
	var reader io.Reader
	if c.Request().Body != nil {
		reader = c.Request().Body
	} else {
		reader = http.NoBody
	}
	raw, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return invalidRequest("failed to read request body")
	}
	if int64(len(raw)) > maxBytes {
		return servicekit.PayloadTooLarge("payload_too_large", "request body is too large")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		if allowEmpty {
			return nil
		}
		return invalidRequest("request body is required")
	}
	if trimmed[0] != '{' {
		return invalidRequest("request body must be a JSON object")
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return invalidRequest("request body must be a valid JSON object")
	}
	return nil
}

func parseLangQuery(c *echo.Context, defaultLang string) (string, *servicekit.APIError) {
	q := c.Request().URL.Query()
	if !q.Has("lang") {
		return defaultLang, nil
	}
	raw := strings.TrimSpace(q.Get("lang"))
	if raw == "" {
		return "", invalidRequest("lang must be a 2-35 character BCP 47 language tag")
	}
	normalized, err := domain.NormalizeLang(raw)
	if err != nil {
		return "", invalidRequest("lang must be a 2-35 character BCP 47 language tag")
	}
	return normalized, nil
}

func parseLimitQuery(c *echo.Context, defaultLimit, maxLimit int) (int, *servicekit.APIError) {
	q := c.Request().URL.Query()
	if !q.Has("limit") {
		return defaultLimit, nil
	}
	raw := strings.TrimSpace(q.Get("limit"))
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > maxLimit {
		return 0, invalidRequest(fmt.Sprintf("limit must be an integer between 1 and %d", maxLimit))
	}
	return limit, nil
}

func parseDefaultLang(raw, defaultLang string) (string, *servicekit.APIError) {
	if strings.TrimSpace(raw) == "" {
		return defaultLang, nil
	}
	normalized, err := domain.NormalizeLang(raw)
	if err != nil {
		return "", invalidRequest("lang must be a 2-35 character BCP 47 language tag")
	}
	return normalized, nil
}
