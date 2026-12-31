// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// revokedRuleDTO is the additive response shape of
// POST /v1/admin/security/rules/{id}/revoke. The contract's SecurityRule
// schema has no status/revision fields, so the additive revoke endpoint
// returns this richer representation.
type revokedRuleDTO struct {
	ID          string             `json:"id"`
	AdvisoryID  string             `json:"advisory_id"`
	Action      string             `json:"action"`
	Match       rule.Expr          `json:"match"`
	Remediation domain.Remediation `json:"remediation"`
	Status      string             `json:"status"`
	Revision    int                `json:"revision"`
	RevokedAt   string             `json:"revoked_at"`
}

func (h *Handler) adminListRules(c *echo.Context) error {
	query := c.Request().URL.Query()
	advisoryFilter := strings.TrimSpace(query.Get("advisory_id"))
	if utf8.RuneCountInString(advisoryFilter) > domain.MaxAdvisoryIDLen {
		return servicekit.BadRequest("invalid_query", "advisory_id must be at most 100 characters.")
	}
	params, apiErr := parseListParams(c)
	if apiErr != nil {
		return apiErr
	}
	all, err := h.store.ListRules(c.Request().Context())
	if err != nil {
		return err
	}
	filtered := make([]domain.Rule, 0, len(all))
	for _, r := range all {
		if advisoryFilter != "" && r.AdvisoryID != advisoryFilter {
			continue
		}
		if params.hasCur && r.ID <= params.after {
			continue
		}
		filtered = append(filtered, r)
	}
	page, nextCursor := applyPage(filtered, params.limit, func(r domain.Rule) string { return r.ID })
	items := make([]ruleDTO, 0, len(page))
	for _, r := range page {
		items = append(items, toRuleDTO(r))
	}
	return writeJSON(c, http.StatusOK, rulePageDTO{Items: items, NextCursor: nextCursor})
}

func (h *Handler) adminCreateRule(c *echo.Context) error {
	actor, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	body, apiErr := readLimitedBody(c)
	if apiErr != nil {
		return apiErr
	}
	input, issue := parseRuleWrite(body)
	if issue != nil {
		return issue.apiError()
	}
	created, err := h.store.CreateRule(c.Request().Context(), h.mutationMeta(c, actor), input)
	if err != nil {
		return mapStoreError(err, true)
	}
	c.Response().Header().Set("ETag", revisionTag(created.Revision))
	return writeJSON(c, http.StatusCreated, toRuleDTO(created))
}

func (h *Handler) adminUpdateRule(c *echo.Context) error {
	actor, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	body, apiErr := readLimitedBody(c)
	if apiErr != nil {
		return apiErr
	}
	input, issue := parseRuleWrite(body)
	if issue != nil {
		return issue.apiError()
	}
	updated, err := h.store.UpdateRule(c.Request().Context(), h.mutationMeta(c, actor), c.Param("id"), expected, input)
	if err != nil {
		return mapStoreError(err, true)
	}
	c.Response().Header().Set("ETag", revisionTag(updated.Revision))
	return writeJSON(c, http.StatusOK, toRuleDTO(updated))
}

func (h *Handler) adminRevokeRule(c *echo.Context) error {
	actor, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	updated, err := h.store.RevokeRule(c.Request().Context(), h.mutationMeta(c, actor), c.Param("id"), expected)
	if err != nil {
		return mapStoreError(err, true)
	}
	revokedAt := ""
	if updated.RevokedAt != nil {
		revokedAt = formatTime(*updated.RevokedAt)
	} else {
		revokedAt = formatTime(updated.UpdatedAt)
	}
	resp := revokedRuleDTO{
		ID:          updated.ID,
		AdvisoryID:  updated.AdvisoryID,
		Action:      string(updated.Action),
		Match:       updated.Match,
		Remediation: updated.Remediation,
		Status:      string(updated.Status),
		Revision:    updated.Revision,
		RevokedAt:   revokedAt,
	}
	c.Response().Header().Set("ETag", revisionTag(updated.Revision))
	return writeJSON(c, http.StatusOK, resp)
}
