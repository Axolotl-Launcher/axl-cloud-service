// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command analytics serves the Axolotl Cloud analytics ingestion and reporting
// service.
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/api"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/config"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/retention"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	if err := run(); err != nil {
		slog.Error("analytics service failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()

	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		if cfg.DatabaseURL == "" {
			return fmt.Errorf("DATABASE_URL is required for migrate")
		}
		migrateCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := store.Migrate(migrateCtx, cfg.DatabaseURL); err != nil {
			return err
		}
		fmt.Println("analytics migrations applied")
		return nil
	}

	var st store.Store
	if cfg.DatabaseURL == "" {
		slog.Warn("DATABASE_URL is empty; using the in-memory store (data is not persisted)")
		st = store.NewMemoryStore()
	} else {
		if err := store.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		pg, err := store.NewPostgresStore(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		st = pg
	}
	defer st.Close()

	secret := []byte(cfg.IPHashSecret)
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return fmt.Errorf("generate ip hash secret: %w", err)
		}
		slog.Warn("ANALYTICS_IP_HASH_SECRET is empty; generated an ephemeral random secret for this process (daily hashes will not be stable across restarts)")
	}

	server, err := servicekit.New(cfg.Service,
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return st.Ping(ctx)
		}),
	)
	if err != nil {
		return err
	}
	if _, err := api.Register(server.Echo, st, api.Options{
		ServiceToken:     cfg.Service.ServiceToken,
		AdminToken:       cfg.Service.AdminToken,
		RawToken:         cfg.RawToken,
		IPHashSecret:     secret,
		MaxEventAgeDays:  cfg.MaxEventAgeDays,
		RawRetentionDays: cfg.RawRetentionDays,
		Now:              time.Now,
		Auth:             server,
	}); err != nil {
		return err
	}
	if cfg.Service.ServiceToken == "" {
		server.Logger().Warn("INTERNAL_SERVICE_TOKEN is empty; event ingestion will respond with 503 service_auth_unconfigured")
	}
	if cfg.Service.AdminToken == "" && !cfg.Service.OIDCEnabled() {
		server.Logger().Warn("ADMIN_TOKEN and OIDC are not configured; report APIs will respond with 503 admin_auth_unconfigured")
	}
	if cfg.RawToken == "" && !cfg.Service.OIDCEnabled() {
		server.Logger().Warn("ANALYTICS_RAW_TOKEN and OIDC are not configured; raw detail endpoint will respond with 403 raw_access_disabled")
	}

	worker := retention.New(st, cfg.RawRetentionDays, cfg.RetentionInterval, server.Logger())
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	go worker.Run(workerCtx)

	return server.Run(ctx)
}
