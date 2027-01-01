// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

type legacyAdminMeta struct {
	Operator string
	Reason   string
}

func parseLegacyAdminBody(c *echo.Context) (map[string]json.RawMessage, legacyAdminMeta, *servicekit.APIError) {
	meta := legacyAdminMeta{Operator: "admin"}
	data, bodyErr := readLimitedBody(c, 1<<20)
	if bodyErr != nil {
		return nil, meta, bodyErr
	}
	obj, ok := decodeJSONObject(data)
	if !ok {
		return nil, meta, errAPI(http.StatusBadRequest, "invalid_admin_metadata", "The request body must be a JSON object.")
	}
	if raw, exists := obj["operator"]; exists {
		s, ok := rawStringField(raw)
		if !ok {
			return nil, meta, errAPI(http.StatusBadRequest, "invalid_admin_metadata", "operator and reason must be strings.")
		}
		s = strings.TrimSpace(s)
		if s == "" || utf8.RuneCountInString(s) > 128 {
			return nil, meta, errAPI(http.StatusBadRequest, "invalid_admin_metadata", "operator must be 1-128 characters.")
		}
		meta.Operator = s
	}
	if raw, exists := obj["reason"]; exists {
		s, ok := rawStringField(raw)
		if !ok {
			return nil, meta, errAPI(http.StatusBadRequest, "invalid_admin_metadata", "operator and reason must be strings.")
		}
		meta.Reason = s
	}
	if op := strings.TrimSpace(servicekit.Operator(c)); op != "" {
		meta.Operator = op
	}
	return obj, meta, nil
}

func parseLegacyVersionParam(c *echo.Context) (string, *servicekit.APIError) {
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return "", errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	return version, nil
}

func (h *Handler) lockVersion(version string) (func(), *servicekit.APIError) {
	if !h.locks.tryLock(version) {
		return nil, errAPI(http.StatusConflict, "version_busy", "Version is busy.")
	}
	return func() { h.locks.unlock(version) }, nil
}

func parseRevocationNotice(obj map[string]json.RawMessage, meta legacyAdminMeta) (domain.RevocationData, *servicekit.APIError) {
	data := domain.RevocationData{Reason: meta.Reason}
	raw, exists := obj["notice"]
	if !exists {
		return data, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return data, errAPI(http.StatusBadRequest, "invalid_admin_metadata", "notice must be an object.")
	}
	var nobj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &nobj); err != nil || nobj == nil {
		return data, errAPI(http.StatusBadRequest, "invalid_admin_metadata", "notice must be an object.")
	}
	readField := func(name string, dst *string) *servicekit.APIError {
		r, ok := nobj[name]
		if !ok {
			return nil
		}
		s, ok := rawStringField(r)
		if !ok {
			return errAPI(http.StatusBadRequest, "invalid_admin_metadata", "notice fields must be strings.")
		}
		*dst = s
		return nil
	}
	if err := readField("title", &data.Title); err != nil {
		return data, err
	}
	if err := readField("impact", &data.Impact); err != nil {
		return data, err
	}
	if err := readField("remediation", &data.Remediation); err != nil {
		return data, err
	}
	if err := readField("advisory_url", &data.AdvisoryURL); err != nil {
		return data, err
	}
	return data, nil
}

func (h *Handler) legacyRevoke(c *echo.Context) error {
	version, apiErr := parseLegacyVersionParam(c)
	if apiErr != nil {
		return apiErr
	}
	obj, meta, apiErr := parseLegacyAdminBody(c)
	if apiErr != nil {
		return apiErr
	}
	data, apiErr := parseRevocationNotice(obj, meta)
	if apiErr != nil {
		return apiErr
	}
	unlock, apiErr := h.lockVersion(version)
	if apiErr != nil {
		return apiErr
	}
	defer unlock()

	ctx := c.Request().Context()
	before, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	after, err := h.store.RevokeVersion(ctx, version, nil, data, h.now())
	if err != nil {
		return err
	}
	h.notifyAssets(ctx, "revoke", version, h.assets.NotifyRevoke)
	if err := h.appendAudit(c, meta.Operator, "revoke", version, domain.LegacyEditionChannel(before), meta.Reason,
		map[string]any{"status": before.Status, "revision": before.Revision},
		map[string]any{"status": after.Status, "revision": after.Revision}); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, map[string]any{"status": "revoked", "version": version})
}

func validateRestorableArtifacts(v domain.Version) bool {
	for _, a := range v.Artifacts {
		if !domain.ArtifactValid(v, a) {
			return false
		}
		if a.Kind == "updater" && !domain.SignedUpdater(a) {
			return false
		}
	}
	return true
}

func (h *Handler) legacyRestore(c *echo.Context) error {
	version, apiErr := parseLegacyVersionParam(c)
	if apiErr != nil {
		return apiErr
	}
	_, meta, apiErr := parseLegacyAdminBody(c)
	if apiErr != nil {
		return apiErr
	}
	unlock, apiErr := h.lockVersion(version)
	if apiErr != nil {
		return apiErr
	}
	defer unlock()

	ctx := c.Request().Context()
	before, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	if !validateRestorableArtifacts(before) {
		return errAPI(http.StatusBadRequest, "artifact_validation_failed", "Cannot restore with incomplete artifacts.")
	}
	after, err := h.store.RestoreVersion(ctx, version, h.now())
	if err != nil {
		return err
	}
	h.notifyAssets(ctx, "restore", version, h.assets.NotifyRestore)
	if err := h.appendAudit(c, meta.Operator, "restore", version, domain.LegacyEditionChannel(before), meta.Reason,
		map[string]any{"status": before.Status, "revision": before.Revision},
		map[string]any{"status": after.Status, "revision": after.Revision}); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, map[string]any{"status": "published", "version": version})
}

func (h *Handler) legacyForceUpdate(c *echo.Context) error {
	version, apiErr := parseLegacyVersionParam(c)
	if apiErr != nil {
		return apiErr
	}
	obj, meta, apiErr := parseLegacyAdminBody(c)
	if apiErr != nil {
		return apiErr
	}
	raw, exists := obj["force_update"]
	if !exists || strings.TrimSpace(string(raw)) == "null" {
		return errAPI(http.StatusBadRequest, "invalid_force_update", "force_update must be a boolean.")
	}
	var enabled bool
	if err := json.Unmarshal(raw, &enabled); err != nil {
		return errAPI(http.StatusBadRequest, "invalid_force_update", "force_update must be a boolean.")
	}
	unlock, apiErr := h.lockVersion(version)
	if apiErr != nil {
		return apiErr
	}
	defer unlock()

	ctx := c.Request().Context()
	before, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	if before.Status != domain.StatusPublished && before.Status != domain.StatusRevoked {
		return errAPI(http.StatusConflict, "invalid_version_state", "Only published or revoked versions can change force_update.")
	}
	idempotent := before.ForceUpdate == enabled
	after := before
	if !idempotent {
		after, err = h.store.SetForceUpdate(ctx, version, enabled, h.now())
		if err != nil {
			return err
		}
		action := "force_update_disabled"
		if enabled {
			action = "force_update_enabled"
		}
		if err := h.appendAudit(c, meta.Operator, action, version, domain.LegacyEditionChannel(before), meta.Reason,
			map[string]any{"force_update": before.ForceUpdate},
			map[string]any{"force_update": after.ForceUpdate}); err != nil {
			return err
		}
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, map[string]any{
		"version":      version,
		"status":       after.Status,
		"force_update": after.ForceUpdate,
		"idempotent":   idempotent,
	})
}

func (h *Handler) legacyDelete(c *echo.Context) error {
	version, apiErr := parseLegacyVersionParam(c)
	if apiErr != nil {
		return apiErr
	}
	_, meta, apiErr := parseLegacyAdminBody(c)
	if apiErr != nil {
		return apiErr
	}
	unlock, apiErr := h.lockVersion(version)
	if apiErr != nil {
		return apiErr
	}
	defer unlock()

	ctx := c.Request().Context()
	before, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	deleted, err := h.store.DeleteVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	h.notifyAssets(ctx, "delete", version, h.assets.NotifyDelete)
	if err := h.appendAudit(c, meta.Operator, "delete_version", version, domain.LegacyEditionChannel(before), meta.Reason,
		map[string]any{"status": before.Status, "revision": before.Revision}, nil); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, map[string]any{
		"status":                 "deleted",
		"version":                version,
		"idempotent":             false,
		"deleted_artifacts":      len(deleted.Artifacts),
		"deleted_webhook_events": 0,
		"channel_pointers":       map[string]any{},
		"files_cleanup_pending":  false,
	})
}

func (h *Handler) legacyCleanup(c *echo.Context) error {
	version, apiErr := parseLegacyVersionParam(c)
	if apiErr != nil {
		return apiErr
	}
	_, meta, apiErr := parseLegacyAdminBody(c)
	if apiErr != nil {
		return apiErr
	}
	unlock, apiErr := h.lockVersion(version)
	if apiErr != nil {
		return apiErr
	}
	defer unlock()

	ctx := c.Request().Context()
	_, err := h.store.GetVersion(ctx, version)
	if err == nil {
		return errAPI(http.StatusConflict, "version_exists", "Version exists; cleanup cannot delete a live release.")
	}
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := h.appendAudit(c, meta.Operator, "cleanup", version, "", meta.Reason, nil, nil); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, map[string]any{
		"status":                "deleted",
		"version":               version,
		"idempotent":            true,
		"files_cleanup_pending": false,
	})
}

func (h *Handler) legacyAuditLogs(c *echo.Context) error {
	limit := 0
	if raw := c.QueryParam("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			return errAPI(http.StatusBadRequest, "invalid_query", "limit must be an integer between 1 and 1000.")
		}
		limit = n
	}
	logs, err := h.store.ListAuditLogs(c.Request().Context(), limit)
	if err != nil {
		return err
	}
	if logs == nil {
		logs = []domain.AuditLog{}
	}
	return writeJSON(c, http.StatusOK, struct {
		Logs []domain.AuditLog `json:"logs"`
	}{Logs: logs})
}
