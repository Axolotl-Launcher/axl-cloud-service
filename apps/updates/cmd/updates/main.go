// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command updates serves the Axolotl Cloud updates service.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/api"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	if err := run(); err != nil {
		slog.Error("updates service failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		dsn := os.Getenv("DATABASE_URL")
		if strings.TrimSpace(dsn) == "" {
			return fmt.Errorf("DATABASE_URL is required for migrate")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := store.Migrate(ctx, dsn); err != nil {
			return err
		}
		fmt.Println("updates migrations applied")
		return nil
	}

	cfg, err := loadServiceConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	var st store.Store
	if dsn == "" {
		slog.Warn("DATABASE_URL is empty; using the in-memory store (data is not persisted)")
		st = store.NewMemoryStore()
	} else {
		if err := store.Migrate(ctx, dsn); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		pg, err := store.NewPostgresStore(ctx, dsn)
		if err != nil {
			return err
		}
		st = pg
	}
	defer st.Close()

	latestCacheSeconds := api.DefaultLatestCacheSeconds
	if raw := strings.TrimSpace(os.Getenv("LATEST_CACHE_SECONDS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return fmt.Errorf("LATEST_CACHE_SECONDS must be a non-negative integer")
		}
		latestCacheSeconds = n
	}
	cdnHeaderCacheKey := false
	if raw := strings.TrimSpace(os.Getenv("LATEST_CDN_HEADER_CACHE_KEY")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("LATEST_CDN_HEADER_CACHE_KEY must be true or false")
		}
		cdnHeaderCacheKey = v
	}

	server, err := servicekit.New(cfg,
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return st.Ping(ctx)
		}),
	)
	if err != nil {
		return err
	}
	api.Register(server.Echo, st, api.Options{
		AdminToken:              cfg.AdminToken,
		HelpURL:                 strings.TrimSpace(os.Getenv("UPDATES_HELP_URL")),
		PublicDistBaseURL:       strings.TrimSpace(os.Getenv("PUBLIC_DIST_BASE_URL")),
		MirrorsPublicBaseURL:    strings.TrimSpace(os.Getenv("MIRRORS_PUBLIC_BASE_URL")),
		LatestCacheSeconds:      latestCacheSeconds,
		LatestCDNHeaderCacheKey: cdnHeaderCacheKey,
	})
	return server.Run(ctx)
}

func loadServiceConfig() (servicekit.Config, error) {
	lookup := func(key string) (string, bool) {
		switch key {
		case servicekit.EnvServiceName:
			if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return "axl-updates", true
		case servicekit.EnvHTTPAddr:
			if v, ok := os.LookupEnv("UPDATES_HTTP_ADDR"); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return ":8082", true
		case servicekit.EnvInternalAddr:
			if v, ok := os.LookupEnv(key); ok {
				return v, true
			}
			return ":9092", true
		default:
			return os.LookupEnv(key)
		}
	}
	return servicekit.ConfigFromLookupEnv(lookup)
}
