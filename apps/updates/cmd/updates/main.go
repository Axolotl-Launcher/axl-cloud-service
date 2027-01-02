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
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/publisher"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

const defaultAssetsInternalURL = "http://127.0.0.1:8083"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "import-legacy" {
		os.Exit(runImportLegacy(os.Args[2:]))
	}
	if err := run(); err != nil {
		slog.Error("updates service failed", "error", err)
		os.Exit(1)
	}
}

func envDefault(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return def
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
	rootCtx := context.Background()

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	var st store.Store
	if dsn == "" {
		slog.Warn("DATABASE_URL is empty; using the in-memory store (data is not persisted)")
		st = store.NewMemoryStore()
	} else {
		if err := store.Migrate(rootCtx, dsn); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		pg, err := store.NewPostgresStore(rootCtx, dsn)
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
	pollInterval := publisher.DefaultPollInterval
	if raw := strings.TrimSpace(os.Getenv("UPDATES_TASK_POLL_INTERVAL")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return fmt.Errorf("UPDATES_TASK_POLL_INTERVAL must be a positive Go duration (for example 2s)")
		}
		pollInterval = d
	}
	webhookMaxAge := api.DefaultWebhookMaxAge
	if raw := strings.TrimSpace(os.Getenv("WEBHOOK_MAX_AGE_SECONDS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return fmt.Errorf("WEBHOOK_MAX_AGE_SECONDS must be a positive integer")
		}
		webhookMaxAge = time.Duration(n) * time.Second
	}

	assetsURL, hasAssetsURL := os.LookupEnv("ASSETS_INTERNAL_URL")
	if !hasAssetsURL {
		assetsURL = defaultAssetsInternalURL
	}
	assetsURL = strings.TrimSpace(assetsURL)

	legacyWebhookSecret := strings.TrimSpace(os.Getenv("WEBHOOK_SECRET"))
	if legacyWebhookSecret == "" {
		legacyWebhookSecret = cfg.WebhookSecret
	}
	var approved []string
	if raw := strings.TrimSpace(os.Getenv("UPDATES_APPROVED_PRERELEASE")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(part); s != "" {
				approved = append(approved, s)
			}
		}
	}
	publicDistBase := strings.TrimSpace(os.Getenv("PUBLIC_DIST_BASE_URL"))
	if publicDistBase == "" {
		publicDistBase = api.DefaultPublicDistBaseURL
	}
	opts := api.Options{
		AdminToken:              cfg.AdminToken,
		HelpURL:                 strings.TrimSpace(os.Getenv("UPDATES_HELP_URL")),
		PublicDistBaseURL:       publicDistBase,
		MirrorsPublicBaseURL:    strings.TrimSpace(os.Getenv("MIRRORS_PUBLIC_BASE_URL")),
		LatestCacheSeconds:      latestCacheSeconds,
		LatestCDNHeaderCacheKey: cdnHeaderCacheKey,
		InternalServiceToken:    cfg.ServiceToken,
		AssetsInternalURL:       assetsURL,
		WebhookSecret:           cfg.WebhookSecret,
		LegacyWebhookSecret:     legacyWebhookSecret,
		WebhookMaxAge:           webhookMaxAge,
		WebhookRepo:             envDefault("UPDATES_WEBHOOK_REPO", api.DefaultGitHubRepo),
		GitHubRepo:              envDefault("GITHUB_REPO", api.DefaultGitHubRepo),
		GitHubToken:             strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		BetaTagPattern:          envDefault("UPDATES_BETA_TAG_REGEX", api.DefaultBetaTagPattern),
		CanaryTagPattern:        envDefault("UPDATES_CANARY_TAG_REGEX", api.DefaultCanaryTagPattern),
		ApprovedPrereleases:     approved,
	}
	if err := opts.Validate(); err != nil {
		return err
	}

	server, err := servicekit.New(cfg,
		servicekit.WithReadinessCheck("store", func(ctx context.Context) error {
			return st.Ping(ctx)
		}),
	)
	if err != nil {
		return err
	}
	assets := assetsclient.New(assetsURL, cfg.ServiceToken, nil)
	worker := publisher.New(st, publisher.Config{
		PollInterval: pollInterval,
		Assets:       assets,
		Now:          time.Now,
		Logger:       server.Logger(),
	})
	opts.AssetsClient = assets
	opts.Worker = worker
	opts.Auth = server

	api.Register(server.Echo, st, opts)

	workerCtx, cancelWorker := context.WithCancel(rootCtx)
	defer cancelWorker()
	publisherEnabled, err := strconv.ParseBool(envDefault("UPDATES_PUBLISHER_ENABLED", "true"))
	if err != nil {
		return fmt.Errorf("UPDATES_PUBLISHER_ENABLED must be true or false")
	}
	if publisherEnabled {
		go worker.Run(workerCtx)
	}

	err = server.Run(rootCtx)
	cancelWorker()
	return err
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
