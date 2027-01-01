// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

func decodeJSONBody(c *echo.Context, dst any, allowEmpty bool) error {
	if c.Request().Body == nil {
		if allowEmpty {
			return nil
		}
		return servicekit.BadRequest("invalid_request", "request body is required")
	}
	dec := json.NewDecoder(c.Request().Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) && allowEmpty {
			return nil
		}
		return servicekit.BadRequest("invalid_request", "request body must be valid JSON")
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return servicekit.BadRequest("invalid_request", "request body must contain a single JSON value")
	}
	return nil
}

func (h *Handler) stage(c *echo.Context) error {
	version := c.Param("version")
	var req blob.StageRequest
	if err := decodeJSONBody(c, &req, false); err != nil {
		return err
	}
	result, err := h.svc.Stage(c.Request().Context(), version, req)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(http.StatusOK, result)
}

// registerManifest inserts metadata-only pruned manifest rows for a version so
// /dist requests can use the GitHub 302 fallback.
func (h *Handler) registerManifest(c *echo.Context) error {
	version := c.Param("version")
	var req blob.RegisterRequest
	if err := decodeJSONBody(c, &req, false); err != nil {
		return err
	}
	result, err := h.svc.RegisterPruned(c.Request().Context(), version, req)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(http.StatusOK, result)
}

type revokeRequest struct {
	Reason string `json:"reason,omitempty"`
}

type revokeResponse struct {
	Version string `json:"version"`
	Revoked int64  `json:"revoked"`
}

func (h *Handler) revoke(c *echo.Context) error {
	version := c.Param("version")
	var req revokeRequest
	if err := decodeJSONBody(c, &req, true); err != nil {
		return err
	}
	n, err := h.svc.Revoke(c.Request().Context(), version, req.Reason)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(http.StatusOK, revokeResponse{Version: version, Revoked: n})
}

type restoreResponse struct {
	Version  string `json:"version"`
	Restored int64  `json:"restored"`
}

func (h *Handler) restore(c *echo.Context) error {
	version := c.Param("version")
	var req struct{}
	if err := decodeJSONBody(c, &req, true); err != nil {
		return err
	}
	n, err := h.svc.Restore(c.Request().Context(), version)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(http.StatusOK, restoreResponse{Version: version, Restored: n})
}

type deleteResponse struct {
	Version string `json:"version"`
	Deleted int64  `json:"deleted"`
}

func (h *Handler) deleteVersion(c *echo.Context) error {
	version := c.Param("version")
	n, err := h.svc.Delete(c.Request().Context(), version)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(http.StatusOK, deleteResponse{Version: version, Deleted: n})
}

type pruneRequest struct {
	KeepVersions []string `json:"keep_versions"`
}

func (h *Handler) prune(c *echo.Context) error {
	var req pruneRequest
	if err := decodeJSONBody(c, &req, false); err != nil {
		return err
	}
	result, err := h.svc.Prune(c.Request().Context(), req.KeepVersions)
	if err != nil {
		return h.mapError(c, err)
	}
	return c.JSON(http.StatusOK, result)
}

type manifestResponse struct {
	Version string       `json:"version"`
	Blobs   []store.Blob `json:"blobs"`
}

func (h *Handler) manifest(c *echo.Context) error {
	version := c.Param("version")
	if !blob.ValidVersion(version) {
		return servicekit.BadRequest("invalid_request", "invalid version")
	}
	rows, err := h.svc.ListVersionBlobs(c.Request().Context(), version)
	if err != nil {
		return h.mapError(c, err)
	}
	if len(rows) == 0 {
		return servicekit.NotFound("not_found", "version manifest not found")
	}
	return c.JSON(http.StatusOK, manifestResponse{Version: version, Blobs: rows})
}
