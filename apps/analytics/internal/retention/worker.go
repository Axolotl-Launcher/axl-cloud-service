// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package retention implements the analytics retention worker. It deletes raw
// events, five-minute traffic and audit rows at their respective cutoffs.
// Daily rollups and daily egress rows are kept forever.
package retention

import (
	"context"
	"log/slog"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
)

// AccessLogRetentionDays is how long raw access audit rows are kept.
const AccessLogRetentionDays = 90

// Worker periodically prunes expired raw events, traffic and access logs.
type Worker struct {
	store            store.Store
	rawRetentionDays int
	interval         time.Duration
	now              func() time.Time
	logger           *slog.Logger
}

// Option customizes a Worker.
type Option func(*Worker)

// WithClock overrides the clock used to compute retention cutoffs.
func WithClock(now func() time.Time) Option {
	return func(w *Worker) {
		if now != nil {
			w.now = now
		}
	}
}

// WithLogger overrides the logger used by the worker.
func WithLogger(logger *slog.Logger) Option {
	return func(w *Worker) {
		if logger != nil {
			w.logger = logger
		}
	}
}

// New builds a retention worker. rawRetentionDays must be >= 1 and interval
// must be positive; invalid values fall back to safe defaults (14 days, 1h).
func New(st store.Store, rawRetentionDays int, interval time.Duration, logger *slog.Logger, opts ...Option) *Worker {
	if rawRetentionDays < 1 {
		rawRetentionDays = 14
	}
	if interval <= 0 {
		interval = time.Hour
	}
	if logger == nil {
		logger = slog.Default()
	}
	w := &Worker{
		store:            st,
		rawRetentionDays: rawRetentionDays,
		interval:         interval,
		now:              time.Now,
		logger:           logger,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(w)
		}
	}
	return w
}

// Run executes RunRetention immediately and then on every interval until ctx
// is canceled.
func (w *Worker) Run(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	w.runOnce(ctx)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

func (w *Worker) runOnce(ctx context.Context) {
	result, err := w.RunRetention(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		w.logger.Error("analytics retention failed", "error", err)
		return
	}
	if result.EventsDeleted > 0 || result.AccessLogDeleted > 0 || result.TrafficDeleted > 0 {
		w.logger.Info("analytics retention completed",
			"events_deleted", result.EventsDeleted,
			"traffic_rows_deleted", result.TrafficDeleted,
			"raw_access_log_deleted", result.AccessLogDeleted,
		)
	}
}

// RunRetention prunes raw data once. Raw events with occurred_at strictly
// older than now-rawRetentionDays and raw access log rows with occurred_at
// strictly older than now-90d are deleted. Rows exactly at the cutoff are
// kept. Five-minute traffic expires independently after 14 days. Daily
// rollups and daily egress rows are never deleted.
func (w *Worker) RunRetention(ctx context.Context) (store.PruneResult, error) {
	if w.store == nil {
		return store.PruneResult{}, nil
	}
	now := w.now().UTC()
	rawCutoff := now.Add(-time.Duration(w.rawRetentionDays) * 24 * time.Hour)
	accessCutoff := now.Add(-time.Duration(AccessLogRetentionDays) * 24 * time.Hour)
	trafficCutoff, _ := domain.TrafficWindow(now)
	return w.store.Prune(ctx, rawCutoff, accessCutoff, trafficCutoff)
}
