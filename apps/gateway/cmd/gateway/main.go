// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command gateway is the public entry point and request classifier for the
// Axolotl cloud ecosystem. Route classification and proxying are implemented
// in the M1 milestone; this bootstrap wires the shared service kit.
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	cfg, err := servicekit.LoadConfigFromEnv()
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	srv, err := servicekit.New(cfg)
	if err != nil {
		slog.Error("failed to initialize server", "error", err)
		os.Exit(1)
	}
	if err := srv.Run(context.Background()); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
