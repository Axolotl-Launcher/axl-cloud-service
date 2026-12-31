// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { readFile, readdir } from "node:fs/promises";
import { join } from "node:path";
import postgres from "postgres";
import { requireEnv } from "@axl-cloud/service-kit";

/** Arbitrary fixed key used with `pg_advisory_xact_lock` to serialize migration runs. */
export const MIGRATION_LOCK_KEY = 4_812_026_123;

const MIGRATION_FILE_RE = /^\d{4}_[A-Za-z0-9_-]+\.sql$/;

export interface RunMigrationsOptions {
  /** Directory containing `*.sql` migrations. Defaults to `./migrations`. */
  migrationsDir?: string | undefined;
}

export interface RunMigrationsResult {
  applied: string[];
  skipped: string[];
}

async function readMigrationFiles(
  migrationsDir: string,
): Promise<Array<{ name: string; sql: string }>> {
  const entries = await readdir(migrationsDir, { withFileTypes: true });
  const names = entries
    .filter((entry) => entry.isFile() && MIGRATION_FILE_RE.test(entry.name))
    .map((entry) => entry.name)
    .sort();
  const files: Array<{ name: string; sql: string }> = [];
  for (const name of names) {
    const sql = await readFile(join(migrationsDir, name), "utf8");
    files.push({ name, sql });
  }
  return files;
}

/**
 * Applies pending SQL migrations idempotently under a transaction-scoped
 * Postgres advisory lock. Applied versions are recorded in
 * `announcements.schema_migrations`.
 */
export async function runMigrations(
  databaseUrl: string,
  options: RunMigrationsOptions = {},
): Promise<RunMigrationsResult> {
  const migrationsDir = options.migrationsDir ?? join(import.meta.dir, "migrations");
  const files = await readMigrationFiles(migrationsDir);
  const sqlClient = postgres(databaseUrl, { max: 1, onnotice: () => {} });
  try {
    const result = await sqlClient.begin(async (tx) => {
      await tx`SELECT pg_advisory_xact_lock(${MIGRATION_LOCK_KEY}::bigint)`;
      await tx`CREATE SCHEMA IF NOT EXISTS announcements`;
      await tx`
        CREATE TABLE IF NOT EXISTS announcements.schema_migrations (
          version text PRIMARY KEY,
          applied_at timestamptz NOT NULL DEFAULT now()
        )
      `;
      const appliedRows = await tx<{ version: string }[]>`
        SELECT version FROM announcements.schema_migrations
      `;
      const appliedSet = new Set(appliedRows.map((row) => row.version));
      const applied: string[] = [];
      const skipped: string[] = [];
      for (const file of files) {
        if (appliedSet.has(file.name)) {
          skipped.push(file.name);
          continue;
        }
        await tx.unsafe(file.sql);
        await tx`
          INSERT INTO announcements.schema_migrations (version) VALUES (${file.name})
        `;
        applied.push(file.name);
      }
      return { applied, skipped };
    });
    return result as RunMigrationsResult;
  } finally {
    await sqlClient.end({ timeout: 5 });
  }
}

async function main(): Promise<void> {
  const databaseUrl = requireEnv("DATABASE_URL");
  const result = await runMigrations(databaseUrl);
  process.stdout.write(
    `${JSON.stringify({
      event: "migrations_complete",
      applied: result.applied,
      skipped: result.skipped,
    })}\n`,
  );
}

if (import.meta.main) {
  try {
    await main();
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    process.stderr.write(`${JSON.stringify({ event: "migrations_failed", error: message })}\n`);
    process.exitCode = 1;
  }
}
