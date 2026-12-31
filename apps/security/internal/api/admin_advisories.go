// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

func (h *Handler) adminListAdvisories(c *echo.Context) error {
	query := c.Request().URL.Query()
	statusFilter := strings.TrimSpace(query.Get("status"))
	if statusFilter != "" && !domain.ValidAdvisoryStatus(statusFilter) {
		return servicekit.BadRequest("invalid_query", "status must be one of active, revised or revoked.")
	}
	severityFilter := strings.TrimSpace(query.Get("severity"))
	if severityFilter != "" && !domain.ValidSeverity(severityFilter) {
		return servicekit.BadRequest("invalid_query", "severity must be one of low, medium, high or critical.")
	}
	params, apiErr := parseListParams(c)
	if apiErr != nil {
		return apiErr
	}
	all, err := h.store.ListAdvisories(c.Request().Context())
	if err != nil {
		return err
	}
	filtered := make([]domain.Advisory, 0, len(all))
	for _, a := range all {
		if statusFilter != "" && string(a.Status) != statusFilter {
			continue
		}
		if severityFilter != "" && string(a.Severity) != severityFilter {
			continue
		}
		if params.hasCur && a.ID <= params.after {
			continue
		}
		filtered = append(filtered, a)
	}
	page, nextCursor := applyPage(filtered, params.limit, func(a domain.Advisory) string { return a.ID })
	items := make([]advisoryDTO, 0, len(page))
	for _, a := range page {
		items = append(items, toAdvisoryDTO(a))
	}
	return writeJSON(c, http.StatusOK, advisoryPageDTO{Items: items, NextCursor: nextCursor})
}

func (h *Handler) adminCreateAdvisory(c *echo.Context) error {
	actor, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	body, apiErr := readLimitedBody(c)
	if apiErr != nil {
		return apiErr
	}
	input, issue := parseAdvisoryWrite(body)
	if issue != nil {
		return issue.apiError()
	}
	created, err := h.store.CreateAdvisory(c.Request().Context(), h.mutationMeta(c, actor), input)
	if err != nil {
		return mapStoreError(err, false)
	}
	c.Response().Header().Set("ETag", revisionTag(created.Revision))
	return writeJSON(c, http.StatusCreated, toAdvisoryDTO(created))
}

func (h *Handler) adminUpdateAdvisory(c *echo.Context) error {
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
	input, issue := parseAdvisoryWrite(body)
	if issue != nil {
		return issue.apiError()
	}
	updated, err := h.store.UpdateAdvisory(c.Request().Context(), h.mutationMeta(c, actor), c.Param("id"), expected, input)
	if err != nil {
		return mapStoreError(err, false)
	}
	c.Response().Header().Set("ETag", revisionTag(updated.Revision))
	return writeJSON(c, http.StatusOK, toAdvisoryDTO(updated))
}

func (h *Handler) adminRevokeAdvisory(c *echo.Context) error {
	actor, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	expected, apiErr := parseIfMatch(c)
	if apiErr != nil {
		return apiErr
	}
	updated, err := h.store.RevokeAdvisory(c.Request().Context(), h.mutationMeta(c, actor), c.Param("id"), expected)
	if err != nil {
		return mapStoreError(err, false)
	}
	c.Response().Header().Set("ETag", revisionTag(updated.Revision))
	return writeJSON(c, http.StatusOK, toAdvisoryDTO(updated))
}
