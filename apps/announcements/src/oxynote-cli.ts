// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { EnvSource } from "@axl-cloud/service-kit";
import { loadConfig } from "./config.ts";
import { MemoryRepository } from "./memory-repository.ts";
import { runMigrations } from "./migrate.ts";
import { OxynoteClient, type OxynoteMcpClient } from "./oxynote-client.ts";
import { OxynoteSyncRunner } from "./oxynote-sync.ts";
import { PostgresRepository } from "./postgres-repository.ts";
import type { AnnouncementRepository } from "./repository.ts";

export interface OxynoteCliDependencies {
  env?: EnvSource | undefined;
  client?: OxynoteMcpClient | undefined;
  now?: (() => Date) | undefined;
  stdout?: ((line: string) => void) | undefined;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/**
 * Runs a single Oxynote sync and writes one JSON summary line to stdout.
 * Returns 0 for a completed run (even with rejected groups) and 1 for fatal
 * errors.
 */
export async function runOxynoteCli(deps: OxynoteCliDependencies = {}): Promise<number> {
  const env = deps.env ?? process.env;
  const write = deps.stdout ?? ((line: string) => process.stdout.write(line));

  let config;
  try {
    config = loadConfig(env);
  } catch (error) {
    write(
      `${JSON.stringify({ ok: false, error: { code: "config_error", message: errorMessage(error) } })}\n`,
    );
    return 1;
  }
  if (config.oxynoteMcpUrl === undefined || config.oxynoteMcpToken === undefined) {
    write(
      `${JSON.stringify({
        ok: false,
        error: {
          code: "oxynote_sync_disabled",
          message: "OXYNOTE_MCP_URL and OXYNOTE_MCP_TOKEN are required",
        },
      })}\n`,
    );
    return 1;
  }

  let postgresRepo: PostgresRepository | undefined;
  try {
    let repo: AnnouncementRepository;
    if (config.databaseUrl !== undefined) {
      postgresRepo = new PostgresRepository(config.databaseUrl);
      await runMigrations(config.databaseUrl);
      repo = postgresRepo;
    } else {
      repo = new MemoryRepository();
    }
    const client =
      deps.client ??
      new OxynoteClient({
        url: config.oxynoteMcpUrl,
        token: config.oxynoteMcpToken,
        timeoutMs: config.oxynoteSyncTimeoutMs,
      });
    const runner = new OxynoteSyncRunner({
      repo,
      client,
      tag: config.oxynoteAnnouncementTag,
      now: deps.now,
      intervalSeconds: config.oxynoteSyncIntervalSeconds,
    });
    const summary = await runner.run();
    write(`${JSON.stringify(summary)}\n`);
    return summary.ok ? 0 : 1;
  } catch (error) {
    write(
      `${JSON.stringify({ ok: false, error: { code: "sync_failed", message: errorMessage(error) } })}\n`,
    );
    return 1;
  } finally {
    if (postgresRepo !== undefined) await postgresRepo.close();
  }
}

if (import.meta.main) {
  process.exitCode = await runOxynoteCli();
}
