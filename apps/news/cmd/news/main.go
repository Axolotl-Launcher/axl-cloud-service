// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command news serves the Axolotl Cloud news service: the public read-only
// /v1/news API over machine-translated Minecraft News and the internal publish
// API consumed by the news-pipeline worker.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/api"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/config"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	if err := run(); err != nil {
		slog.Error("news service failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
		if dsn == "" {
			return fmt.Errorf("DATABASE_URL is required for migrate")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := store.Migrate(ctx, dsn); err != nil {
			return err
		}
		fmt.Println("news migrations applied")
		return nil
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}

	storeKind := "memory"
	var st store.Store
	if cfg.DatabaseURL == "" {
		slog.Warn("DATABASE_URL is empty; using the in-memory store (data is not persisted)")
		st = store.NewMemoryStore()
	} else {
		storeKind = "postgres"
		if err := store.Migrate(context.Background(), cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		pg, err := store.NewPostgresStore(context.Background(), cfg.DatabaseURL)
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
	if cfg.Service.ServiceToken == "" {
		server.Logger().Warn("INTERNAL_SERVICE_TOKEN is empty; /internal/* returns 503 service_auth_unconfigured")
	}
	api.Register(server.Echo, st, api.Options{
		DefaultLang:   cfg.DefaultLang,
		PublicBaseURL: cfg.PublicBaseURL,
		ServiceToken:  cfg.Service.ServiceToken,
		Now:           time.Now,
	})
	server.Logger().Info("starting news service",
		"http_addr", cfg.Service.HTTPAddr,
		"internal_addr", cfg.Service.InternalAddr,
		"default_lang", cfg.DefaultLang,
		"public_base_url", cfg.PublicBaseURL,
		"store", storeKind,
	)
	return server.Run(context.Background())
}
