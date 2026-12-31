// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package domain defines the news domain model and shared validation helpers.
package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Service defaults and fixed texts.
const (
	// DefaultLang is the default localization language served by the news
	// service.
	DefaultLang = "zh-CN"
	// DefaultDisclosure is stored when a publisher omits the disclosure.
	DefaultDisclosure = "本译文由机器翻译生成，仅供参考；原文版权归原作者及 Mojang Studios/Microsoft 所有。"
	// LicenseNoticePrefix is prepended to the source URL in the public
	// license_notice field of a NewsArticle.
	LicenseNoticePrefix = "本文为非官方机器翻译，仅供参考，不代表 Mojang Studios 或 Microsoft 的立场；原文版权归原作者及 Mojang Studios/Microsoft 所有。转载或引用时须注明来源并保留原文链接："
)

// Article status values. superseded is reserved in the schema; the current
// publish flow only produces published and withdrawn states.
const (
	StatusPublished  = "published"
	StatusSuperseded = "superseded"
	StatusWithdrawn  = "withdrawn"
)

// Change kinds recorded in news_changes.
const (
	ChangeKindPublished = "published"
	ChangeKindUpdated   = "updated"
	ChangeKindWithdrawn = "withdrawn"
)

// TranslationKindMachine is the only supported translation kind.
const TranslationKindMachine = "machine"

// LicenseNotice returns the attribution and unofficial machine translation
// notice for an article: the fixed license notice prefix, its canonical source
// URL and the article's disclosure text.
func LicenseNotice(sourceURL, disclosure string) string {
	if strings.TrimSpace(disclosure) == "" {
		disclosure = DefaultDisclosure
	}
	return LicenseNoticePrefix + sourceURL + "。" + disclosure
}

// Translation describes how the localized text was produced. It is stored as
// JSONB in PostgreSQL and serialized directly in public responses.
type Translation struct {
	Kind          string    `json:"kind"`
	Provider      string    `json:"provider,omitempty"`
	Model         string    `json:"model,omitempty"`
	PromptVersion string    `json:"prompt_version,omitempty"`
	TranslatedAt  time.Time `json:"translated_at"`
}

// Article is the current localized state of one news item.
type Article struct {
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
	Translation       Translation
	Revision          int
	Status            string
	PublishedAt       time.Time
	UpdatedAt         time.Time
	WithdrawnAt       *time.Time
	WithdrawReason    *string
}

// ArticleRevision is an immutable snapshot of one article revision.
type ArticleRevision struct {
	ID          string
	Lang        string
	Revision    int
	Title       string
	Summary     string
	BodyHTML    string
	SourceHash  string
	Translation Translation
	Status      string
	CreatedAt   time.Time
}

// NewsChange is one entry of the append-only change feed.
type NewsChange struct {
	Seq        int64
	ArticleID  string
	Lang       string
	Revision   int
	ChangeKind string
	ChangedAt  time.Time
}

// Cursor is the decoded pagination cursor of the public feed. Items are
// ordered by published_at DESC, id DESC and the cursor points at the last
// returned item.
type Cursor struct {
	PublishedAt time.Time
	ID          string
}

// CloneArticle returns a deep copy of a so pointer fields do not alias.
func CloneArticle(a Article) Article {
	out := a
	if a.ImageURL != nil {
		v := *a.ImageURL
		out.ImageURL = &v
	}
	if a.WithdrawnAt != nil {
		v := *a.WithdrawnAt
		out.WithdrawnAt = &v
	}
	if a.WithdrawReason != nil {
		v := *a.WithdrawReason
		out.WithdrawReason = &v
	}
	return out
}

var (
	idPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,190}$`)
	langPattern = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)
)

// ValidID reports whether s matches the stable article identifier pattern
// [A-Za-z0-9][A-Za-z0-9._-]{0,190}.
func ValidID(s string) bool {
	return idPattern.MatchString(s)
}

// NormalizeLang validates a BCP 47-like language tag and normalizes its
// casing (language lowercase, 4-letter script Titlecase, 2-letter region
// uppercase, other subtags lowercase).
func NormalizeLang(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 35 || !langPattern.MatchString(raw) {
		return "", fmt.Errorf("invalid language tag %q", raw)
	}
	parts := strings.Split(raw, "-")
	out := make([]string, len(parts))
	for i, p := range parts {
		switch {
		case i == 0:
			out[i] = strings.ToLower(p)
		case len(p) == 4 && isAllAlpha(p):
			out[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		case len(p) == 2 && isAllAlpha(p):
			out[i] = strings.ToUpper(p)
		default:
			out[i] = strings.ToLower(p)
		}
	}
	return strings.Join(out, "-"), nil
}

func isAllAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')) {
			return false
		}
	}
	return len(s) > 0
}
