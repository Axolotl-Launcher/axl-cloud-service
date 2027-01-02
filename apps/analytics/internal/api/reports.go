// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

const (
	activeNotes       = "Distinct egress IPs are counted per UTC day from retained daily egress hashes (daily rotating HMAC salt) and estimate network egress points, not users. Update-check, download and security request counts are aggregated separately; days without events show zero."
	maxBreakdownItems = 50
)

type routeClassSummaryDTO struct {
	RouteClass  string   `json:"route_class"`
	Requests    int64    `json:"requests"`
	Failures    int64    `json:"failures"`
	FailureRate float64  `json:"failure_rate"`
	P50MS       *float64 `json:"p50_ms,omitempty"`
	P95MS       *float64 `json:"p95_ms,omitempty"`
	Bytes       int64    `json:"bytes"`
}

type checksSummaryDTO struct {
	Total                     int64   `json:"total"`
	DistinctEgressIPsDailyAvg float64 `json:"distinct_egress_ips_daily_avg"`
	InconsistentRequests      int64   `json:"inconsistent_requests"`
}

type overviewDTO struct {
	From         string                 `json:"from"`
	To           string                 `json:"to"`
	RouteClasses []routeClassSummaryDTO `json:"route_classes"`
	Checks       *checksSummaryDTO      `json:"checks,omitempty"`
}

type breakdownItemDTO struct {
	Value    string  `json:"value"`
	Requests int64   `json:"requests"`
	Share    float64 `json:"share"`
}

type breakdownDTO struct {
	Dimension string             `json:"dimension"`
	Items     []breakdownItemDTO `json:"items"`
}

type failureItemDTO struct {
	RouteClass string `json:"route_class"`
	Code       string `json:"code"`
	Count      int64  `json:"count"`
}

type failuresDTO struct {
	Items []failureItemDTO `json:"items"`
}

type activeDayDTO struct {
	Date              string `json:"date"`
	DistinctEgressIPs int64  `json:"distinct_egress_ips"`
	CheckRequests     int64  `json:"check_requests"`
	DownloadRequests  int64  `json:"download_requests"`
	SecurityRequests  int64  `json:"security_requests"`
}

type activeDTO struct {
	Days  []activeDayDTO `json:"days"`
	Notes string         `json:"notes"`
}

type trafficPointDTO struct {
	Start             string `json:"start"`
	DistinctEgressIPs int64  `json:"distinct_egress_ips"`
	Requests          int64  `json:"requests"`
}

type trafficDTO struct {
	Points []trafficPointDTO `json:"points"`
}

func formatTimestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func (h *Handler) getOverview(c *echo.Context) error {
	window, apiErr := h.parseWindow(c)
	if apiErr != nil {
		return apiErr
	}
	routeClass, apiErr := parseRouteClassFilter(c)
	if apiErr != nil {
		return apiErr
	}
	ctx := c.Request().Context()
	rangeQuery := store.RangeQuery{FromDay: window.FromDay, ToDay: window.ToDay, RouteClass: routeClass}
	rows, err := h.store.RouteClassAggregates(ctx, rangeQuery)
	if err != nil {
		return err
	}
	latencies, err := h.store.LatencyPercentiles(ctx, rangeQuery)
	if err != nil {
		return err
	}

	resp := overviewDTO{
		From:         formatTimestamp(window.From()),
		To:           formatTimestamp(window.ToExclusive()),
		RouteClasses: make([]routeClassSummaryDTO, 0, len(rows)),
	}
	var updateCheckTotal, updateCheckInconsistent int64
	for _, row := range rows {
		rate := 0.0
		if row.Requests > 0 {
			rate = float64(row.Failures) / float64(row.Requests)
		}
		summary := routeClassSummaryDTO{
			RouteClass:  row.RouteClass,
			Requests:    row.Requests,
			Failures:    row.Failures,
			FailureRate: rate,
			Bytes:       row.Bytes,
		}
		if lat, ok := latencies[row.RouteClass]; ok {
			p50 := lat.P50MS
			p95 := lat.P95MS
			summary.P50MS = &p50
			summary.P95MS = &p95
		}
		resp.RouteClasses = append(resp.RouteClasses, summary)
		if row.RouteClass == domain.RouteUpdateCheck {
			updateCheckTotal = row.Requests
			updateCheckInconsistent = row.InconsistentRequests
		}
	}

	if routeClass == "" || routeClass == domain.RouteUpdateCheck {
		egress, err := h.store.DistinctEgressByDay(ctx, window.FromDay, window.ToDay, domain.RouteUpdateCheck)
		if err != nil {
			return err
		}
		avg := 0.0
		if len(egress) > 0 {
			var sum int64
			for _, count := range egress {
				sum += count
			}
			avg = float64(sum) / float64(len(egress))
		}
		resp.Checks = &checksSummaryDTO{
			Total:                     updateCheckTotal,
			DistinctEgressIPsDailyAvg: avg,
			InconsistentRequests:      updateCheckInconsistent,
		}
	}
	return c.JSON(http.StatusOK, resp)
}

func (h *Handler) getBreakdown(c *echo.Context) error {
	window, apiErr := h.parseWindow(c)
	if apiErr != nil {
		return apiErr
	}
	routeClass, apiErr := parseRouteClassFilter(c)
	if apiErr != nil {
		return apiErr
	}
	dimension := strings.TrimSpace(c.Request().URL.Query().Get("dimension"))
	if dimension == "" || !domain.IsKnownDimension(dimension) {
		return servicekit.BadRequest("invalid_query", "dimension must be one of: "+strings.Join(domain.Dimensions(), ", "))
	}
	rows, err := h.store.Breakdown(c.Request().Context(), store.BreakdownQuery{
		RangeQuery: store.RangeQuery{FromDay: window.FromDay, ToDay: window.ToDay, RouteClass: routeClass},
		Dimension:  dimension,
	})
	if err != nil {
		return err
	}
	resp := breakdownDTO{Dimension: dimension, Items: buildBreakdownItems(rows)}
	return c.JSON(http.StatusOK, resp)
}

func buildBreakdownItems(rows []store.BreakdownRow) []breakdownItemDTO {
	if len(rows) == 0 {
		return []breakdownItemDTO{}
	}
	var total int64
	for _, row := range rows {
		total += row.Requests
	}
	items := make([]breakdownItemDTO, 0, len(rows))
	if len(rows) <= maxBreakdownItems {
		for _, row := range rows {
			items = append(items, breakdownItemDTO{Value: row.Value, Requests: row.Requests})
		}
	} else {
		for i := 0; i < maxBreakdownItems; i++ {
			row := rows[i]
			items = append(items, breakdownItemDTO{Value: row.Value, Requests: row.Requests})
		}
		var otherRequests int64
		for i := maxBreakdownItems; i < len(rows); i++ {
			otherRequests += rows[i].Requests
		}
		merged := false
		for i := range items {
			if items[i].Value == "other" {
				items[i].Requests += otherRequests
				merged = true
				break
			}
		}
		if !merged {
			items = append(items, breakdownItemDTO{Value: "other", Requests: otherRequests})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].Requests != items[j].Requests {
				return items[i].Requests > items[j].Requests
			}
			return items[i].Value < items[j].Value
		})
	}
	for i := range items {
		if total > 0 {
			items[i].Share = float64(items[i].Requests) / float64(total)
		}
	}
	return items
}

func (h *Handler) getFailures(c *echo.Context) error {
	window, apiErr := h.parseWindow(c)
	if apiErr != nil {
		return apiErr
	}
	routeClass, apiErr := parseRouteClassFilter(c)
	if apiErr != nil {
		return apiErr
	}
	rows, err := h.store.FailureCounts(c.Request().Context(), store.RangeQuery{
		FromDay: window.FromDay, ToDay: window.ToDay, RouteClass: routeClass,
	})
	if err != nil {
		return err
	}
	resp := failuresDTO{Items: make([]failureItemDTO, 0, len(rows))}
	for _, row := range rows {
		resp.Items = append(resp.Items, failureItemDTO{RouteClass: row.RouteClass, Code: row.Code, Count: row.Count})
	}
	return c.JSON(http.StatusOK, resp)
}

func (h *Handler) getTraffic(c *echo.Context) error {
	from, to := domain.TrafficWindow(h.now())
	buckets, err := h.store.Traffic(c.Request().Context(), from, to)
	if err != nil {
		return err
	}
	resp := trafficDTO{Points: make([]trafficPointDTO, 0, domain.TrafficRetention/domain.TrafficInterval)}
	for start := from; start.Before(to); start = start.Add(domain.TrafficInterval) {
		counts := buckets[start]
		resp.Points = append(resp.Points, trafficPointDTO{
			Start:             formatTimestamp(start),
			DistinctEgressIPs: counts.DistinctEgressIPs,
			Requests:          counts.Requests,
		})
	}
	return c.JSON(http.StatusOK, resp)
}

func (h *Handler) getActive(c *echo.Context) error {
	window, apiErr := h.parseWindow(c)
	if apiErr != nil {
		return apiErr
	}
	rows, err := h.store.ActiveDaily(c.Request().Context(), store.RangeQuery{
		FromDay: window.FromDay, ToDay: window.ToDay,
	})
	if err != nil {
		return err
	}
	resp := activeDTO{Days: make([]activeDayDTO, 0, len(rows)), Notes: activeNotes}
	for _, row := range rows {
		resp.Days = append(resp.Days, activeDayDTO{
			Date:              row.Date,
			DistinctEgressIPs: row.DistinctEgressIPs,
			CheckRequests:     row.CheckRequests,
			DownloadRequests:  row.DownloadRequests,
			SecurityRequests:  row.SecurityRequests,
		})
	}
	return c.JSON(http.StatusOK, resp)
}
