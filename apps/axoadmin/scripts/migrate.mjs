#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Applies SQL migrations for the `axoadmin` schema in filename order under a
// transaction-scoped Postgres advisory lock. Applied versions are recorded in
// `axoadmin.schema_migrations`, so reruns are idempotent.
//
// Usage:
//   ADMIN_DATABASE_URL=postgres://axoadmin:...@db:5432/axl_cloud?sslmode=disable \
//   node scripts/migrate.mjs

import { readFile, readdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import postgres from "postgres";

/** Arbitrary fixed key used with `pg_advisory_xact_lock` to serialize migration runs. */
const MIGRATION_LOCK_KEY = 4_812_026_124;
const MIGRATION_FILE_RE = /^\d{4}_[A-Za-z0-9_-]+\.sql$/;
const MIGRATIONS_DIR = join(dirname(fileURLToPath(import.meta.url)), "..", "db", "migrations");

async function readMigrationFiles(migrationsDir) {
  const entries = await readdir(migrationsDir, { withFileTypes: true });
  const names = entries
    .filter((entry) => entry.isFile() && MIGRATION_FILE_RE.test(entry.name))
    .map((entry) => entry.name)
    .sort();
  const files = [];
  for (const name of names) {
    files.push({ name, sql: await readFile(join(migrationsDir, name), "utf8") });
  }
  return files;
}

async function main() {
  const databaseUrl = (process.env.ADMIN_DATABASE_URL ?? "").trim();
  if (!databaseUrl) {
    throw new Error(
      "ADMIN_DATABASE_URL is required (cluster Postgres admin role connection string with access to the axoadmin schema)",
    );
  }

  const files = await readMigrationFiles(MIGRATIONS_DIR);
  const sqlClient = postgres(databaseUrl, { max: 1, onnotice: () => {} });
  try {
    const result = await sqlClient.begin(async (tx) => {
      await tx`SELECT pg_advisory_xact_lock(${MIGRATION_LOCK_KEY}::bigint)`;
      await tx`CREATE SCHEMA IF NOT EXISTS axoadmin`;
      await tx`
        CREATE TABLE IF NOT EXISTS axoadmin.schema_migrations (
          version text PRIMARY KEY,
          applied_at timestamptz NOT NULL DEFAULT now()
        )
      `;
      const appliedRows = await tx`
        SELECT version FROM axoadmin.schema_migrations
      `;
      const appliedSet = new Set(appliedRows.map((row) => row.version));
      const applied = [];
      const skipped = [];
      for (const file of files) {
        if (appliedSet.has(file.name)) {
          skipped.push(file.name);
          continue;
        }
        await tx.unsafe(file.sql);
        await tx`
          INSERT INTO axoadmin.schema_migrations (version) VALUES (${file.name})
        `;
        applied.push(file.name);
      }
      return { applied, skipped };
    });

    process.stdout.write(
      `${JSON.stringify({
        event: "migrations_complete",
        schema: "axoadmin",
        applied: result.applied,
        skipped: result.skipped,
      })}\n`,
    );
  } finally {
    await sqlClient.end({ timeout: 5 });
  }
}

try {
  await main();
} catch (error) {
  const message = error instanceof Error ? error.message : String(error);
  console.error(`axoadmin migrate failed: ${message}`);
  process.exitCode = 1;
}
