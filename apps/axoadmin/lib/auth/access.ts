// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createHash, randomBytes } from "node:crypto";
import { getAdminDb } from "@/lib/db";

export type AdminSession = {
  identity: { name: string; email: string | null };
  organization: string;
  expiresAt: number | null;
};

export class AdminAuthError extends Error {
  constructor(
    public readonly code:
      | "UNAUTHENTICATED"
      | "ADMIN_AUTH_UNCONFIGURED"
      | "FORBIDDEN"
      | "AUTH_UNAVAILABLE",
    message: string,
    public readonly status: 401 | 403 | 503,
  ) {
    super(message);
  }
}

export const sessionLifetime = 60 * 60;
const secure = process.env.NODE_ENV === "production";
const prefix = secure ? "__Host-axoadmin-" : "axoadmin-";
export const sessionCookie = prefix + "session";
export const flowCookie = prefix + "oauth";
export const cookieOptions = { httpOnly: true, secure, sameSite: "lax", path: "/" } as const;

type LoginStage =
  | "start"
  | "callback"
  | "exchange"
  | "membership"
  | "profile"
  | "session"
  | "session_read"
  | "internal";

// Never serialize an exception, its cause, the provider body or the request URL.
export function reportLoginFailure(stage: LoginStage, reason: string, status?: number) {
  const ref = crypto.randomUUID();
  console.warn(JSON.stringify({ event: "github_login_failed", stage, reason, status, ref }));
  return { error: reason, ref };
}

export function publicOrigin() {
  const value = process.env.AXOADMIN_ORIGIN?.trim();
  if (!value) return undefined;
  try {
    const url = new URL(value);
    const local = !secure && ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
    if (url.protocol !== "https:" && !(local && url.protocol === "http:")) return undefined;
    if (url.href !== url.origin + "/") return undefined;
    return url.origin;
  } catch {
    return undefined;
  }
}

export function githubOrganization() {
  return process.env.AXOADMIN_GITHUB_ORG?.trim() || "Axolotl-Launcher";
}

export function authDb() {
  const sql = getAdminDb();
  if (!sql) throw new AdminAuthError("ADMIN_AUTH_UNCONFIGURED", "登录服务尚未配置", 503);
  return sql;
}

export function randomToken() {
  return randomBytes(32).toString("base64url");
}

export function tokenHash(token: string) {
  return createHash("sha256").update(token).digest("hex");
}

export function cookieHash(headers: Headers, name: string) {
  const cookie = headers
    .get("cookie")
    ?.split(";")
    .map((part) => part.trim())
    .find((part) => part.startsWith(name + "="));
  const value = cookie?.slice(name.length + 1);
  return value && /^[A-Za-z0-9_-]{43}$/.test(value) ? tokenHash(value) : null;
}

export async function getAdminSession(headers: Headers): Promise<AdminSession> {
  const organization = githubOrganization();
  if (process.env.NODE_ENV === "development" && process.env.AXOADMIN_MOCK_AUTH === "true") {
    return {
      identity: { name: "本地开发身份", email: "dev@example.com" },
      organization,
      expiresAt: null,
    };
  }
  const hash = cookieHash(headers, sessionCookie);
  if (hash) {
    const sql = authDb();
    const [session] = await sql<
      { login: string; expires_at: Date }[]
    >`SELECT login, expires_at FROM axoadmin.sessions
       WHERE token_hash = ${hash} AND organization = ${organization} AND expires_at > now()`;
    if (session) {
      return {
        identity: { name: session.login, email: null },
        organization,
        expiresAt: session.expires_at.getTime(),
      };
    }
  }
  throw new AdminAuthError("UNAUTHENTICATED", "请使用 GitHub 登录", 401);
}

export function authFailure(error: unknown, requestHeaders?: Headers) {
  const failure =
    error instanceof AdminAuthError
      ? error
      : new AdminAuthError("AUTH_UNAVAILABLE", "登录服务暂时不可用", 503);
  const requestId = requestHeaders?.get("x-request-id") || crypto.randomUUID();
  return Response.json(
    { error: { code: failure.code, message: failure.message, request_id: requestId } },
    { status: failure.status, headers: { "cache-control": "no-store", "x-request-id": requestId } },
  );
}
