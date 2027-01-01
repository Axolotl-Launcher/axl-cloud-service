// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/legacyimport"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
)

func runImportLegacy(args []string) int {
	fs := flag.NewFlagSet("import-legacy", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	originDefault := strings.TrimSpace(os.Getenv("LEGACY_UPDATE_ORIGIN"))
	distDefault := strings.TrimSpace(os.Getenv("LEGACY_DIST_BASE"))
	fetchDefault := strings.TrimSpace(os.Getenv("LEGACY_FETCH_BASE"))
	assetsDefault := strings.TrimSpace(os.Getenv("ASSETS_INTERNAL_URL"))
	if assetsDefault == "" {
		assetsDefault = defaultAssetsInternalURL
	}
	tokenDefault := strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN"))

	var (
		legacyOrigin string
		legacyDist   string
		legacyFetch  string
		assetsURL    string
		token        string
		only         string
		dryRun       bool
		skipAssets   bool
		prunedAssets bool
		timeout      time.Duration
	)
	fs.StringVar(&legacyOrigin, "legacy-origin", originDefault, "legacy update server API base URL (env LEGACY_UPDATE_ORIGIN)")
	fs.StringVar(&legacyDist, "legacy-dist-base", distDefault, "public legacy download base URL stored in source_url (default <legacy-origin>/dist; env LEGACY_DIST_BASE)")
	fs.StringVar(&legacyFetch, "legacy-fetch-base", fetchDefault, "URL prefix used to download artifacts/signatures, e.g. a loopback mirror (default --legacy-dist-base; env LEGACY_FETCH_BASE)")
	fs.StringVar(&assetsURL, "assets-internal-url", assetsDefault, "assets service internal base URL (env ASSETS_INTERNAL_URL)")
	fs.StringVar(&token, "internal-service-token", tokenDefault, "internal service bearer token (env INTERNAL_SERVICE_TOKEN)")
	fs.StringVar(&only, "only", "", "comma-separated version list to import")
	fs.BoolVar(&dryRun, "dry-run", false, "fetch and report planned imports without touching the database or assets service")
	fs.BoolVar(&skipAssets, "skip-assets", false, "do not stage artifacts in the assets service (artifacts are imported ready=false)")
	fs.BoolVar(&prunedAssets, "pruned-assets", false, "register metadata-only pruned manifests in assets (no downloads) so /dist uses GitHub 302 fallback")
	fs.DurationVar(&timeout, "timeout", legacyimport.DefaultTimeout, "timeout per HTTP call")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "import-legacy: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 1
	}

	origin := strings.TrimRight(strings.TrimSpace(legacyOrigin), "/")
	if origin == "" {
		fmt.Fprintln(os.Stderr, "import-legacy: --legacy-origin (or LEGACY_UPDATE_ORIGIN) is required")
		return 1
	}
	distBase := strings.TrimSpace(legacyDist)
	if distBase == "" {
		distBase = origin + "/dist"
	}
	onlyList := []string{}
	for _, part := range strings.Split(only, ",") {
		if s := strings.TrimSpace(part); s != "" {
			onlyList = append(onlyList, s)
		}
	}
	opts := legacyimport.Options{
		LegacyOrigin:         origin,
		LegacyDistBase:       strings.TrimRight(distBase, "/"),
		LegacyFetchBase:      strings.TrimRight(strings.TrimSpace(legacyFetch), "/"),
		AssetsInternalURL:    strings.TrimSpace(assetsURL),
		InternalServiceToken: strings.TrimSpace(token),
		Only:                 onlyList,
		DryRun:               dryRun,
		SkipAssets:           skipAssets,
		PrunedAssets:         prunedAssets,
		Timeout:              timeout,
	}

	ctx := context.Background()
	var deps legacyimport.Deps
	if !dryRun {
		dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
		if dsn == "" {
			fmt.Fprintln(os.Stderr, "import-legacy: DATABASE_URL is required unless --dry-run is set")
			return 1
		}
		if !skipAssets && opts.InternalServiceToken == "" {
			fmt.Fprintln(os.Stderr, "import-legacy: --internal-service-token (or INTERNAL_SERVICE_TOKEN) is required unless --skip-assets or --dry-run is set")
			return 1
		}
		if skipAssets && prunedAssets {
			fmt.Fprintln(os.Stderr, "import-legacy: --pruned-assets cannot be combined with --skip-assets")
			return 1
		}
		if err := store.Migrate(ctx, dsn); err != nil {
			fmt.Fprintf(os.Stderr, "import-legacy: migrate database: %v\n", err)
			return 1
		}
		pg, err := store.NewPostgresStore(ctx, dsn)
		if err != nil {
			fmt.Fprintf(os.Stderr, "import-legacy: connect database: %v\n", err)
			return 1
		}
		defer pg.Close()
		deps.Store = pg
	}

	summary, err := legacyimport.Run(ctx, opts, deps)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import-legacy: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(summary); err != nil {
		fmt.Fprintf(os.Stderr, "import-legacy: write summary: %v\n", err)
		return 1
	}
	if summary.HasFailures() {
		return 1
	}
	return 0
}
