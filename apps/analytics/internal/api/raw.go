// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

const (
	defaultRawLimit = 50
	maxRawLimit     = 200
	maxCursorLen    = 512
)

type rawCursorPayload struct {
	OccurredAt time.Time `json:"t"`
	ID         int64     `json:"id"`
}

func encodeRawCursor(occurredAt time.Time, id int64) string {
	data, _ := json.Marshal(rawCursorPayload{OccurredAt: occurredAt.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeRawCursor(raw string) (*store.RawCursor, error) {
	if raw == "" || len(raw) > maxCursorLen {
		return nil, errors.New("invalid cursor")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, errors.New("invalid cursor")
	}
	var payload rawCursorPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, errors.New("invalid cursor")
	}
	if payload.ID <= 0 || payload.OccurredAt.IsZero() {
		return nil, errors.New("invalid cursor")
	}
	return &store.RawCursor{OccurredAt: payload.OccurredAt.UTC(), ID: payload.ID}, nil
}

type rawEventDTO struct {
	ID                   int64    `json:"id"`
	OccurredAt           string   `json:"occurred_at"`
	Service              string   `json:"service"`
	RouteClass           string   `json:"route_class"`
	Outcome              string   `json:"outcome"`
	Status               *int     `json:"status"`
	LatencyMS            *float64 `json:"latency_ms"`
	Bytes                int64    `json:"bytes"`
	Source               string   `json:"source"`
	LauncherVersion      string   `json:"launcher_version"`
	Channel              string   `json:"channel"`
	Platform             string   `json:"platform"`
	Arch                 string   `json:"arch"`
	PackageKind          string   `json:"package_kind"`
	Priority             bool     `json:"priority"`
	UserAgent            string   `json:"user_agent"`
	ClientIP             string   `json:"client_ip"`
	UserAgentClass       string   `json:"user_agent_class"`
	IPHashDaily          string   `json:"ip_hash_daily"`
	InstallIDHash        string   `json:"install_id_hash"`
	Inconsistent         bool     `json:"inconsistent"`
	InconsistencyReasons []string `json:"inconsistency_reasons"`
	RequestID            string   `json:"request_id"`
	Upstream             string   `json:"upstream"`
	ErrorCode            string   `json:"error_code"`
	IngestedAt           string   `json:"ingested_at"`
}

type rawEventsResponse struct {
	Items      []rawEventDTO `json:"items"`
	NextCursor *string       `json:"next_cursor"`
	Notes      string        `json:"notes"`
}

func toRawEventDTO(e domain.Event) rawEventDTO {
	reasons := e.InconsistencyReasons
	if reasons == nil {
		reasons = []string{}
	}
	return rawEventDTO{
		ID:                   e.ID,
		OccurredAt:           e.OccurredAt.UTC().Format(time.RFC3339Nano),
		Service:              e.Service,
		RouteClass:           e.RouteClass,
		Outcome:              e.Outcome,
		Status:               e.Status,
		LatencyMS:            e.LatencyMS,
		Bytes:                e.Bytes,
		Source:               e.Source,
		LauncherVersion:      e.LauncherVersion,
		Channel:              e.Channel,
		Platform:             e.Platform,
		Arch:                 e.Arch,
		PackageKind:          e.PackageKind,
		Priority:             e.Priority,
		UserAgent:            e.UserAgent,
		ClientIP:             e.ClientIP,
		UserAgentClass:       e.UserAgentClass,
		IPHashDaily:          e.IPHashDaily,
		InstallIDHash:        e.InstallIDHash,
		Inconsistent:         e.Inconsistent,
		InconsistencyReasons: reasons,
		RequestID:            e.RequestID,
		Upstream:             e.Upstream,
		ErrorCode:            e.ErrorCode,
		IngestedAt:           e.IngestedAt.UTC().Format(time.RFC3339Nano),
	}
}

func (h *Handler) getRawRequests(c *echo.Context) error {
	window, apiErr := h.parseWindow(c)
	if apiErr != nil {
		return apiErr
	}
	routeClass, apiErr := parseRouteClassFilter(c)
	if apiErr != nil {
		return apiErr
	}
	q := c.Request().URL.Query()
	limit := defaultRawLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxRawLimit {
			return servicekit.BadRequest("invalid_query", "limit must be an integer between 1 and 200")
		}
		limit = n
	}
	var before *store.RawCursor
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		cursor, err := decodeRawCursor(raw)
		if err != nil {
			return servicekit.BadRequest("invalid_query", "cursor is invalid")
		}
		before = cursor
	}
	actor, apiErr := h.operator(c)
	if apiErr != nil {
		return apiErr
	}
	params := make(map[string]string)
	for _, key := range []string{"from", "to", "route_class", "limit", "cursor"} {
		if value := q.Get(key); value != "" {
			params[key] = value
		}
	}
	events, err := h.store.QueryRawEvents(c.Request().Context(), store.RawQuery{
		From:       window.From(),
		To:         window.ToExclusive(),
		RouteClass: routeClass,
		Limit:      limit,
		Before:     before,
	}, store.RawAccessLogEntry{
		Actor:       actor,
		RequestID:   servicekit.RequestID(c),
		QueryParams: params,
	})
	if err != nil {
		return err
	}
	var nextCursor *string
	if len(events) > limit {
		events = events[:limit]
		next := encodeRawCursor(events[len(events)-1].OccurredAt, events[len(events)-1].ID)
		nextCursor = &next
	}
	items := make([]rawEventDTO, 0, len(events))
	for _, event := range events {
		items = append(items, toRawEventDTO(event))
	}
	return c.JSON(http.StatusOK, rawEventsResponse{
		Items:      items,
		NextCursor: nextCursor,
		Notes:      fmt.Sprintf("Raw detail access is audited and limited to events retained for %d days.", h.opts.RawRetentionDays),
	})
}
