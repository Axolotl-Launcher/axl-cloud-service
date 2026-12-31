// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createHash, createHmac, timingSafeEqual } from "node:crypto";
import { ApiError } from "./errors.ts";

/** Options for bearer token extraction. */
export interface BearerOptions {
  /** Header carrying the token. Defaults to `authorization`. */
  headerName?: string;
}

function authUnconfiguredError(): ApiError {
  return new ApiError(503, "auth_unconfigured", "Authentication is not configured");
}

function unauthorizedBearerError(): ApiError {
  return new ApiError(401, "unauthorized", "Missing or invalid bearer token", {
    headers: { "WWW-Authenticate": "Bearer" },
  });
}

function sha256(value: string): Buffer {
  return createHash("sha256").update(value, "utf8").digest();
}

/** Constant-time string comparison via SHA-256 digests (works for unequal lengths). */
export function timingSafeEqualStrings(left: string, right: string): boolean {
  const leftDigest = sha256(left);
  const rightDigest = sha256(right);
  return timingSafeEqual(leftDigest, rightDigest);
}

function extractToken(headerValue: string | null, allowRawToken: boolean): string | undefined {
  if (headerValue === null) return undefined;
  const value = headerValue.trim();
  if (value === "") return undefined;
  const match = /^Bearer[ \t]+(\S+)$/i.exec(value);
  if (match !== null) return match[1];
  if (allowRawToken && !/\s/.test(value)) return value;
  return undefined;
}

/**
 * Validates a `Bearer` token from the request header.
 *
 * - Missing configured token (undefined/null/empty) -> 503 `auth_unconfigured`.
 * - Missing or malformed header / wrong token -> 401 `unauthorized` with
 *   `WWW-Authenticate: Bearer`.
 * - Valid token -> `undefined` (no error).
 *
 * When a custom `headerName` is supplied, a raw token value (without the
 * `Bearer ` prefix) is also accepted. Comparison is constant-time on SHA-256
 * digests.
 */
export function requireBearer(
  request: Request,
  expectedToken: string | undefined | null,
  options: BearerOptions = {},
): ApiError | undefined {
  if (typeof expectedToken !== "string" || expectedToken === "") {
    return authUnconfiguredError();
  }
  const headerName = options.headerName ?? "authorization";
  const rawHeader = request.headers.get(headerName);
  const provided = extractToken(rawHeader, headerName.toLowerCase() !== "authorization");
  if (provided === undefined) return unauthorizedBearerError();
  if (!timingSafeEqualStrings(provided, expectedToken)) return unauthorizedBearerError();
  return undefined;
}

/** Throws the {@link ApiError} returned by {@link requireBearer} when authentication fails. */
export function assertBearer(
  request: Request,
  expectedToken: string | undefined | null,
  options: BearerOptions = {},
): void {
  const error = requireBearer(request, expectedToken, options);
  if (error !== undefined) throw error;
}

/** Context shape accepted by a {@link BearerGuard}. */
export type BearerGuardContext = { request: Request } | Request;

/** Guard function returning an `ApiError` when authentication fails, otherwise `undefined`. */
export type BearerGuard = (context: BearerGuardContext) => ApiError | undefined;

/**
 * Builds a guard around {@link requireBearer}. The expected token may be a
 * string or a getter evaluated per request (for example reading env at request
 * time). Elysia treats errors returned from `beforeHandle` as response values,
 * so throw the returned error inside the hook:
 *
 * ```ts
 * const guard = bearerGuard(() => process.env.ADMIN_TOKEN)
 * app.get('/admin', handler, {
 *   beforeHandle: (ctx) => {
 *     const error = guard(ctx)
 *     if (error !== undefined) throw error
 *   },
 * })
 * ```
 */
export function bearerGuard(
  expectedToken: string | undefined | (() => string | undefined),
  options: BearerOptions = {},
): BearerGuard {
  return (context: BearerGuardContext): ApiError | undefined => {
    const request = context instanceof Request ? context : context.request;
    const token = typeof expectedToken === "function" ? expectedToken() : expectedToken;
    return requireBearer(request, token, options);
  };
}

/**
 * Verifies a GitHub webhook `X-Hub-Signature-256` style HMAC signature
 * (`sha256=<hex>`) against the raw request body. Uses a timing-safe compare;
 * returns false for missing/malformed headers, wrong secrets, or an empty
 * secret.
 */
export function verifyGitHubSignature(
  rawBody: Uint8Array | string,
  signatureHeader: string | null,
  secret: string,
): boolean {
  if (signatureHeader === null || secret === "") return false;
  const prefix = "sha256=";
  if (!signatureHeader.startsWith(prefix)) return false;
  const providedHex = signatureHeader.slice(prefix.length);
  if (!/^[0-9a-fA-F]{64}$/.test(providedHex)) return false;
  const expected = createHmac("sha256", secret).update(rawBody).digest();
  const provided = Buffer.from(providedHex, "hex");
  if (provided.length !== expected.length) return false;
  return timingSafeEqual(provided, expected);
}

/** Options for {@link verifyWebhookRequest}. */
export interface WebhookVerifyOptions {
  /** Header carrying the signature. Defaults to `x-hub-signature-256`. */
  signatureHeader?: string;
}

/**
 * Reads the raw request body from a clone and verifies the GitHub webhook
 * signature without consuming the original request body.
 *
 * In Elysia, JSON bodies are parsed before the route handler runs, which
 * disturbs the `Request` body stream. Register webhook routes with
 * `{ parse: 'none' }` so both this helper and the handler can read the raw
 * body (the helper clones the request; the handler can then call
 * `request.json()` / `request.text()`). Returns false when the body is
 * unavailable or the signature does not match.
 */
export async function verifyWebhookRequest(
  request: Request,
  secret: string,
  options: WebhookVerifyOptions = {},
): Promise<boolean> {
  const headerName = options.signatureHeader ?? "x-hub-signature-256";
  const signature = request.headers.get(headerName);
  if (signature === null) return false;
  let rawBody: string;
  try {
    rawBody = await request.clone().text();
  } catch {
    return false;
  }
  return verifyGitHubSignature(rawBody, signature, secret);
}
