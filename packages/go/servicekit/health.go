// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"context"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v5"
)

// ReadinessCheck probes a dependency required to serve traffic. It should
// honor ctx cancellation and return nil when the dependency is healthy.
type ReadinessCheck func(ctx context.Context) error

// HealthResponse is the JSON body returned by GET /healthz.
type HealthResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version"`
}

// CheckResult is the per-check result inside ReadinessResponse.
type CheckResult struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// ReadinessResponse is the JSON body returned by GET /readyz.
type ReadinessResponse struct {
	Status  string                 `json:"status"`
	Service string                 `json:"service"`
	Checks  map[string]CheckResult `json:"checks"`
}

type readinessEntry struct {
	name  string
	check ReadinessCheck
}

func (s *Server) handleHealth(c *echo.Context) error {
	return c.JSON(http.StatusOK, HealthResponse{
		Status:  "ok",
		Service: s.cfg.ServiceName,
		Version: s.cfg.Version,
	})
}

func (s *Server) handleReady(c *echo.Context) error {
	results := s.runReadinessChecks(requestContext(c))
	status := http.StatusOK
	overall := "ok"
	for _, result := range results {
		if result.Status != "ok" {
			status = http.StatusServiceUnavailable
			overall = "unavailable"
			break
		}
	}
	return c.JSON(status, ReadinessResponse{
		Status:  overall,
		Service: s.cfg.ServiceName,
		Checks:  results,
	})
}

// runReadinessChecks runs all registered checks in parallel and waits at most
// s.readinessTimeout for them to finish. Checks that ignore their context are
// reported as timed out once the deadline passes.
func (s *Server) runReadinessChecks(parent context.Context) map[string]CheckResult {
	results := make(map[string]CheckResult, len(s.readinessChecks))
	if len(s.readinessChecks) == 0 {
		return results
	}
	ctx, cancel := context.WithTimeout(parent, s.readinessTimeout)
	defer cancel()

	type outcome struct {
		name     string
		err      error
		timedOut bool
	}
	ch := make(chan outcome, len(s.readinessChecks))
	for _, entry := range s.readinessChecks {
		entry := entry
		go func() {
			errCh := make(chan error, 1)
			go func() {
				errCh <- safeRunReadinessCheck(ctx, entry.check)
			}()
			select {
			case err := <-errCh:
				ch <- outcome{name: entry.name, err: err}
			case <-ctx.Done():
				ch <- outcome{name: entry.name, timedOut: true}
			}
		}()
	}

	for range s.readinessChecks {
		o := <-ch
		switch {
		case o.timedOut:
			results[o.name] = CheckResult{Status: "error", Error: "check timed out"}
		case o.err != nil:
			results[o.name] = CheckResult{Status: "error", Error: o.err.Error()}
		default:
			results[o.name] = CheckResult{Status: "ok"}
		}
	}
	return results
}

func safeRunReadinessCheck(ctx context.Context, check ReadinessCheck) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("readiness check panicked: %v", r)
		}
	}()
	return check(ctx)
}
