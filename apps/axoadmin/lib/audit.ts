// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { getAdminSession } from "@/lib/auth/access";
import { getAdminDb } from "@/lib/db";

/**
 * Best-effort audit writer for the cluster Postgres `axoadmin.audit_logs` table.
 *
 * When `ADMIN_DATABASE_URL` is unset, or when the insert fails, a warning is
 * logged and the function returns without throwing so the primary admin
 * mutation still succeeds. Run `pnpm --filter @axl-cloud/axoadmin db:migrate`
 * before enabling audit storage.
 */
export async function recordAudit(
  request: Request,
  action: string,
  resourceType: string,
  resourceId: string | null,
  details: Record<string, unknown> = {},
) {
  const session = await getAdminSession(request.headers);
  const sql = getAdminDb();
  if (!sql) {
    console.warn("[audit] ADMIN_DATABASE_URL is not configured; skipping audit log", {
      action,
      resourceType,
      resourceId,
    });
    return;
  }
  try {
    await sql`
      INSERT INTO axoadmin.audit_logs (actor_name, actor_email, action, resource_type, resource_id, details)
      VALUES (
        ${session.identity.name},
        ${session.identity.email},
        ${action},
        ${resourceType},
        ${resourceId},
        ${sql.json(details as unknown as Parameters<typeof sql.json>[0])}
      )
    `;
  } catch (error) {
    console.warn("[audit] failed to record audit log", {
      action,
      resourceType,
      resourceId,
      error: error instanceof Error ? error.message : String(error),
    });
  }
}
