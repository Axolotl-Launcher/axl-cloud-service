// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command mirrors serves the Axolotl Cloud mirrors service: the mirror
// registry, public download source resolution and the mirror agent protocol.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/api"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/config"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	if err := run(); err != nil {
		slog.Error("mirrors service failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		dsn := strings.TrimSpace(os.Getenv(config.EnvDatabaseURL))
		if dsn == "" {
			return fmt.Errorf("DATABASE_URL is required for migrate")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := store.Migrate(ctx, dsn); err != nil {
			return err
		}
		fmt.Println("mirrors migrations applied")
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()

	var st store.Store
	if cfg.DatabaseURL == "" {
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

	userAgent := "axl-mirrors"
	if cfg.Service.Version != "" {
		userAgent += "/" + cfg.Service.Version
	}
	catalogClient, err := catalog.NewHTTPClient(catalog.ClientOptions{
		BaseURL:      cfg.UpdatesInternalURL,
		ServiceToken: cfg.InternalServiceToken,
		CacheTTL:     cfg.UpdatesCacheTTL,
		StaleGrace:   catalog.DefaultStaleGrace,
		Timeout:      catalog.DefaultTimeout,
		UserAgent:    userAgent,
	})
	if err != nil {
		return err
	}

	trustedProxies, err := servicekit.ParseCIDRs(cfg.Service.TrustedProxyCIDRs)
	if err != nil {
		return fmt.Errorf("parse TRUSTED_PROXY_CIDRS: %w", err)
	}

	server, err := servicekit.New(cfg.Service,
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return st.Ping(ctx)
		}),
	)
	if err != nil {
		return err
	}
	logger := server.Logger()
	if cfg.DatabaseURL == "" {
		logger.Warn("DATABASE_URL is empty; using the in-memory store (data is not persisted)")
	}
	if cfg.Service.AdminToken == "" && !cfg.Service.OIDCEnabled() {
		logger.Warn("ADMIN_TOKEN and OIDC are not configured; admin API requests respond with 503 admin_auth_unconfigured")
	}
	if cfg.InternalServiceToken == "" {
		logger.Warn("INTERNAL_SERVICE_TOKEN is empty; updates internal API requests are sent without a bearer token")
	}
	if cfg.ManifestKeyEphemeral {
		logger.Warn("MIRROR_MANIFEST_SIGNING_KEY is not configured; using an ephemeral Ed25519 manifest signing key")
	}

	api.Register(server.Echo, st, api.Options{
		AdminToken:                cfg.Service.AdminToken,
		Auth:                      server,
		Catalog:                   catalogClient,
		HeartbeatTTL:              cfg.HeartbeatTTL,
		DefaultRegion:             cfg.DefaultRegion,
		GeoRules:                  cfg.GeoRules,
		TrustedProxies:            trustedProxies,
		ManifestKey:               cfg.ManifestSigningKey,
		ManifestKeyID:             cfg.ManifestKeyID,
		ResolveTTL:                api.DefaultResolveTTL,
		ResolveCacheMaxAgeSeconds: api.DefaultResolveCacheMaxAge,
		HeartbeatIntervalSeconds:  api.DefaultHeartbeatInterval,
		RetryAfterSeconds:         api.DefaultRetryAfterSeconds,
	})
	return server.Run(ctx)
}
