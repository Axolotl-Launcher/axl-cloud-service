// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { SECURITY_HEADERS } from "./http.ts";
import type { Logger } from "./log.ts";

/** Shared error envelope returned by every error response. */
export interface ErrorEnvelope {
  error: {
    code: string;
    message: string;
    request_id: string;
    details?: unknown;
  };
}

/** Options accepted by the {@link ApiError} constructor. */
export interface ApiErrorOptions {
  /** Optional structured details included in the envelope when defined. */
  details?: unknown;
  /** Extra response headers (for example `WWW-Authenticate` or `Retry-After`). */
  headers?: Record<string, string>;
  cause?: unknown;
}

/**
 * Error with an explicit HTTP status, machine-readable code and optional
 * details. Thrown `ApiError` instances keep their message and status; all
 * other errors are mapped to a generic 500 envelope.
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: unknown;
  readonly headers: Record<string, string>;

  constructor(status: number, code: string, message: string, options: ApiErrorOptions = {}) {
    super(message, options.cause !== undefined ? { cause: options.cause } : {});
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.details = options.details;
    this.headers = options.headers !== undefined ? { ...options.headers } : {};
  }
}

/** 400 error factory. First argument is the machine-readable code. */
export function badRequest(
  code = "bad_request",
  message = "Bad request",
  details?: unknown,
): ApiError {
  return new ApiError(400, code, message, details !== undefined ? { details } : {});
}

/** 401 error factory. */
export function unauthorized(message = "Unauthorized", code = "unauthorized"): ApiError {
  return new ApiError(401, code, message);
}

/** 403 error factory. */
export function forbidden(message = "Forbidden", code = "forbidden"): ApiError {
  return new ApiError(403, code, message);
}

/** 404 error factory. */
export function notFound(message = "Not found", code = "not_found"): ApiError {
  return new ApiError(404, code, message);
}

/** 409 error factory. */
export function conflict(message = "Conflict", code = "conflict"): ApiError {
  return new ApiError(409, code, message);
}

/** 413 error factory. */
export function payloadTooLarge(
  message = "Payload too large",
  code = "payload_too_large",
): ApiError {
  return new ApiError(413, code, message);
}

/** 429 error factory; sets a `Retry-After` header when `retryAfterSeconds` is provided. */
export function tooManyRequests(
  retryAfterSeconds?: number,
  message = "Too many requests",
): ApiError {
  const headers: Record<string, string> = {};
  if (retryAfterSeconds !== undefined && Number.isFinite(retryAfterSeconds)) {
    const seconds = Math.max(0, Math.ceil(retryAfterSeconds));
    headers["Retry-After"] = String(seconds);
  }
  return new ApiError(
    429,
    "too_many_requests",
    message,
    Object.keys(headers).length > 0 ? { headers } : {},
  );
}

/** 500 error factory. Use only for intentionally exposed server errors. */
export function internal(message = "Internal server error", code = "internal_error"): ApiError {
  return new ApiError(500, code, message);
}

/** 503 error factory. */
export function serviceUnavailable(
  message = "Service unavailable",
  code = "service_unavailable",
): ApiError {
  return new ApiError(503, code, message);
}

/** Normalized error fields used to build the HTTP response. */
export interface NormalizedError {
  status: number;
  code: string;
  message: string;
  details: unknown;
  headers: Record<string, string>;
}

/** Returns true when `value` is an {@link ApiError}. */
export function isApiError(value: unknown): value is ApiError {
  return value instanceof ApiError;
}

function errorCodeOf(error: unknown): string | undefined {
  if (typeof error !== "object" || error === null) return undefined;
  const code = (error as { code?: unknown }).code;
  return typeof code === "string" ? code : undefined;
}

function validStatus(status: number): number {
  return Number.isInteger(status) && status >= 100 && status <= 599 ? status : 500;
}

/**
 * Maps an arbitrary thrown value to the kit's error contract:
 * `ApiError` keeps its fields, Elysia `NOT_FOUND`/`VALIDATION`/`PARSE` map to
 * their envelopes, and everything else becomes a generic 500 `internal_error`.
 * `codeHint` carries Elysia's error code from the `onError` context.
 */
export function normalizeError(error: unknown, codeHint?: string): NormalizedError {
  if (error instanceof ApiError) {
    const status = validStatus(error.status);
    return {
      status,
      code: error.code !== "" ? error.code : "internal_error",
      message: error.message,
      details: error.details,
      headers: { ...error.headers },
    };
  }
  const code = codeHint ?? errorCodeOf(error);
  switch (code) {
    case "NOT_FOUND":
      return {
        status: 404,
        code: "not_found",
        message: "Not found",
        details: undefined,
        headers: {},
      };
    case "VALIDATION":
      return {
        status: 400,
        code: "validation_failed",
        message: "Request validation failed",
        details: undefined,
        headers: {},
      };
    case "PARSE":
      return {
        status: 400,
        code: "bad_request",
        message: "Malformed request body",
        details: undefined,
        headers: {},
      };
    case "INVALID_COOKIE_SIGNATURE":
      return {
        status: 400,
        code: "bad_request",
        message: "Invalid cookie signature",
        details: undefined,
        headers: {},
      };
    default:
      return {
        status: 500,
        code: "internal_error",
        message: "Internal server error",
        details: undefined,
        headers: {},
      };
  }
}

/** Builds the JSON error envelope for an error without producing a `Response`. */
export function toErrorEnvelope(
  error: unknown,
  requestId: string,
  codeHint?: string,
): ErrorEnvelope {
  const normalized = normalizeError(error, codeHint);
  return {
    error: {
      code: normalized.code,
      message: normalized.message,
      request_id: requestId,
      ...(normalized.details !== undefined ? { details: normalized.details } : {}),
    },
  };
}

/** Structured, log-safe representation of an unknown error. */
export function serializeError(error: unknown): Record<string, unknown> {
  if (error instanceof Error) {
    return {
      name: error.name,
      message: error.message,
      stack: error.stack,
    };
  }
  if (typeof error === "string") return { value: error };
  try {
    return { value: JSON.stringify(error) };
  } catch {
    return { value: String(error) };
  }
}

/** Options for {@link sendError}. */
export interface SendErrorOptions {
  logger?: Logger;
  logFields?: Record<string, unknown>;
  codeHint?: string;
}

interface MutableHeaderMap {
  [key: string]: string | number | undefined;
}

interface MutableSet {
  status?: number | string;
  headers?: MutableHeaderMap;
}

function resolveSet(ctxOrSet: unknown): MutableSet | undefined {
  if (typeof ctxOrSet !== "object" || ctxOrSet === null) return undefined;
  const candidate = ctxOrSet as { set?: unknown; headers?: unknown; status?: unknown };
  if (typeof candidate.set === "object" && candidate.set !== null) {
    return candidate.set as MutableSet;
  }
  if (
    (typeof candidate.headers === "object" && candidate.headers !== null) ||
    "status" in candidate
  ) {
    return candidate as MutableSet;
  }
  return undefined;
}

function readRequestIdFromTarget(ctxOrSet: unknown): string | undefined {
  if (typeof ctxOrSet !== "object" || ctxOrSet === null) return undefined;
  const container = ctxOrSet as {
    set?: { headers?: Record<string, unknown> };
    headers?: Record<string, unknown>;
  };
  const headers =
    typeof container.set === "object" &&
    container.set !== null &&
    typeof container.set.headers === "object"
      ? container.set.headers
      : typeof container.headers === "object" && container.headers !== null
        ? container.headers
        : undefined;
  if (headers === undefined) return undefined;
  for (const [name, value] of Object.entries(headers)) {
    if (name.toLowerCase() === "x-request-id" && typeof value === "string" && value !== "")
      return value;
  }
  return undefined;
}

function putHeaderIfAbsent(headers: MutableHeaderMap, name: string, value: string | number): void {
  const lower = name.toLowerCase();
  for (const existing of Object.keys(headers)) {
    if (existing.toLowerCase() === lower) return;
  }
  headers[name] = value;
}

function serializeEnvelope(envelope: ErrorEnvelope): string {
  try {
    return JSON.stringify(envelope);
  } catch {
    const safe: ErrorEnvelope = {
      error: {
        code: envelope.error.code,
        message: envelope.error.message,
        request_id: envelope.error.request_id,
      },
    };
    return JSON.stringify(safe);
  }
}

/**
 * Maps an error to the unified envelope and returns a ready-to-send `Response`.
 * Works with an Elysia error context, a `set` object, or no target at all.
 * Unknown 500 errors are logged with their real details when a logger is given;
 * the response never exposes stacks or internal details.
 */
export function sendError(
  ctxOrSet: unknown,
  requestId: string | undefined,
  error: unknown,
  options: SendErrorOptions = {},
): Response {
  const normalized = normalizeError(error, options.codeHint);
  const rid =
    requestId !== undefined && requestId !== ""
      ? requestId
      : (readRequestIdFromTarget(ctxOrSet) ?? "");

  const set = resolveSet(ctxOrSet);
  if (set !== undefined) {
    set.status = normalized.status;
  }

  if (options.logger !== undefined && normalized.status >= 500) {
    const fields: Record<string, unknown> = {
      ...options.logFields,
      request_id: rid !== "" ? rid : null,
      error_code: normalized.code,
      status: normalized.status,
    };
    if (error instanceof ApiError) {
      options.logger.error("request_error", { ...fields, error_message: error.message });
    } else {
      options.logger.error("unhandled_error", { ...fields, error: serializeError(error) });
    }
  }

  const envelope = toErrorEnvelope(error, rid, options.codeHint);
  const body = serializeEnvelope(envelope);
  const contentLength = new TextEncoder().encode(body).byteLength;
  const headers: Record<string, string> = {
    "content-type": "application/json; charset=utf-8",
    "content-length": String(contentLength),
    ...SECURITY_HEADERS,
    ...normalized.headers,
  };
  if (rid !== "") headers["x-request-id"] = rid;

  if (set !== undefined && set.headers !== undefined) {
    putHeaderIfAbsent(set.headers, "content-length", contentLength);
    if (rid !== "") putHeaderIfAbsent(set.headers, "x-request-id", rid);
    for (const [name, value] of Object.entries(normalized.headers)) {
      putHeaderIfAbsent(set.headers, name, value);
    }
  }

  return new Response(body, { status: normalized.status, headers });
}
