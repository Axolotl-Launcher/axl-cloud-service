// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createHash } from "node:crypto";
import { Elysia } from "elysia";

/** Security headers applied to every response emitted by the service kit. */
export const SECURITY_HEADERS: Readonly<Record<string, string>> = {
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
  "Referrer-Policy": "no-referrer",
};

/** Copies the standard security headers into a plain header object or `Headers` instance. */
export function applySecurityHeaders(headers: Headers | Record<string, string>): void {
  if (headers instanceof Headers) {
    for (const [name, value] of Object.entries(SECURITY_HEADERS)) headers.set(name, value);
    return;
  }
  for (const [name, value] of Object.entries(SECURITY_HEADERS)) headers[name] = value;
}

/** Methods advertised by the public CORS policy. */
export const PUBLIC_CORS_ALLOW_METHODS = "GET, HEAD, OPTIONS";
/** Preflight cache lifetime in seconds. */
export const PUBLIC_CORS_MAX_AGE_SECONDS = 86_400;
/** Fallback `Access-Control-Allow-Headers` value when no request headers are advertised. */
export const PUBLIC_CORS_DEFAULT_ALLOW_HEADERS = "Accept-Language, Content-Type, X-Axl-*";

/** Returns true for a CORS preflight request (OPTIONS + Origin + Access-Control-Request-Method). */
export function isPublicCorsPreflight(request: Request): boolean {
  return (
    request.method.toUpperCase() === "OPTIONS" &&
    request.headers.get("origin") !== null &&
    request.headers.get("access-control-request-method") !== null
  );
}

/** Keeps only `Accept-Language`, `Content-Type`, and `X-Axl-*` from the requested header list. */
export function resolvePublicCorsAllowHeaders(requested: string | null): string {
  if (requested === null || requested.trim() === "") return PUBLIC_CORS_DEFAULT_ALLOW_HEADERS;
  const allowed: string[] = [];
  for (const part of requested.split(",")) {
    const name = part.trim();
    if (name === "") continue;
    const lower = name.toLowerCase();
    if (lower === "accept-language" || lower === "content-type" || lower.startsWith("x-axl-")) {
      allowed.push(name);
    }
  }
  if (allowed.length === 0) return PUBLIC_CORS_DEFAULT_ALLOW_HEADERS;
  const merged = new Set<string>([...allowed, "Accept-Language", "Content-Type", "X-Axl-*"]);
  return [...merged].join(", ");
}

/**
 * CORS headers for the public read-only surface: GET/HEAD/OPTIONS receive
 * `Access-Control-Allow-Origin: *`; OPTIONS additionally advertises methods,
 * allow headers, max-age and `Vary: Access-Control-Request-Headers`.
 */
export function publicCorsHeaders(request: Request): Record<string, string> {
  const method = request.method.toUpperCase();
  if (method !== "GET" && method !== "HEAD" && method !== "OPTIONS") return {};
  const headers: Record<string, string> = { "Access-Control-Allow-Origin": "*" };
  if (method === "OPTIONS") {
    headers["Access-Control-Allow-Methods"] = PUBLIC_CORS_ALLOW_METHODS;
    headers["Access-Control-Allow-Headers"] = resolvePublicCorsAllowHeaders(
      request.headers.get("access-control-request-headers"),
    );
    headers["Access-Control-Max-Age"] = String(PUBLIC_CORS_MAX_AGE_SECONDS);
    headers["Vary"] = "Access-Control-Request-Headers";
  }
  return headers;
}

/** Builds a 204 preflight response carrying the public CORS headers. */
export function publicCorsPreflightResponse(request: Request): Response {
  return new Response(null, { status: 204, headers: publicCorsHeaders(request) });
}

/**
 * Reusable Elysia plugin applying the public CORS policy to an instance or
 * route group. `createService({ corsPublic: true })` wires the same policy plus
 * access logging and metrics for preflight requests.
 */
export const withPublicCors = new Elysia({
  name: "@axl-cloud/service-kit/public-cors",
  seed: "public-cors-v1",
}).onRequest((context) => {
  const headers = publicCorsHeaders(context.request);
  for (const [name, value] of Object.entries(headers)) context.set.headers[name] = value;
  if (isPublicCorsPreflight(context.request)) {
    return new Response(null, { status: 204, headers });
  }
});

/** Computes a strong, quoted SHA-256 ETag (base64url, 43 characters). */
export function strongEtag(value: string | Uint8Array): string {
  const digest = createHash("sha256").update(value).digest("base64url");
  return `"${digest}"`;
}

function stripWeakPrefix(tag: string): string {
  return tag.startsWith("W/") || tag.startsWith("w/") ? tag.slice(2) : tag;
}

/**
 * Weak comparison against an `If-None-Match` header value. Supports comma
 * separated lists, weak `W/` tags, and `*`.
 */
export function isNotModified(ifNoneMatchHeader: string | null | undefined, etag: string): boolean {
  if (ifNoneMatchHeader === null || ifNoneMatchHeader === undefined) return false;
  const target = etag.trim();
  if (target === "") return false;
  const comparableTarget = stripWeakPrefix(target);
  for (const part of ifNoneMatchHeader.split(",")) {
    const candidate = part.trim();
    if (candidate === "") continue;
    if (candidate === "*") return true;
    if (stripWeakPrefix(candidate) === comparableTarget) return true;
  }
  return false;
}

/** Options for {@link cacheControl}. */
export interface CacheControlOptions {
  public?: boolean;
  maxAge?: number;
  sMaxAge?: number;
  staleWhileRevalidate?: number;
  immutable?: boolean;
}

function assertNonNegativeSeconds(name: string, value: number): number {
  if (!Number.isFinite(value) || value < 0) {
    throw new RangeError(`${name} must be a non-negative finite number`);
  }
  return Math.floor(value);
}

/** Builds a `Cache-Control` header value from structured directives. */
export function cacheControl(options: CacheControlOptions): string {
  const parts: string[] = [];
  if (options.public === true) parts.push("public");
  if (options.maxAge !== undefined) {
    parts.push(`max-age=${assertNonNegativeSeconds("maxAge", options.maxAge)}`);
  }
  if (options.sMaxAge !== undefined) {
    parts.push(`s-maxage=${assertNonNegativeSeconds("sMaxAge", options.sMaxAge)}`);
  }
  if (options.staleWhileRevalidate !== undefined) {
    parts.push(
      `stale-while-revalidate=${assertNonNegativeSeconds("staleWhileRevalidate", options.staleWhileRevalidate)}`,
    );
  }
  if (options.immutable === true) parts.push("immutable");
  return parts.join(", ");
}

/** Options for {@link sendConditional}. */
export interface ConditionalOptions {
  /** Full ETag value such as the output of {@link strongEtag}. Defaults to a hash of the JSON body. */
  etag?: string;
  /** `Cache-Control` header value, typically from {@link cacheControl}. */
  cacheControl?: string;
  /** Optional `Vary` header value(s). */
  vary?: string | readonly string[];
  /** Extra response headers merged into both the 200 and 304 responses. */
  headers?: Record<string, string>;
}

/**
 * Returns a 304 when `If-None-Match` matches the ETag, otherwise a 200 JSON
 * response. Supports GET/HEAD only; other methods always receive 200.
 */
export function sendConditional(
  request: Request,
  body: unknown,
  options: ConditionalOptions = {},
): Response {
  const serialized = JSON.stringify(body);
  const json = serialized === undefined ? "null" : serialized;
  const etag = options.etag ?? strongEtag(json);
  const baseHeaders = new Headers();
  if (options.cacheControl !== undefined) baseHeaders.set("cache-control", options.cacheControl);
  if (options.vary !== undefined) {
    const vary = typeof options.vary === "string" ? options.vary : options.vary.join(", ");
    if (vary !== "") baseHeaders.set("vary", vary);
  }
  if (options.headers !== undefined) {
    for (const [name, value] of Object.entries(options.headers)) baseHeaders.set(name, value);
  }
  baseHeaders.set("etag", etag);

  const method = request.method.toUpperCase();
  const isRead = method === "GET" || method === "HEAD";
  if (isRead && isNotModified(request.headers.get("if-none-match"), etag)) {
    return new Response(null, { status: 304, headers: baseHeaders });
  }

  const bytes = new TextEncoder().encode(json);
  baseHeaders.set("content-type", "application/json; charset=utf-8");
  baseHeaders.set("content-length", String(bytes.byteLength));
  return new Response(method === "HEAD" ? null : json, { status: 200, headers: baseHeaders });
}
