// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { authFailure, getAdminSession } from "@/lib/auth/access";

const ALLOWED_SEGMENTS = new Set(["overview", "breakdown", "failures", "active", "traffic"]);
const ALLOWED_QUERY = ["from", "to", "route_class", "dimension"] as const;
const TIMEOUT_MS = 10_000;

type Context = { params: Promise<{ path: string[] }> };

function payload(code: string, message: string, status: number, requestId?: string | null) {
  return Response.json(
    { error: { code, message, ...(requestId ? { request_id: requestId } : {}) } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

function analyticsConfig() {
  const origin = process.env.ANALYTICS_ORIGIN?.trim();
  const token = process.env.ANALYTICS_ADMIN_TOKEN?.trim();
  if (!origin || !token) return null;
  let base: URL;
  try {
    base = new URL(origin);
  } catch {
    return null;
  }
  if (base.protocol !== "http:" && base.protocol !== "https:") return null;
  return { origin: origin.replace(/\/+$/, ""), token };
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return undefined;
  return value as Record<string, unknown>;
}

function upstreamError(status: number, body: unknown, requestId: string | null) {
  const envelope = asRecord(body);
  const error = asRecord(envelope?.error);
  const rawCode =
    typeof error?.code === "string" && error.code !== "" ? error.code : "analytics_upstream_error";
  const rawMessage = typeof error?.message === "string" ? error.message.trim() : "";

  if (status === 401 || status === 403) {
    return payload("analytics_auth_failed", "分析服务鉴权失败，请检查服务端配置", 502, requestId);
  }
  if (status === 429) {
    return payload(rawCode, rawMessage || "分析服务请求过于频繁，请稍后重试", 503, requestId);
  }
  if (status >= 500) {
    return payload(rawCode, rawMessage || "分析服务暂时不可用，请稍后重试", 503, requestId);
  }
  if (rawCode === "invalid_query") {
    return payload(
      rawCode,
      rawMessage ? `查询参数无效：${rawMessage}` : "查询参数无效",
      400,
      requestId,
    );
  }
  return payload(
    rawCode,
    rawMessage || `分析服务请求失败（${status}）`,
    status >= 400 && status < 600 ? status : 502,
    requestId,
  );
}

export async function GET(request: Request, context: Context) {
  try {
    await getAdminSession(request.headers);
  } catch (error) {
    return authFailure(error);
  }

  const { path } = await context.params;
  const segment = path.length === 1 ? path[0] : undefined;
  if (!segment || !ALLOWED_SEGMENTS.has(segment)) {
    return payload("not_found", "未知的分析接口", 404);
  }

  const config = analyticsConfig();
  if (!config) {
    return payload("analytics_unconfigured", "分析服务尚未配置", 503);
  }

  const incoming = new URL(request.url);
  const url = new URL(`${config.origin}/v1/admin/analytics/${encodeURIComponent(segment)}`);
  for (const key of ALLOWED_QUERY) {
    for (const value of incoming.searchParams.getAll(key)) {
      if (value !== "") url.searchParams.append(key, value);
    }
  }

  let upstream: Response;
  try {
    upstream = await fetch(url, {
      method: "GET",
      headers: { accept: "application/json", authorization: `Bearer ${config.token}` },
      cache: "no-store",
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
  } catch (error) {
    if (error instanceof Error && (error.name === "TimeoutError" || error.name === "AbortError")) {
      return payload("analytics_timeout", "分析服务请求超时，请稍后重试", 504);
    }
    return payload("analytics_unreachable", "分析服务暂时不可用，请稍后重试", 503);
  }

  if (!upstream.ok) {
    let body: unknown = null;
    try {
      body = await upstream.json();
    } catch {
      body = null;
    }
    const envelope = asRecord(asRecord(body)?.error);
    const requestId =
      typeof envelope?.request_id === "string" && envelope.request_id !== ""
        ? envelope.request_id
        : upstream.headers.get("x-request-id");
    return upstreamError(upstream.status, body, requestId);
  }

  const headers = new Headers({
    "content-type": upstream.headers.get("content-type") ?? "application/json; charset=utf-8",
    "cache-control": "no-store",
  });
  const requestId = upstream.headers.get("x-request-id");
  if (requestId) headers.set("x-request-id", requestId);
  return new Response(upstream.body, { status: upstream.status, headers });
}

export const dynamic = "force-dynamic";
