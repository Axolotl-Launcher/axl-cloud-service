// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { AdminAuthError, authFailure, getAdminSession } from "@/lib/auth/access";
import { adminDatabaseUrl, getAdminDb } from "@/lib/db";

export async function GET(request: Request) {
  try {
    await getAdminSession(request.headers);
    if (!adminDatabaseUrl()) {
      return Response.json({ message: "审计数据库尚未配置" }, { status: 503 });
    }
    const sql = getAdminDb();
    if (!sql) {
      return Response.json({ message: "审计数据库尚未配置" }, { status: 503 });
    }
    const rows = await sql`
      SELECT id::text AS id, actor_name, actor_email, action, resource_type, resource_id, details, created_at
      FROM axoadmin.audit_logs
      ORDER BY created_at DESC, id DESC
      LIMIT 500
    `;
    return Response.json(rows, { headers: { "cache-control": "no-store" } });
  } catch (error) {
    if (!(error instanceof AdminAuthError)) {
      console.error("[audit] failed to load audit logs", error);
    }
    return authFailure(error);
  }
}
