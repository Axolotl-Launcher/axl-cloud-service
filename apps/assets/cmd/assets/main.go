// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command assets serves the Axolotl Cloud assets service: the origin/blob
// store for launcher artifacts and signatures, the public /dist route and the
// internal release staging/prune/revoke API.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/api"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/config"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	if err := run(); err != nil {
		slog.Error("assets service failed", "error", err)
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
		fmt.Println("assets migrations applied")
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()

	var st store.Store
	if cfg.DatabaseURL == "" {
		slog.Warn("DATABASE_URL is empty; using the in-memory store (manifest is not persisted)")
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

	svc, err := blob.New(st, blob.Options{
		DistRoot:         cfg.DistRoot,
		MaxArtifactBytes: cfg.MaxArtifactBytes,
		DownloadTimeout:  cfg.DownloadTimeout,
		ReadOnly:         cfg.ReadOnly,
	})
	if err != nil {
		return err
	}

	checkRoot := svc.CheckWritable
	if cfg.ReadOnly {
		checkRoot = svc.CheckReadable
	}
	server, err := servicekit.New(cfg.Service,
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return st.Ping(ctx)
		}),
		servicekit.WithReadinessCheck("dist_root", checkRoot),
		// Public /dist streams large artifacts and the internal stage
		// endpoint applies ASSETS_DOWNLOAD_TIMEOUT itself, so the short
		// global request timeout is disabled.
		servicekit.WithTimeoutMiddleware(false),
	)
	if err != nil {
		return err
	}

	api.Register(server.Echo, svc, api.Options{
		ServiceToken:          cfg.InternalServiceToken,
		CloudflareOnly:        cfg.CloudflareOnly,
		ReadOnly:              cfg.ReadOnly,
		AllowRevokedDownloads: cfg.AllowRevokedDownloads,
		GitHubRepo:            cfg.GitHubRepo,
		DistServer:            cfg.DistServer,
	})

	slog.Info("starting assets service",
		"service", cfg.Service.ServiceName,
		"version", cfg.Service.Version,
		"http_addr", cfg.Service.HTTPAddr,
		"internal_addr", cfg.Service.InternalAddr,
		"dist_root", svc.DistRoot(),
		"cloudflare_only", cfg.CloudflareOnly,
		"allow_revoked_downloads", cfg.AllowRevokedDownloads,
		"github_repo", cfg.GitHubRepo,
		"dist_server_set", cfg.DistServer != "",
		"database_configured", cfg.DatabaseURL != "",
		"service_token_set", cfg.InternalServiceToken != "",
		"max_artifact_bytes", cfg.MaxArtifactBytes,
		"download_timeout", cfg.DownloadTimeout.String(),
	)
	return server.Run(ctx)
}
