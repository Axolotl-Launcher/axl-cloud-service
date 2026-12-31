// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { installShutdown, type EnvSource } from "@axl-cloud/service-kit";
import { createApp } from "./app.ts";
import { createRuntime } from "./runtime.ts";
import { startScheduler, type SchedulerHandle } from "./scheduler.ts";

/**
 * Starts the internal ops HTTP service and (unless `NEWS_SYNC_INTERVAL=0`)
 * the periodic sync scheduler. Graceful shutdown stops the HTTP server via
 * service-kit `installShutdown`; the scheduler timer is unref'd and cleared on
 * SIGINT/SIGTERM.
 */
export async function main(env: EnvSource = process.env): Promise<void> {
  const runtime = createRuntime(env);
  const { config, logger, pipeline } = runtime;
  const app = createApp({ pipeline, config, logger });
  app.listen({ hostname: config.host, port: config.port });
  const listeningPort = app.server?.port ?? config.port;
  logger.info("server_listening", {
    host: config.host,
    port: listeningPort,
    sync_interval_seconds: config.syncIntervalSeconds,
    translator: config.translator,
    state: config.statePath ?? "memory",
  });

  let scheduler: SchedulerHandle | undefined;
  if (config.syncIntervalSeconds > 0) {
    scheduler = startScheduler({
      intervalSeconds: config.syncIntervalSeconds,
      logger,
      run: async () => {
        await pipeline.runSync();
      },
    });
    logger.info("scheduler_started", { interval_seconds: config.syncIntervalSeconds });
  } else {
    logger.info("scheduler_disabled", { reason: "NEWS_SYNC_INTERVAL is 0" });
  }

  const stopScheduler = (): void => {
    scheduler?.stop();
  };
  process.once("SIGINT", stopScheduler);
  process.once("SIGTERM", stopScheduler);
  installShutdown(app, { logger });
}

if (import.meta.main) {
  try {
    await main();
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    process.stderr.write(
      `${JSON.stringify({
        level: "error",
        service: "axl-news-pipeline",
        msg: "startup_failed",
        error_message: message,
      })}\n`,
    );
    process.exitCode = 1;
  }
}
