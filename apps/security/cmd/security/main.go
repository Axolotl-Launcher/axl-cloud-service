// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command security serves the Axolotl Cloud security advisory service.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/api"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/config"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/signing"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	if err := run(); err != nil {
		slog.Error("security service failed", "error", err)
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
		fmt.Println("security migrations applied")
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

	server, err := servicekit.New(cfg.Service,
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return st.Ping(ctx)
		}),
	)
	if err != nil {
		return err
	}
	signer, err := signing.FromConfig(cfg.SigningKeySeed, cfg.KeyID, cfg.PreviousPublicKeys, server.Logger())
	if err != nil {
		return err
	}
	if _, err := api.Register(server.Echo, st, signer, api.Options{
		AdminToken: cfg.Service.AdminToken,
		FeedMaxAge: cfg.FeedMaxAge,
		Auth:       server,
	}); err != nil {
		return err
	}
	if cfg.Service.AdminToken == "" && !cfg.Service.OIDCEnabled() {
		server.Logger().Warn("ADMIN_TOKEN and OIDC are not configured; admin routes will respond with 503 admin_auth_unconfigured")
	}
	return server.Run(ctx)
}
