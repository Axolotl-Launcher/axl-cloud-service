#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// One-time migration helper: copies legacy Supabase `public.audit_logs` rows
// into cluster Postgres `axoadmin.audit_logs`.
//
// Default mode is a read-only preview: it loads and prints the row count and a
// small sample without touching Postgres. Pass `--execute` only after reviewing
// output and running `pnpm --filter @axl-cloud/axoadmin db:migrate`.
//
// Usage:
//   # preview from Supabase REST (paginated)
//   SUPABASE_URL=https://<project>.supabase.co \
//   SUPABASE_SERVICE_ROLE_KEY=<service-role-key> \
//   node scripts/migrate-supabase-audit-logs.mjs
//
//   # preview from a JSON export instead of REST
//   node scripts/migrate-supabase-audit-logs.mjs --file audit-logs.json
//
//   # after review, insert missing rows preserving id and timestamps
//   ADMIN_DATABASE_URL=postgres://axoadmin:...@db:5432/axl_cloud?sslmode=disable \
//   SUPABASE_URL=https://<project>.supabase.co \
//   SUPABASE_SERVICE_ROLE_KEY=<service-role-key> \
//   node scripts/migrate-supabase-audit-logs.mjs --execute
//
// Options:
//   --file <path>   read exported Supabase audit_logs rows from a JSON array
//   --execute       insert into axoadmin.audit_logs (default is preview)
//
// Rows are inserted with ON CONFLICT (id) DO NOTHING, so the script is
// idempotent and never overwrites rows already stored in the cluster.

import { readFile } from "node:fs/promises";
import postgres from "postgres";

const PAGE_SIZE = 1000;
const SUPABASE_MAX_PAGES = 10000;

function flagValue(name) {
  const index = process.argv.indexOf(name);
  if (index === -1) return undefined;
  const value = process.argv[index + 1];
  if (value === undefined || value.startsWith("--")) throw new Error(`${name} requires a value`);
  return value;
}

function hasFlag(name) {
  return process.argv.includes(name);
}

function singleLine(value) {
  return typeof value === "string" ? value.replace(/\s+/g, " ").trim() : "";
}

function normalizeRow(raw, index) {
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) {
    throw new Error(`row ${index}: expected an object`);
  }
  const id = typeof raw.id === "string" ? raw.id.trim() : "";
  if (id === "") throw new Error(`row ${index}: id is required`);
  const actorName = typeof raw.actor_name === "string" ? raw.actor_name : "";
  if (actorName.trim() === "") throw new Error(`row ${index} (${id}): actor_name is required`);
  const actorEmail = typeof raw.actor_email === "string" ? raw.actor_email : null;
  const action = typeof raw.action === "string" ? raw.action : "";
  if (action.trim() === "") throw new Error(`row ${index} (${id}): action is required`);
  const resourceType = typeof raw.resource_type === "string" ? raw.resource_type : "";
  if (resourceType.trim() === "")
    throw new Error(`row ${index} (${id}): resource_type is required`);
  const resourceId = typeof raw.resource_id === "string" ? raw.resource_id : null;
  const details =
    raw.details === null || raw.details === undefined
      ? {}
      : typeof raw.details === "string"
        ? JSON.parse(raw.details)
        : raw.details;
  if (typeof details !== "object" || details === null || Array.isArray(details)) {
    throw new Error(`row ${index} (${id}): details must be a JSON object`);
  }
  const createdAt = typeof raw.created_at === "string" ? raw.created_at : "";
  if (createdAt.trim() === "" || Number.isNaN(Date.parse(createdAt))) {
    throw new Error(`row ${index} (${id}): created_at must be an ISO timestamp`);
  }
  return {
    id,
    actor_name: actorName,
    actor_email: actorEmail,
    action,
    resource_type: resourceType,
    resource_id: resourceId,
    details,
    created_at: createdAt,
  };
}

async function loadFromFile(file) {
  const parsed = JSON.parse(await readFile(file, "utf8"));
  const rows = Array.isArray(parsed)
    ? parsed
    : parsed && Array.isArray(parsed.rows)
      ? parsed.rows
      : null;
  if (!rows)
    throw new Error(
      "--file must contain a JSON array of audit_logs rows (or an object with a rows array)",
    );
  return { source: `file:${file}`, rows };
}

async function loadFromSupabase() {
  const supabaseUrl = (process.env.SUPABASE_URL || process.env.NEXT_PUBLIC_SUPABASE_URL || "")
    .trim()
    .replace(/\/+$/, "");
  const key = (process.env.SUPABASE_SERVICE_ROLE_KEY || "").trim();
  if (!supabaseUrl || !key) {
    throw new Error(
      "Set SUPABASE_URL (or NEXT_PUBLIC_SUPABASE_URL) and SUPABASE_SERVICE_ROLE_KEY, or pass --file <export.json>",
    );
  }
  const rows = [];
  for (let page = 0; page < SUPABASE_MAX_PAGES; page += 1) {
    const offset = page * PAGE_SIZE;
    const url = `${supabaseUrl}/rest/v1/audit_logs?select=*&order=created_at.asc,id.asc&limit=${PAGE_SIZE}&offset=${offset}`;
    const response = await fetch(url, {
      headers: { apikey: key, authorization: `Bearer ${key}`, accept: "application/json" },
      signal: AbortSignal.timeout(15000),
    });
    if (!response.ok) {
      const detail = singleLine(await response.text()).slice(0, 200);
      throw new Error(
        `Supabase audit_logs export failed with HTTP ${response.status}${detail ? `: ${detail}` : ""}`,
      );
    }
    const batch = await response.json();
    if (!Array.isArray(batch))
      throw new Error("Supabase audit_logs export did not return an array");
    rows.push(...batch);
    if (batch.length < PAGE_SIZE) return { source: "supabase-rest", rows };
  }
  throw new Error(`Supabase audit_logs export exceeded ${SUPABASE_MAX_PAGES} pages`);
}

function printSample(rows) {
  for (const row of rows.slice(0, 5)) {
    console.log(
      `[preview] id=${row.id} created_at=${row.created_at} actor=${JSON.stringify(row.actor_name)} action=${JSON.stringify(row.action)} resource=${JSON.stringify(row.resource_type)} resource_id=${JSON.stringify(row.resource_id)}`,
    );
  }
}

function previewSummary(source, rows) {
  return {
    event: "audit_logs_migration_preview",
    mode: "preview",
    source,
    total: rows.length,
    sample: rows.slice(0, 5).map((row) => ({
      id: row.id,
      created_at: row.created_at,
      actor_name: row.actor_name,
      actor_email: row.actor_email,
      action: row.action,
      resource_type: row.resource_type,
      resource_id: row.resource_id,
    })),
  };
}

async function executeMigration(rows) {
  const databaseUrl = (process.env.ADMIN_DATABASE_URL ?? "").trim();
  if (!databaseUrl) {
    throw new Error("ADMIN_DATABASE_URL is required with --execute");
  }
  const sql = postgres(databaseUrl, { max: 1, onnotice: () => {} });
  try {
    return await sql.begin(async (tx) => {
      let inserted = 0;
      for (const [index, row] of rows.entries()) {
        try {
          const result = await tx`
            INSERT INTO axoadmin.audit_logs
              (id, actor_name, actor_email, action, resource_type, resource_id, details, created_at)
            VALUES (
              ${row.id}::uuid,
              ${row.actor_name},
              ${row.actor_email},
              ${row.action},
              ${row.resource_type},
              ${row.resource_id},
              ${tx.json(row.details)},
              ${row.created_at}::timestamptz
            )
            ON CONFLICT (id) DO NOTHING
            RETURNING id
          `;
          inserted += result.length;
        } catch (error) {
          const message = error instanceof Error ? error.message : String(error);
          const hint = /relation .*axoadmin\.audit_logs.* does not exist/i.test(message)
            ? " (run `pnpm --filter @axl-cloud/axoadmin db:migrate` first)"
            : "";
          throw new Error(`row ${index} (${row.id}) failed: ${message}${hint}`);
        }
      }
      return { inserted, skipped: rows.length - inserted };
    });
  } finally {
    await sql.end({ timeout: 5 });
  }
}

async function main() {
  const execute = hasFlag("--execute");
  const file = flagValue("--file");
  const loaded = file !== undefined ? await loadFromFile(file) : await loadFromSupabase();
  const rows = loaded.rows.map((row, index) => normalizeRow(row, index));

  if (!execute) {
    console.log(`[preview] loaded ${rows.length} legacy audit log row(s) from ${loaded.source}`);
    printSample(rows);
    console.log(JSON.stringify(previewSummary(loaded.source, rows)));
    return;
  }

  const result = await executeMigration(rows);
  console.log(
    JSON.stringify({
      event: "audit_logs_migration_complete",
      mode: "execute",
      source: loaded.source,
      total: rows.length,
      inserted: result.inserted,
      skipped: result.skipped,
    }),
  );
}

try {
  await main();
} catch (error) {
  const message = error instanceof Error ? error.message : String(error);
  console.error(`audit log migration failed: ${message}`);
  process.exitCode = 1;
}
