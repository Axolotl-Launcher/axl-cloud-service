// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
)

const (
	defaultProbeTimeoutMs = 5000
	minProbeTimeoutMs     = 100
	maxProbeTimeoutMs     = 10000
	maxProbeURLLength     = 2048
)

// ProbeResult is the JSON body returned by GET /internal/probe.
type ProbeResult struct {
	OK      bool   `json:"ok"`
	Status  int    `json:"status"`
	Timeout bool   `json:"timeout,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ProbeHandler serves GET /internal/probe on the internal listener. It lets
// deploy/scripts/route.mjs health-check compose-internal upstream URLs from the
// deploy host (where container DNS names are not resolvable) without exposing a
// generic fetch proxy on the public listener. Redirects are not followed.
func ProbeHandler() echo.HandlerFunc {
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return func(c *echo.Context) error {
		query := c.Request().URL.Query()
		raw := strings.TrimSpace(query.Get("url"))
		if raw == "" || len(raw) > maxProbeURLLength {
			return c.JSON(http.StatusBadRequest, map[string]string{
				"error": "url parameter is required (max 2048 bytes)",
			})
		}
		timeout := time.Duration(defaultProbeTimeoutMs) * time.Millisecond
		if rawTimeout := strings.TrimSpace(query.Get("timeout_ms")); rawTimeout != "" {
			ms, err := strconv.Atoi(rawTimeout)
			if err != nil || ms < minProbeTimeoutMs || ms > maxProbeTimeoutMs {
				return c.JSON(http.StatusBadRequest, map[string]string{
					"error": "timeout_ms must be an integer between 100 and 10000",
				})
			}
			timeout = time.Duration(ms) * time.Millisecond
		}
		parsed, err := url.Parse(raw)
		if err != nil ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.Host == "" ||
			parsed.User != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{
				"error": "url must be an absolute http(s) URL without userinfo",
			})
		}
		return c.JSON(http.StatusOK, probeURL(c.Request().Context(), client, parsed.String(), timeout))
	}
}

func probeURL(parent context.Context, client *http.Client, target string, timeout time.Duration) ProbeResult {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ProbeResult{Error: err.Error()}
	}
	req.Header.Set("User-Agent", "axl-cloud-gateway-probe/1")
	resp, err := client.Do(req)
	if err != nil {
		timedOut := errors.Is(err, context.DeadlineExceeded) ||
			errors.Is(ctx.Err(), context.DeadlineExceeded)
		return ProbeResult{Timeout: timedOut, Error: err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	status := resp.StatusCode
	return ProbeResult{OK: status >= 200 && status < 300, Status: status}
}
