// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

type ingestRequest struct {
	Events json.RawMessage `json:"events"`
}

type ingestResponse struct {
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
}

func (h *Handler) ingestEvents(c *echo.Context) error {
	servicekit.SetRouteClass(c, internalRouteCls)
	body, err := io.ReadAll(c.Request().Body)
	if err != nil {
		return servicekit.BadRequest("invalid_request", "unable to read request body")
	}
	var req ingestRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return servicekit.BadRequest("invalid_request", "request body must be a JSON object with an events array")
	}
	eventsRaw := bytes.TrimSpace(req.Events)
	if len(eventsRaw) == 0 || bytes.Equal(eventsRaw, []byte("null")) {
		return servicekit.BadRequest("invalid_request", "events array is required")
	}
	var rawEvents []json.RawMessage
	if err := json.Unmarshal(eventsRaw, &rawEvents); err != nil {
		return servicekit.BadRequest("invalid_request", "events must be an array")
	}
	if len(rawEvents) > domain.MaxEventsPerBatch {
		return servicekit.BadRequest("invalid_request", "at most 500 events are allowed per request")
	}

	now := h.now()
	accepted := make([]domain.Event, 0, len(rawEvents))
	rejected := 0
	for _, raw := range rawEvents {
		event, err := domain.ParseEvent(raw, now, h.opts.IPHashSecret, h.opts.MaxEventAgeDays)
		if err != nil {
			rejected++
			continue
		}
		accepted = append(accepted, event)
	}
	if len(accepted) > 0 {
		if err := h.store.IngestEvents(c.Request().Context(), accepted); err != nil {
			return err
		}
	}
	return c.JSON(http.StatusAccepted, ingestResponse{Accepted: len(accepted), Rejected: rejected})
}
