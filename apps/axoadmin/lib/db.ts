// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Server-only Postgres access for AxoAdmin (schema `axoadmin`). Only import this
// module from route handlers or server-side helpers; never from client
// components. The client is created lazily so `next build` never connects.
import postgres from "postgres";

type Sql = ReturnType<typeof postgres>;

const globalForDb = globalThis as typeof globalThis & { __axoadminSql?: Sql };

export function adminDatabaseUrl(): string | undefined {
  const url = process.env.ADMIN_DATABASE_URL?.trim();
  return url === "" ? undefined : url;
}

export function getAdminDb(): Sql | null {
  const url = adminDatabaseUrl();
  if (!url) return null;
  if (!globalForDb.__axoadminSql) {
    globalForDb.__axoadminSql = postgres(url, {
      max: 5,
      idle_timeout: 20,
      connect_timeout: 10,
      onnotice: () => {},
    });
  }
  return globalForDb.__axoadminSql;
}
