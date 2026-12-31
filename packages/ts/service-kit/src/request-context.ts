// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/**
 * Per-request state shared between the service hooks through a WeakMap keyed
 * by the incoming `Request`, so no global or cross-request state ever leaks.
 */
export interface RequestState {
  readonly requestId: string;
  readonly startedAtMs: number;
  finalized: boolean;
  errorCode: string | null;
}

const REQUEST_ID_PATTERN = /^[\x21-\x7E]{1,128}$/;

const requestStates = new WeakMap<Request, RequestState>();

/** Returns true when `value` is a safe inbound request ID (1..128 printable ASCII, no whitespace). */
export function isValidRequestId(value: string): boolean {
  return REQUEST_ID_PATTERN.test(value);
}

/** Picks the incoming `X-Request-ID` when safe, otherwise generates a UUID v4. */
export function resolveRequestId(request: Request): string {
  const incoming = request.headers.get("x-request-id");
  if (incoming !== null && isValidRequestId(incoming)) return incoming;
  return crypto.randomUUID();
}

/** Returns the request state, creating it (and resolving the request ID) on first use. */
export function getOrCreateRequestState(request: Request): RequestState {
  const existing = requestStates.get(request);
  if (existing !== undefined) return existing;
  const state: RequestState = {
    requestId: resolveRequestId(request),
    startedAtMs: performance.now(),
    finalized: false,
    errorCode: null,
  };
  requestStates.set(request, state);
  return state;
}

/** Returns the request state if the request has already entered the service pipeline. */
export function getRequestState(request: Request): RequestState | undefined {
  return requestStates.get(request);
}

/** Input accepted by {@link getRequestId}. */
export type RequestIdSource =
  | Request
  | {
      request?: Request | undefined;
      requestId?: unknown;
    }
  | null
  | undefined;

/**
 * Reads the request ID from an Elysia-style context, a bare `Request`, or a
 * derived context value. Returns undefined when no ID is associated yet.
 */
export function getRequestId(source: RequestIdSource): string | undefined {
  if (source === null || source === undefined) return undefined;
  if (source instanceof Request) return requestStates.get(source)?.requestId;
  if (typeof source.requestId === "string" && source.requestId.length > 0) {
    return source.requestId;
  }
  if (source.request instanceof Request) return requestStates.get(source.request)?.requestId;
  return undefined;
}
