// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createLogger, installShutdown, type EnvSource } from "@axl-cloud/service-kit";
import { createApp } from "./app.ts";
import { loadConfig } from "./config.ts";
import { MemoryRepository } from "./memory-repository.ts";
import { runMigrations } from "./migrate.ts";
import { OxynoteClient } from "./oxynote-client.ts";
import { startOxynoteSyncScheduler } from "./oxynote-schedule.ts";
import {
  DisabledOxynoteSyncController,
  OxynoteSyncRunner,
  type OxynoteSyncController,
} from "./oxynote-sync.ts";
import { PostgresRepository } from "./postgres-repository.ts";
import type { AnnouncementRepository } from "./repository.ts";
import {
  HttpRecommendedVersionResolver,
  UnavailableRecommendedVersionResolver,
} from "./resolver.ts";

export async function main(env: EnvSource = process.env): Promise<void> {
  const config = loadConfig(env);
  const logger = createLogger({
    service: "announcements",
    level: config.logLevel,
    base: { version: config.serviceVersion },
  });

  let repo: AnnouncementRepository;
  if (config.databaseUrl !== undefined) {
    const postgresRepo = new PostgresRepository(config.databaseUrl);
    try {
      const migrationResult = await runMigrations(config.databaseUrl);
      logger.info("migrations_applied", {
        applied: migrationResult.applied.length,
        skipped: migrationResult.skipped.length,
      });
    } catch (error) {
      await postgresRepo.close();
      throw error;
    }
    repo = postgresRepo;
  } else {
    logger.warn("in_memory_repository_enabled", {
      reason: "DATABASE_URL is not configured",
    });
    repo = new MemoryRepository();
  }

  const resolver =
    config.updatesInternalUrl !== undefined
      ? new HttpRecommendedVersionResolver({
          baseUrl: config.updatesInternalUrl,
          token: config.updatesInternalToken,
          logger,
        })
      : new UnavailableRecommendedVersionResolver();

  const oxynoteEnabled = config.oxynoteMcpUrl !== undefined && config.oxynoteMcpToken !== undefined;
  let oxynoteSync: OxynoteSyncController;
  if (oxynoteEnabled) {
    const client = new OxynoteClient({
      url: config.oxynoteMcpUrl ?? "",
      token: config.oxynoteMcpToken ?? "",
      timeoutMs: config.oxynoteSyncTimeoutMs,
    });
    oxynoteSync = new OxynoteSyncRunner({
      repo,
      client,
      tag: config.oxynoteAnnouncementTag,
      intervalSeconds: config.oxynoteSyncIntervalSeconds,
    });
  } else {
    oxynoteSync = new DisabledOxynoteSyncController(
      config.oxynoteSyncIntervalSeconds,
      config.oxynoteAnnouncementTag,
    );
  }

  const app = createApp({
    repo,
    resolver,
    adminToken: config.adminToken,
    logger,
    version: config.serviceVersion,
    oxynoteSync,
  });

  app.listen({ hostname: config.host, port: config.port });
  const listeningPort = app.server?.port ?? config.port;
  logger.info("server_listening", { host: config.host, port: listeningPort });

  const scheduler = startOxynoteSyncScheduler({
    controller: oxynoteSync,
    enabled: oxynoteEnabled,
    syncOnStart: config.oxynoteSyncOnStart,
    intervalSeconds: config.oxynoteSyncIntervalSeconds,
    logger,
  });
  installShutdown(
    {
      stop: (closeActiveConnections?: boolean) => {
        scheduler.stop();
        return app.stop(closeActiveConnections);
      },
    },
    { logger },
  );
}

if (import.meta.main) {
  try {
    await main();
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    process.stderr.write(
      `${JSON.stringify({
        level: "error",
        service: "announcements",
        msg: "startup_failed",
        error_message: message,
      })}\n`,
    );
    process.exitCode = 1;
  }
}
