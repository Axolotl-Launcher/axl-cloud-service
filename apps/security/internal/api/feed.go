// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/etag"
	"github.com/labstack/echo/v5"
)

type advisoryDTO struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary"`
	Severity    string   `json:"severity"`
	Impact      string   `json:"impact"`
	Remediation string   `json:"remediation"`
	References  []string `json:"references"`
	PublishedAt string   `json:"published_at"`
	RevisedAt   *string  `json:"revised_at,omitempty"`
	RevokedAt   *string  `json:"revoked_at,omitempty"`
	Status      string   `json:"status"`
}

type ruleDTO struct {
	ID          string             `json:"id"`
	AdvisoryID  string             `json:"advisory_id"`
	Action      string             `json:"action"`
	Match       rule.Expr          `json:"match"`
	Remediation domain.Remediation `json:"remediation"`
}

type advisoryPageDTO struct {
	Items      []advisoryDTO `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

type rulePageDTO struct {
	Items      []ruleDTO `json:"items"`
	NextCursor *string   `json:"next_cursor"`
}

type feedPayload struct {
	RulesRevision string        `json:"rules_revision"`
	IssuedAt      string        `json:"issued_at"`
	KeyID         string        `json:"key_id"`
	Advisories    []advisoryDTO `json:"advisories"`
	Rules         []ruleDTO     `json:"rules"`
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	formatted := formatTime(*t)
	return &formatted
}

func toAdvisoryDTO(a domain.Advisory) advisoryDTO {
	refs := a.References
	if refs == nil {
		refs = []string{}
	}
	return advisoryDTO{
		ID:          a.ID,
		Title:       a.Title,
		Summary:     a.Summary,
		Severity:    string(a.Severity),
		Impact:      a.Impact,
		Remediation: a.Remediation,
		References:  append([]string{}, refs...),
		PublishedAt: formatTime(a.PublishedAt),
		RevisedAt:   formatTimePtr(a.RevisedAt),
		RevokedAt:   formatTimePtr(a.RevokedAt),
		Status:      string(a.Status),
	}
}

func toRuleDTO(r domain.Rule) ruleDTO {
	return ruleDTO{
		ID:          r.ID,
		AdvisoryID:  r.AdvisoryID,
		Action:      string(r.Action),
		Match:       r.Match,
		Remediation: r.Remediation,
	}
}

// buildFeedPayload builds the deterministic feed payload. Advisories of every
// status are included (sorted by id) so clients can reconcile revocations;
// only active rules of non-revoked advisories are included (sorted by id).
func buildFeedPayload(snapshot store.FeedSnapshot, keyID string) (feedPayload, error) {
	advisories := append([]domain.Advisory(nil), snapshot.Advisories...)
	sort.Slice(advisories, func(i, j int) bool { return advisories[i].ID < advisories[j].ID })
	statusByAdvisory := make(map[string]domain.AdvisoryStatus, len(advisories))
	outAdvisories := make([]advisoryDTO, 0, len(advisories))
	for _, a := range advisories {
		statusByAdvisory[a.ID] = a.Status
		outAdvisories = append(outAdvisories, toAdvisoryDTO(a))
	}
	rules := append([]domain.Rule(nil), snapshot.Rules...)
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	outRules := make([]ruleDTO, 0, len(rules))
	for _, r := range rules {
		if r.Status != domain.RuleStatusActive {
			continue
		}
		if status, ok := statusByAdvisory[r.AdvisoryID]; ok && status == domain.AdvisoryStatusRevoked {
			continue
		}
		outRules = append(outRules, toRuleDTO(r))
	}
	return feedPayload{
		RulesRevision: strconv.FormatInt(snapshot.RulesRevision, 10),
		IssuedAt:      formatTime(snapshot.UpdatedAt),
		KeyID:         keyID,
		Advisories:    outAdvisories,
		Rules:         outRules,
	}, nil
}

func (h *Handler) feedCacheControl() string {
	seconds := int(h.opts.FeedMaxAge / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	maxAge := min(60, seconds)
	sMaxAge := min(300, seconds)
	staleWhileRevalidate := min(600, seconds)
	return fmt.Sprintf("%s, max-age=%d, s-maxage=%d, stale-while-revalidate=%d",
		feedCacheDirective, maxAge, sMaxAge, staleWhileRevalidate)
}

func printableNonWhitespace(s string) bool {
	if s == "" {
		return false
	}
	count := 0
	for _, r := range s {
		count++
		if count > 64 {
			return false
		}
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func validateFeedContext(c *echo.Context) *servicekit.APIError {
	req := c.Request()
	query := req.URL.Query()
	source := strings.TrimSpace(req.Header.Get(HeaderSource))
	if source == "" {
		source = strings.TrimSpace(query.Get("source"))
	}
	launcherVersion := strings.TrimSpace(req.Header.Get(HeaderLauncherVersion))
	if launcherVersion == "" {
		launcherVersion = strings.TrimSpace(query.Get("launcher_version"))
	}
	missing := make([]string, 0, 2)
	invalid := make([]string, 0, 2)
	if source == "" {
		missing = append(missing, "source")
	} else if !printableNonWhitespace(source) {
		invalid = append(invalid, "source")
	}
	if launcherVersion == "" {
		missing = append(missing, "launcher_version")
	} else if !printableNonWhitespace(launcherVersion) {
		invalid = append(invalid, "launcher_version")
	}
	if len(missing) == 0 && len(invalid) == 0 {
		return nil
	}
	parts := make([]string, 0, 2)
	if len(missing) > 0 {
		parts = append(parts, "missing required client context: "+strings.Join(missing, ", "))
	}
	if len(invalid) > 0 {
		parts = append(parts, "invalid client context: "+strings.Join(invalid, ", "))
	}
	return servicekit.BadRequest("invalid_client_context", strings.Join(parts, "; ")+" (supply X-Axl-Source/X-Axl-Launcher-Version headers or source/launcher_version query parameters).")
}

func (h *Handler) getFeed(c *echo.Context) error {
	servicekit.SetRouteClass(c, feedRouteClass)
	if apiErr := validateFeedContext(c); apiErr != nil {
		return apiErr
	}
	req := c.Request()
	snapshot, err := h.store.Snapshot(req.Context())
	if err != nil {
		return err
	}
	payload, err := buildFeedPayload(snapshot, h.signer.KeyID())
	if err != nil {
		return err
	}
	body, err := h.signer.SignDocument(payload)
	if err != nil {
		return err
	}
	tag := etag.Strong(body)
	hdr := c.Response().Header()
	hdr.Set("ETag", tag)
	hdr.Set("Cache-Control", h.feedCacheControl())
	if etag.IfNoneMatch(req, tag) {
		c.Response().WriteHeader(http.StatusNotModified)
		return nil
	}
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Content-Length", strconv.Itoa(len(body)))
	c.Response().WriteHeader(http.StatusOK)
	if req.Method == http.MethodHead {
		return nil
	}
	_, err = c.Response().Write(body)
	return err
}
