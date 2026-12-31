// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Elysia } from "elysia";
import { openapi } from "@elysiajs/openapi";
import { ApiError, normalizeError, payloadTooLarge, sendError } from "./errors.ts";
import { parseLogLevel } from "./env.ts";
import { isPublicCorsPreflight, publicCorsHeaders, SECURITY_HEADERS } from "./http.ts";
import { createLogger, type Logger, type LogFields } from "./log.ts";
import { createMetricsRegistry, METRICS_CONTENT_TYPE } from "./metrics.ts";
import { getOrCreateRequestState, type RequestState } from "./request-context.ts";

/** Readiness probe registered via `createService({ readinessChecks })`. */
export interface ReadinessCheck {
  name: string;
  check: () => boolean | Promise<boolean>;
}

/** OpenAPI documentation options. */
export interface OpenApiOptions {
  /** Mount the documentation routes. Defaults to true. */
  enabled?: boolean;
  /** `info.title`; defaults to the service name. */
  title?: string;
  /** `info.description`; defaults to `<name> service`. */
  description?: string;
}

/** Options for {@link createService}. */
export interface CreateServiceOptions {
  /** Service name used in logs, health, metrics and OpenAPI. */
  name: string;
  /** Service version reported by health and OpenAPI. */
  version: string;
  /** Log level; falls back to `process.env.LOG_LEVEL` then `info`. */
  logLevel?: string;
  /** Optional per-request timeout in milliseconds; timed-out requests return 504 `request_timeout`. */
  requestTimeoutMs?: number;
  /** Maximum accepted request body size in bytes. Defaults to 1 MiB. */
  maxBodyBytes?: number;
  /** OpenAPI documentation configuration. */
  openapi?: OpenApiOptions;
  /** Checks executed by `/readyz`. */
  readinessChecks?: readonly ReadinessCheck[];
  /** Adds `Access-Control-Allow-Origin: *` and preflight handling for GET/HEAD/OPTIONS. */
  corsPublic?: boolean;
  /** Trusts `X-Forwarded-For` / `X-Real-IP` when deriving `clientIp`. */
  trustProxy?: boolean;
  /** Custom logger (useful for tests or embedding). */
  logger?: Logger;
}

/** Derived per-request context values added by {@link createService}. */
export type ServiceDerived = {
  requestId: string;
  clientIp: string | null;
};

/** Elysia instance returned by {@link createService}, including derived context values. */
export type ServiceInstance = Elysia<
  "",
  { decorator: {}; store: {}; derive: ServiceDerived; resolve: {} }
>;

interface RequestHookContext {
  request: Request;
  set: {
    headers: Record<string, string | number>;
    status?: number | string;
  };
}

interface ErrorHookContext extends RequestHookContext {
  code?: string | number;
  error: unknown;
}

interface AfterResponseHookContext extends RequestHookContext {
  route?: string;
  path?: string;
  response?: unknown;
  responseValue?: unknown;
}

interface DeriveHookContext {
  request: Request;
  server: unknown;
}

type OutcomeStatus = number;

interface RecordedOutcome {
  status: OutcomeStatus;
  errorCode?: string | null | undefined;
  contentLength?: number | undefined;
  route?: string | undefined;
  anyMethod?: boolean | undefined;
}

interface RoutePattern {
  method: string;
  path: string;
  regex: RegExp;
}

const textEncoder = new TextEncoder();
const DEFAULT_MAX_BODY_BYTES = 1024 * 1024;
const FETCH_WRAPPED = Symbol("axl.serviceKit.timeoutWrapped");

type RawFetch = (request: Request) => unknown;
type WrappedFetch = ((request: Request) => Promise<Response>) & { [FETCH_WRAPPED]?: boolean };

function safePathname(url: string): string {
  try {
    return new URL(url).pathname;
  } catch {
    return "/";
  }
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function compileRoutePattern(pattern: string): RegExp {
  const segments = pattern.split("/");
  let source = "^";
  for (let index = 0; index < segments.length; index += 1) {
    const segment = segments[index] ?? "";
    if (index > 0) source += "/";
    if (segment === "*") {
      source += ".*";
    } else if (segment.startsWith(":")) {
      source += segment.endsWith("?") ? "[^/]*" : "[^/]+";
    } else if (segment.includes("*")) {
      source += segment
        .split("*")
        .map((part) => escapeRegExp(part))
        .join("[^/]*");
    } else {
      source += escapeRegExp(segment);
    }
  }
  source += "/?$";
  return new RegExp(source);
}

function headerNumber(
  headers: Headers | Record<string, unknown>,
  name: string,
): number | undefined {
  const lower = name.toLowerCase();
  if (headers instanceof Headers) {
    const value = headers.get(lower);
    if (value === null) return undefined;
    return /^\d+$/.test(value) ? Number(value) : undefined;
  }
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() !== lower) continue;
    if (typeof value === "number" && Number.isFinite(value) && value >= 0) return value;
    if (typeof value === "string" && /^\d+$/.test(value)) return Number(value);
    return undefined;
  }
  return undefined;
}

function determineContentLength(
  setHeaders: Record<string, unknown>,
  response: unknown,
): number | undefined {
  const declared = headerNumber(setHeaders, "content-length");
  if (declared !== undefined) return declared;
  if (response === undefined || response === null) return 0;
  if (typeof response === "string") return textEncoder.encode(response).byteLength;
  if (response instanceof Uint8Array) return response.byteLength;
  if (ArrayBuffer.isView(response)) return response.byteLength;
  if (response instanceof ArrayBuffer) return response.byteLength;
  if (response instanceof Response) return headerNumber(response.headers, "content-length");
  if (typeof response === "number" || typeof response === "boolean") {
    return textEncoder.encode(String(response)).byteLength;
  }
  if (typeof response === "object") {
    try {
      const serialized = JSON.stringify(response);
      if (typeof serialized === "string") return textEncoder.encode(serialized).byteLength;
    } catch {
      return undefined;
    }
  }
  return undefined;
}

function numericStatus(setStatus: unknown, response: unknown): number {
  if (response instanceof Response) return response.status;
  if (typeof setStatus === "number" && Number.isInteger(setStatus)) return setStatus;
  if (typeof setStatus === "string" && /^\d{3}$/.test(setStatus)) return Number(setStatus);
  return 200;
}

function sanitizeIpCandidate(value: string | null | undefined): string | undefined {
  if (value === null || value === undefined) return undefined;
  const trimmed = value.trim();
  if (trimmed === "" || trimmed.length > 64) return undefined;
  if (!/^[\x21-\x7E]+$/.test(trimmed)) return undefined;
  return trimmed;
}

function resolveClientIp(request: Request, server: unknown, trustProxy: boolean): string | null {
  if (trustProxy) {
    const forwarded = request.headers.get("x-forwarded-for");
    if (forwarded !== null) {
      const first = forwarded.split(",")[0];
      const candidate = sanitizeIpCandidate(first);
      if (candidate !== undefined) return candidate;
    }
    const realIp = sanitizeIpCandidate(request.headers.get("x-real-ip"));
    if (realIp !== undefined) return realIp;
    return null;
  }
  if (typeof server === "object" && server !== null) {
    const candidate = server as { requestIP?: (request: Request) => unknown };
    if (typeof candidate.requestIP === "function") {
      try {
        const address = candidate.requestIP(request);
        if (typeof address === "object" && address !== null) {
          const raw = (address as { address?: unknown }).address;
          if (typeof raw === "string" && raw !== "") return raw;
        }
      } catch {
        return null;
      }
    }
  }
  return null;
}

async function exceedsBodyLimit(request: Request, limit: number): Promise<boolean> {
  const declared = request.headers.get("content-length");
  if (declared !== null) {
    const trimmed = declared.trim();
    if (/^\d+$/.test(trimmed) && Number(trimmed) > limit) return true;
  }
  if (request.body === null) return false;
  let total = 0;
  try {
    const clone = request.clone();
    const body = clone.body;
    if (body === null) return false;
    const reader = body.getReader();
    try {
      for (;;) {
        const chunk = await reader.read();
        if (chunk.done) return false;
        total += chunk.value.byteLength;
        if (total > limit) return true;
      }
    } finally {
      try {
        await reader.cancel();
      } catch {
        // Ignore cancellation errors on an already-consumed stream.
      }
    }
  } catch {
    return false;
  }
}

function parseNonNegativeNumberOption(name: string, value: number): number {
  if (!Number.isFinite(value) || value < 0) {
    throw new RangeError(`${name} must be a non-negative finite number`);
  }
  return value;
}

function parsePositiveNumberOption(name: string, value: number): number {
  if (!Number.isFinite(value) || value <= 0) {
    throw new RangeError(`${name} must be a positive finite number`);
  }
  return value;
}

function mountRequestTimeout(
  app: ServiceInstance,
  onTimeout: (base: RawFetch, request: Request) => Promise<Response>,
): void {
  const wrapRaw = (raw: RawFetch): WrappedFetch => {
    if ((raw as WrappedFetch)[FETCH_WRAPPED] === true) return raw as WrappedFetch;
    const wrapped = ((request: Request): Promise<Response> =>
      onTimeout(raw, request)) as WrappedFetch;
    Object.defineProperty(wrapped, FETCH_WRAPPED, { value: true });
    return wrapped;
  };

  const installWrapper = (raw: RawFetch): WrappedFetch => {
    const wrapped = wrapRaw(raw);
    Object.defineProperty(app, "fetch", { value: wrapped, configurable: true, writable: true });
    return wrapped;
  };

  const originalCompile = app.compile.bind(app);
  app.compile = (): ServiceInstance => {
    originalCompile();
    installWrapper(app.fetch as unknown as RawFetch);
    return app;
  };

  const prototype = Object.getPrototypeOf(app) as object;
  const fetchDescriptor = Object.getOwnPropertyDescriptor(prototype, "fetch");
  if (fetchDescriptor !== undefined && typeof fetchDescriptor.get === "function") {
    const originalGetter = fetchDescriptor.get;
    Object.defineProperty(app, "fetch", {
      configurable: true,
      get(): unknown {
        const raw = originalGetter.call(app) as RawFetch;
        return installWrapper(raw);
      },
    });
  }
}

/**
 * Creates a configured Elysia service with structured access logging,
 * request IDs, unified error envelopes, security headers, health/metrics
 * endpoints, optional public CORS, body-size enforcement, request timeouts and
 * OpenAPI documentation.
 */
export function createService(options: CreateServiceOptions): ServiceInstance {
  if (typeof options.name !== "string" || options.name.trim() === "") {
    throw new TypeError("createService requires a non-empty name");
  }
  if (typeof options.version !== "string" || options.version.trim() === "") {
    throw new TypeError("createService requires a non-empty version");
  }
  const name = options.name;
  const version = options.version;
  const maxBodyBytes = parseNonNegativeNumberOption(
    "maxBodyBytes",
    options.maxBodyBytes ?? DEFAULT_MAX_BODY_BYTES,
  );
  const timeoutMs =
    options.requestTimeoutMs === undefined || options.requestTimeoutMs === 0
      ? undefined
      : parsePositiveNumberOption("requestTimeoutMs", options.requestTimeoutMs);
  const logLevel = parseLogLevel(options.logLevel ?? process.env.LOG_LEVEL);
  const logger = options.logger ?? createLogger({ service: name, level: logLevel });
  const metrics = createMetricsRegistry();
  const readinessChecks = options.readinessChecks ?? [];
  const corsPublic = options.corsPublic === true;
  const trustProxy = options.trustProxy === true;

  const app: ServiceInstance = new Elysia({
    name,
    seed: `${name}@${version}:service-kit-v1`,
    ...(timeoutMs !== undefined ? { systemRouter: false } : {}),
  }) as unknown as ServiceInstance;

  let cachedRouteCount = -1;
  let compiledRoutes: RoutePattern[] = [];

  const routePatterns = (): RoutePattern[] => {
    const table = (app as unknown as { routes?: unknown }).routes;
    const routes = Array.isArray(table)
      ? (table as Array<{ method?: unknown; path?: unknown }>)
      : [];
    if (routes.length !== cachedRouteCount) {
      cachedRouteCount = routes.length;
      compiledRoutes = [];
      for (const route of routes) {
        if (typeof route.method !== "string" || typeof route.path !== "string") continue;
        if (route.path === "") continue;
        compiledRoutes.push({
          method: route.method.toUpperCase(),
          path: route.path,
          regex: compileRoutePattern(route.path),
        });
      }
    }
    return compiledRoutes;
  };

  const resolveRouteLabel = (
    method: string,
    pathname: string,
    anyMethod = false,
  ): string | undefined => {
    const upper = method.toUpperCase();
    for (const route of routePatterns()) {
      if (!anyMethod && route.method !== upper && route.method !== "ALL") {
        if (!(upper === "HEAD" && route.method === "GET")) continue;
      }
      if (route.regex.test(pathname)) return route.path;
    }
    return undefined;
  };

  const recordOutcome = (state: RequestState, request: Request, outcome: RecordedOutcome): void => {
    if (state.finalized) return;
    state.finalized = true;
    const method = request.method.toUpperCase();
    const pathname = safePathname(request.url);
    const routeLabel =
      outcome.route ??
      resolveRouteLabel(method, pathname, outcome.anyMethod === true) ??
      "unmatched";
    const status = outcome.status;
    const errorCode = outcome.errorCode !== undefined ? outcome.errorCode : state.errorCode;
    const latencyMs = Math.max(0, performance.now() - state.startedAtMs);
    const fields: LogFields = {
      method,
      path: pathname,
      route: routeLabel,
      status,
      latency_ms: Math.round(latencyMs * 1000) / 1000,
      request_id: state.requestId,
      error_code: errorCode,
    };
    if (outcome.contentLength !== undefined) fields.content_length = outcome.contentLength;
    if (status >= 500) logger.error("http_request", fields);
    else if (status >= 400) logger.warn("http_request", fields);
    else logger.info("http_request", fields);
    metrics.observe({ service: name, method, route: routeLabel, status, durationMs: latencyMs });
  };

  app.onRequest(async (ctx: RequestHookContext): Promise<Response | void> => {
    const state = getOrCreateRequestState(ctx.request);
    ctx.set.headers["X-Request-ID"] = state.requestId;
    for (const [header, value] of Object.entries(SECURITY_HEADERS)) ctx.set.headers[header] = value;

    if (corsPublic) {
      const corsHeaders = publicCorsHeaders(ctx.request);
      for (const [header, value] of Object.entries(corsHeaders)) ctx.set.headers[header] = value;
      if (isPublicCorsPreflight(ctx.request)) {
        const headers = new Headers(corsHeaders);
        for (const [header, value] of Object.entries(SECURITY_HEADERS)) headers.set(header, value);
        headers.set("X-Request-ID", state.requestId);
        recordOutcome(state, ctx.request, {
          status: 204,
          errorCode: null,
          contentLength: 0,
          anyMethod: true,
        });
        return new Response(null, { status: 204, headers });
      }
    }

    if (await exceedsBodyLimit(ctx.request, maxBodyBytes)) {
      throw payloadTooLarge();
    }
  });

  app.derive((ctx: DeriveHookContext): ServiceDerived => {
    const state = getOrCreateRequestState(ctx.request);
    const server = ctx.server;
    return {
      requestId: state.requestId,
      clientIp: resolveClientIp(ctx.request, server, trustProxy),
    };
  });

  app.onError((ctx: ErrorHookContext): Response => {
    const state = getOrCreateRequestState(ctx.request);
    const codeHint = typeof ctx.code === "string" ? ctx.code : undefined;
    const normalized = normalizeError(ctx.error, codeHint);
    state.errorCode = normalized.code;
    const method = ctx.request.method.toUpperCase();
    const path = safePathname(ctx.request.url);
    return sendError(ctx, state.requestId, ctx.error, {
      logger,
      logFields: { method, path, route: resolveRouteLabel(method, path) ?? "unmatched" },
      ...(codeHint !== undefined ? { codeHint } : {}),
    });
  });

  app.onAfterResponse((ctx: AfterResponseHookContext): void => {
    const state = getOrCreateRequestState(ctx.request);
    if (state.finalized) return;
    const response = ctx.responseValue !== undefined ? ctx.responseValue : ctx.response;
    const status = numericStatus(ctx.set.status, response);
    const route = typeof ctx.route === "string" && ctx.route !== "" ? ctx.route : undefined;
    const contentLength = determineContentLength(ctx.set.headers, response);
    recordOutcome(state, ctx.request, {
      status,
      errorCode: state.errorCode,
      contentLength,
      route,
    });
  });

  app.get("/healthz", ({ set }) => {
    set.headers["cache-control"] = "no-store";
    return { status: "ok", service: name, version };
  });

  app.get("/readyz", async ({ set }) => {
    set.headers["cache-control"] = "no-store";
    const checks = await Promise.all(
      readinessChecks.map(async (item): Promise<{ name: string; ok: boolean }> => {
        try {
          const result = await item.check();
          return { name: item.name, ok: result === true };
        } catch (error) {
          logger.warn("readiness_check_failed", {
            check: item.name,
            error_message: error instanceof Error ? error.message : String(error),
          });
          return { name: item.name, ok: false };
        }
      }),
    );
    const ok = checks.every((item) => item.ok);
    if (!ok) set.status = 503;
    return { status: ok ? "ok" : "degraded", checks };
  });

  app.get("/metrics", () => {
    const body = metrics.render();
    return new Response(body, {
      status: 200,
      headers: {
        "content-type": METRICS_CONTENT_TYPE,
        "cache-control": "no-store",
        "content-length": String(textEncoder.encode(body).byteLength),
      },
    });
  });

  if (options.openapi?.enabled !== false) {
    const title = options.openapi?.title ?? name;
    const description = options.openapi?.description ?? `${name} service`;
    const plugin = openapi({
      path: "/openapi",
      specPath: "/openapi/json",
      documentation: {
        info: {
          title,
          version,
          description,
        },
      },
    });
    app.use(plugin as never);
  }

  if (timeoutMs !== undefined) {
    mountRequestTimeout(app, (base, request) => {
      const state = getOrCreateRequestState(request);
      let timer: ReturnType<typeof setTimeout> | undefined;
      const timeoutPromise = new Promise<Response>((resolve) => {
        timer = setTimeout(() => {
          timer = undefined;
          if (state.finalized) return;
          const error = new ApiError(504, "request_timeout", "Request timed out");
          const response = sendError(undefined, state.requestId, error);
          recordOutcome(state, request, {
            status: 504,
            errorCode: "request_timeout",
            contentLength: headerNumber(response.headers, "content-length"),
          });
          resolve(response);
        }, timeoutMs);
      });
      return Promise.race([
        Promise.resolve(base(request) as Response | Promise<Response>),
        timeoutPromise,
      ]).finally(() => {
        if (timer !== undefined) {
          clearTimeout(timer);
          timer = undefined;
        }
      });
    });
  }

  return app;
}
