// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command gateway is the public entry point and request classifier for the
// Axolotl cloud ecosystem. It builds the shared servicekit server, mounts the
// gateway fallback handler and runs until interrupted.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/gateway/internal/app"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	cfg, err := app.LoadConfigFromEnv()
	if err != nil {
		slog.Error("invalid gateway configuration", "error", err)
		os.Exit(1)
	}

	var gateway *app.App
	srv, err := servicekit.New(
		cfg.ServiceKit,
		servicekit.WithRouteClassResolver(func(c *echo.Context) string {
			if gateway != nil {
				return gateway.RouteClassResolver(c)
			}
			return app.RouteClassResolver(c)
		}),
		// Request-context timeouts are applied per route class inside the
		// gateway so long-running /dist/* and /dl/* transfers are not cut off.
		servicekit.WithTimeoutMiddleware(false),
	)
	if err != nil {
		slog.Error("failed to initialize server", "error", err)
		os.Exit(1)
	}

	gateway, err = app.New(cfg, app.WithLogger(srv.Echo.Logger))
	if err != nil {
		slog.Error("failed to initialize gateway", "error", err)
		os.Exit(1)
	}
	if err := gateway.Mount(srv.Echo); err != nil {
		_ = gateway.Close()
		slog.Error("failed to mount gateway handler", "error", err)
		os.Exit(1)
	}
	if srv.MetricsHandler() != nil {
		if err := srv.RegisterCollector(gateway.RoutingCollector()); err != nil {
			_ = gateway.Close()
			slog.Error("failed to register routing metrics", "error", err)
			os.Exit(1)
		}
	}
	if srv.Internal != nil {
		srv.Internal.GET("/internal/routing", func(c *echo.Context) error {
			return c.JSON(http.StatusOK, gateway.RoutingStatus())
		})
		srv.Internal.GET("/internal/probe", app.ProbeHandler())
	}

	srv.Echo.Logger.Info("gateway starting",
		"http_addr", cfg.ServiceKit.HTTPAddr,
		"internal_addr", cfg.ServiceKit.InternalAddr,
		"request_timeout", cfg.RequestTimeout,
		"cloudflare_only", cfg.CloudflareOnly,
		"rate_limit_disabled", cfg.RateLimitDisabled,
		"routing_file", cfg.RoutingFile,
		"routing_poll_interval", cfg.RoutingPollInterval,
	)
	runErr := srv.Run(context.Background())
	if err := gateway.Close(); err != nil {
		srv.Echo.Logger.Warn("gateway close failed", "error", err)
	}
	if runErr != nil {
		srv.Echo.Logger.Error("server stopped", "error", runErr)
		os.Exit(1)
	}
}
