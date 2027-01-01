<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# `@axl-cloud/service-kit`

Shared TypeScript service foundation for the Bun + Elysia services in
`axl-cloud-service`. It provides one consistent operational surface for every
service: request IDs, structured JSON access logs, the shared error envelope,
security headers, health and readiness probes, Prometheus metrics, optional
public CORS, ETag/conditional responses, bearer authentication, GitHub webhook
verification, environment helpers, a token bucket rate limiter and graceful
shutdown.

The kit targets **Bun 1.5 + Elysia 1.4 + TypeScript 6** and has no runtime
dependencies beyond Elysia, `@elysiajs/openapi` and `jose`.

## Quick start

```ts
import {
  bearerGuard,
  cacheControl,
  createLogger,
  createService,
  installShutdown,
  intEnv,
  loadEnvConfig,
  sendConditional,
  strongEtag,
} from "@axl-cloud/service-kit";

// Validate required configuration at startup (errors list variable names only).
loadEnvConfig(["DATABASE_URL"]);
const port = intEnv("PORT", 3000);
const logger = createLogger({ service: "announcements", level: "info" });

const app = createService({
  name: "announcements",
  version: "0.1.0",
  logger,
  corsPublic: true,
  readinessChecks: [
    {
      name: "database",
      check: async () => {
        /* ping the database */
        return true;
      },
    },
  ],
});

// Public read route: cacheable, conditional GET friendly, CORS enabled.
app.get("/api/public/announcements", ({ request }) => {
  const announcements = [{ id: "a1", title: "Welcome" }];
  return sendConditional(request, announcements, {
    etag: strongEtag(JSON.stringify(announcements)),
    cacheControl: cacheControl({
      public: true,
      maxAge: 60,
      staleWhileRevalidate: 300,
    }),
    vary: "Accept-Encoding",
  });
});

// Admin route guarded with a bearer token resolved per request.
const adminGuard = bearerGuard(() => process.env.ADMIN_TOKEN);
app.get("/v1/admin/announcements", ({ requestId }) => ({ items: [], requestId }), {
  beforeHandle: (ctx) => {
    const error = adminGuard(ctx);
    if (error !== undefined) throw error;
  },
});

app.listen(port);
installShutdown(app, { logger });
```

Every route handler receives the derived context values `requestId` and
`clientIp`. `getRequestId(ctx)` / `getRequestId(request)` is available as a
helper when only a context fragment is at hand.

## `createService(options)`

Creates a configured `Elysia` instance and mounts the kit's hooks and routes.
Routes added after `createService()` are covered by all hooks and are included
in the OpenAPI document.

| Option             | Type                                 | Default                           | Description                                                                                     |
| ------------------ | ------------------------------------ | --------------------------------- | ----------------------------------------------------------------------------------------------- |
| `name`             | `string`                             | required                          | Service name used in logs, `/healthz`, metrics and OpenAPI.                                     |
| `version`          | `string`                             | required                          | Service version used in `/healthz` and OpenAPI.                                                 |
| `logLevel`         | `string`                             | `process.env.LOG_LEVEL` or `info` | `debug`, `info`, `warn` or `error` (case-insensitive). Invalid values fail startup.             |
| `requestTimeoutMs` | `number`                             | disabled                          | Per-request timeout in ms. Timed-out requests receive `504` `request_timeout`. `0` disables it. |
| `maxBodyBytes`     | `number`                             | `1048576` (1 MiB)                 | Maximum accepted request body size. Larger bodies receive `413` `payload_too_large`.            |
| `openapi`          | `{ enabled?, title?, description? }` | enabled                           | Mounts `@elysiajs/openapi` at `/openapi` and `/openapi/json`.                                   |
| `readinessChecks`  | `Array<{ name, check }>`             | `[]`                              | Checks executed by `/readyz`; `check` may be sync or async.                                     |
| `corsPublic`       | `boolean`                            | `false`                           | Enables public CORS and preflight handling for GET/HEAD/OPTIONS.                                |
| `trustProxy`       | `boolean`                            | `false`                           | Derives `clientIp` from `X-Forwarded-For` / `X-Real-IP`.                                        |
| `logger`           | `Logger`                             | JSON logger on stdout             | Custom logger (embedding/tests); when supplied its level applies.                               |

Endpoints mounted automatically:

| Path                | Behavior                                                                                                                                                                             |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET /healthz`      | `200` `{ "status": "ok", "service": "<name>", "version": "<version>" }`.                                                                                                             |
| `GET /readyz`       | Runs `readinessChecks`; `200` `{ "status": "ok", "checks": [{ "name", "ok": true }] }` or `503` `{ "status": "degraded", "checks": [...] }`. A throwing check counts as `ok: false`. |
| `GET /metrics`      | Prometheus text format `0.0.4` (`text/plain; version=0.0.4; charset=utf-8`).                                                                                                         |
| `GET /openapi`      | Scalar API reference UI (when OpenAPI is enabled).                                                                                                                                   |
| `GET /openapi/json` | OpenAPI JSON document (when OpenAPI is enabled).                                                                                                                                     |

`openapi.title` defaults to `name`, `openapi.description` defaults to
`"<name> service"`, and the info version is `version`. Set
`openapi: { enabled: false }` to disable both documentation routes.

### Request timeouts

When `requestTimeoutMs` is enabled the service wraps the fetch entry point and
returns a `504` envelope with the same request ID and security headers when a
handler exceeds the limit. The underlying handler is not forcefully cancelled;
late completions are ignored for logging and metrics so exactly one outcome is
recorded. To keep the wrapper authoritative, the instance disables Elysia's
native Bun route optimization (`systemRouter: false`) only when a timeout is
configured.

### Body size limit

Request bodies are checked against `maxBodyBytes` before handlers run. A
declared `Content-Length` over the limit is rejected immediately; actual bytes
are also counted on a cloned request stream to catch chunked/undeclared bodies.
Oversized requests receive the shared `413` `payload_too_large` envelope.

## Request IDs

- Incoming `X-Request-ID` is accepted only when it is 1–128 characters of
  printable ASCII without whitespace or control characters (`[\x21-\x7E]`).
- Otherwise a UUID v4 is generated with `crypto.randomUUID()`.
- The value is exposed as the derived context property `requestId` and is set
  on every response (`X-Request-ID`), including errors, `304` responses,
  preflight responses, OpenAPI routes and timeouts.
- `getRequestId(source)` reads it from a bare `Request`, a derived context, or
  an Elysia context (`ctx.request` lookup also works in error handlers).

## Structured JSON logging

`createLogger({ service, level, write?, now?, base? })` writes one JSON object
per line to stdout. Supported levels are `debug`, `info`, `warn`, `error`
(threshold filtering). Reserved fields (`ts`, `level`, `service`, `msg`) are
always present; errors and circular values are serialized safely.

Every request produces exactly one access log record with `msg: "http_request"`:

```json
{
  "method": "GET",
  "path": "/items/42",
  "route": "/items/:id",
  "status": 200,
  "latency_ms": 0.83,
  "request_id": "...",
  "error_code": null,
  "content_length": 17,
  "ts": "2026-12-31T00:00:00.000Z",
  "level": "info",
  "service": "announcements",
  "msg": "http_request"
}
```

- Levels: `2xx/3xx` → `info`, `4xx` → `warn`, `5xx` → `error`.
- `error_code` is the envelope code for failed requests and `null` otherwise.
- `content_length` is included when it can be determined from the response or
  declared headers.
- `route` is the matched route pattern (`/items/:id`) or `unmatched`.
- `Authorization`, `Cookie`, other request headers and request bodies are never
  logged. Unknown 500 errors are logged separately as `unhandled_error` with
  the real error name/message/stack for operators; responses never include it.

## Error envelope contract

All error responses use the same JSON shape:

```json
{
  "error": {
    "code": "not_found",
    "message": "Not found",
    "request_id": "9f0c2b1d-..."
  }
}
```

`ApiError` responses may add an optional `details` field when the error was
constructed with details.

| Source                                                            | Status   | `code`              | Notes                                                                 |
| ----------------------------------------------------------------- | -------- | ------------------- | --------------------------------------------------------------------- |
| `ApiError(status, code, message, { details?, headers?, cause? })` | `status` | `code`              | Message/details exposed as constructed; custom headers preserved.     |
| Elysia `NOT_FOUND` / unknown route                                | `404`    | `not_found`         | Message `Not found`.                                                  |
| Elysia `VALIDATION`                                               | `400`    | `validation_failed` | Message `Request validation failed`.                                  |
| Elysia `PARSE` / malformed body                                   | `400`    | `bad_request`       | Message `Malformed request body`.                                     |
| Elysia `INVALID_COOKIE_SIGNATURE`                                 | `400`    | `bad_request`       | Message `Invalid cookie signature`.                                   |
| Any other thrown value / unknown error                            | `500`    | `internal_error`    | Message `Internal server error`; stack and details are never exposed. |

Factories: `badRequest(code, message, details?)`, `unauthorized()`,
`forbidden()`, `notFound()`, `conflict()`, `tooManyRequests(retryAfterSeconds?)`,
`payloadTooLarge()`, `internal()`, `serviceUnavailable()`. `tooManyRequests`
sets `Retry-After` when seconds are supplied.

`sendError(ctxOrSet, requestId, err, options?)` maps any error and returns a
ready-to-send `Response`, updating `set.status` when given an Elysia context or
a `set` object. `normalizeError(err, codeHint?)` and
`toErrorEnvelope(err, requestId, codeHint?)` expose the mapping without
building a response.

## Headers and route-class conventions

### All responses

- `X-Request-ID: <request id>`
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: no-referrer`

### Public read routes

- Use `GET`/`HEAD` and safe, cacheable responses.
- `corsPublic: true` (or the reusable `withPublicCors` Elysia plugin) adds
  `Access-Control-Allow-Origin: *` to `GET`, `HEAD` and `OPTIONS` responses.
- Preflight (`OPTIONS` with `Origin` + `Access-Control-Request-Method`) returns
  `204` with `Access-Control-Allow-Methods: GET, HEAD, OPTIONS`,
  `Access-Control-Allow-Headers` (advertises `Accept-Language`, `Content-Type`,
  `X-Axl-*` and echoes permitted requested names; disallowed headers are never
  echoed), `Access-Control-Max-Age: 86400` and
  `Vary: Access-Control-Request-Headers`.
  With `corsPublic` enabled preflight requests are logged and counted once.
- Prefer `sendConditional()` with `strongEtag()` and `cacheControl()` for
  cacheable JSON. `304 Not Modified` keeps `ETag`, `Cache-Control` and `Vary`
  and has no body. `If-None-Match` supports lists, weak `W/` tags and `*`.

```ts
const body = { items: [] as string[] };
return sendConditional(request, body, {
  // Omit `etag` to hash the JSON body automatically, or pass `strongEtag(...)`.
  etag: strongEtag(JSON.stringify(body)),
  cacheControl: cacheControl({ public: true, maxAge: 60, sMaxAge: 120, staleWhileRevalidate: 30 }),
  vary: "Accept-Encoding",
});
```

### Admin and internal routes

- Use `POST`/`PUT`/`PATCH`/`DELETE` for mutations and never enable public CORS
  for them.
- Guard them with bearer auth or OIDC authorization (below). Missing
  configuration fails closed with `503` `auth_unconfigured`; missing/invalid
  credentials return `401` `unauthorized` with `WWW-Authenticate: Bearer`.
- Set `Cache-Control: no-store` on authenticated or sensitive responses.
- Use the rate limiter and `rateLimitResponse(retryAfterSeconds)` for
  `429` responses with `Retry-After`.

### Bearer authentication

`requireBearer(request, expectedToken, { headerName? })` returns
`ApiError | undefined` using a constant-time SHA-256 digest comparison. With a
custom `headerName`, both `Bearer <token>` and a raw token value are accepted.
`bearerGuard(expectedToken | () => string | undefined, { headerName? })` wraps
it as `(ctx | request) => ApiError | undefined`; resolve the token lazily from
the environment for per-request configuration. `assertBearer(...)` throws the
error directly.

Elysia treats a returned `Error` from `beforeHandle` as a response value, not a
thrown error. Throw the guard's error (or call `assertBearer`) inside hooks:

```ts
const guard = bearerGuard(() => process.env.ADMIN_TOKEN);
app.get("/v1/admin/items", ({ requestId }) => ({ items: [], requestId }), {
  beforeHandle: (ctx) => {
    const error = guard(ctx);
    if (error !== undefined) throw error;
  },
});
```

### OIDC authorization

`createOidcVerifier({ issuer, audience, jwksUrl?, roleClaim?, roleMap?,
defaultRoles?, clockToleranceSeconds?, fetch?, timeoutMs? })` verifies OIDC
bearer tokens with `jose` against an explicit JWKS URL or discovered
`${issuer}/.well-known/openid-configuration` → `jwks_uri` (cached lazily; no
network at construction). Accepted algorithms are `RS256`, `RS384`, `RS512`,
`ES256`, `ES384` and `EdDSA`; `none` and HMAC tokens are rejected. Issuer,
audience, `exp` and `nbf` are validated with a 30s default clock tolerance; a
`sub` or `email` claim is required. Roles come from `roleClaim` (default
`roles`; string array or space/comma-separated string), are mapped through
`roleMap` (unmapped pass through), and are merged with `defaultRoles`. The
verifier returns `{ subject, email?, name?, roles }` or throws a typed
`OidcVerificationError` that never includes the raw token.

`authorizeAdmin(request, { adminToken?, oidc?, operatorHeader? },
requiredRoles)` returns `{ ok: true, actor, method, roles }` or
`{ ok: false, error }`:

- No `adminToken` and no `oidc` verifier -> `503 auth_unconfigured`.
- Matching static `adminToken` (constant-time) -> full access (`["admin"]`),
  actor from `X-Axl-Operator` (trimmed to 128 chars) or `admin`.
- Otherwise the `oidc` verifier runs: invalid/missing token -> `401
  unauthorized`; missing any required role (unless the token has `admin`) ->
  `403 forbidden`; success uses `email` (then `subject`, then `name`) as actor.

```ts
const oidc = createOidcVerifier({
  issuer: process.env.OIDC_ISSUER!,
  audience: process.env.OIDC_AUDIENCE!,
  jwksUrl: process.env.OIDC_JWKS_URL,
  defaultRoles: ["announcement"],
});
const auth = await authorizeAdmin(request, { adminToken: process.env.ADMIN_TOKEN, oidc }, [
  "announcement",
]);
if (!auth.ok) throw auth.error;
```

### GitHub webhook verification

`verifyGitHubSignature(rawBody, signatureHeader, secret)` checks
`sha256=<hex>` HMAC-SHA256 signatures with a timing-safe comparison and returns
`false` for malformed headers or an empty secret.

`verifyWebhookRequest(request, secret)` clones the request, reads the raw body
text and verifies `X-Hub-Signature-256`, leaving the original request readable
by the handler. Elysia's default JSON parser consumes the request body before
handlers run, so register webhook routes with `parse: "none"` and parse the
body inside the handler after verification:

```ts
app.post(
  "/webhooks/github",
  async ({ request }) => {
    if (!(await verifyWebhookRequest(request, process.env.GITHUB_WEBHOOK_SECRET ?? ""))) {
      throw new ApiError(401, "invalid_signature", "Invalid webhook signature");
    }
    const payload = await request.json();
    return { received: true, action: (payload as { action?: string }).action };
  },
  { parse: "none" },
);
```

### Rate limiting

```ts
const limiter = createRateLimiter({
  limit: { ratePerSecond: 5, burst: 10 },
  idleTtlMs: 10 * 60_000,
});

app.get("/v1/public/feed", ({ request, clientIp }) => {
  const key = clientIp ?? "unknown";
  const result = limiter.allow(key);
  if (!result.allowed) throw rateLimitResponse(result.retryAfterSeconds);
  return { ok: true, remaining: result.remaining };
});
```

`allow(key)` returns `{ allowed, retryAfterSeconds, remaining }`. Buckets refill
continuously up to `burst`; idle buckets are pruned on access, by a periodic
timer (unref'd; disable with `autoPrune: false`) and manually with `prune()`.
Call `close()` when discarding a limiter.

### Environment helpers

Values are read from `process.env` unless an explicit env map is supplied.
Errors name the offending variables but never echo their values.

- `requireEnv(name, env?)` — required non-empty string.
- `loadEnvConfig(names, env?)` — validates all required names at once and
  returns them as a record.
- `optionalEnv(name, env?)` / `optionalEnv(name, fallback, env?)` — optional
  string.
- `intEnv(name, fallback, env?)` — safe integer; invalid values throw.
- `boolEnv(name, fallback, env?)` — `1/0`, `true/false`, `yes/no`, `on/off`.
- `parseLogLevel(value, fallback?)` — case-insensitive log level parsing.

### Environment variables

| Variable    | Read by                                             | Values                           | Default |
| ----------- | --------------------------------------------------- | -------------------------------- | ------- |
| `LOG_LEVEL` | `createService` (when `logLevel` option is omitted) | `debug`, `info`, `warn`, `error` | `info`  |

Service-specific variables (tokens, database URLs, ports, feature flags) are
declared by each service via the helpers above and documented in that
service's `.env.example`.

### Graceful shutdown

```ts
const dispose = installShutdown(app, {
  signals: ["SIGINT", "SIGTERM"], // default
  timeoutMs: 10_000, // default; calls app.stop(true) after the timeout
  logger,
});
```

`installShutdown` calls `app.stop()` on the first signal, ignores repeated
signals, forces `app.stop(true)` after `timeoutMs`, logs failures and calls
`onError`. The returned disposer removes listeners. Installing twice for the
same app returns the existing disposer without adding duplicate listeners.
`signals` and `target` are injectable (for example with an `EventEmitter` in
tests).

## Metrics

`GET /metrics` exposes Prometheus text format `0.0.4` with one series set per
`service`, `method`, `route`, `status` label combination:

- `axl_http_requests_total`
- `axl_http_request_duration_seconds_sum`
- `axl_http_request_duration_seconds_count`

`route` uses Elysia's matched route pattern so parameter values never create
new label sets; unknown routes and pre-routing failures are labelled
`unmatched`. Methods are normalized to uppercase; invalid values become
`OTHER`.

## Public API summary

- Service: `createService`, types `CreateServiceOptions`, `OpenApiOptions`,
  `ReadinessCheck`, `ServiceDerived`, `ServiceInstance`.
- Errors: `ApiError`, `sendError`, `normalizeError`, `toErrorEnvelope`,
  `serializeError`, `isApiError`, factories `badRequest`, `unauthorized`,
  `forbidden`, `notFound`, `conflict`, `tooManyRequests`, `payloadTooLarge`,
  `internal`, `serviceUnavailable`.
- Request/response helpers: `getRequestId`, `isValidRequestId`,
  `resolveRequestId`, `SECURITY_HEADERS`, `applySecurityHeaders`,
  `publicCorsHeaders`, `publicCorsPreflightResponse`, `isPublicCorsPreflight`,
  `resolvePublicCorsAllowHeaders`, `withPublicCors`, `strongEtag`,
  `isNotModified`, `cacheControl`, `sendConditional`.
- Auth/webhooks: `requireBearer`, `assertBearer`, `bearerGuard`,
  `timingSafeEqualStrings`, `createOidcVerifier`, `authorizeAdmin`,
  `OidcVerificationError`, `OIDC_ALLOWED_ALGORITHMS`, `verifyGitHubSignature`,
  `verifyWebhookRequest`.
- Operations: `createLogger`, `LOG_LEVELS`, `createMetricsRegistry`,
  `METRICS_CONTENT_TYPE`, `createRateLimiter`, `rateLimitResponse`,
  `installShutdown`, `requireEnv`, `loadEnvConfig`, `optionalEnv`, `intEnv`,
  `boolEnv`, `parseLogLevel`.

## Scripts

Run from `packages/ts/service-kit`:

| Command                                           | Description                         |
| ------------------------------------------------- | ----------------------------------- |
| `bun test`                                        | Run the `bun:test` suite.           |
| `bun run typecheck` / `bunx tsc -p tsconfig.json` | Strict TypeScript check (no emit).  |
| `bun run lint`                                    | Run `oxlint src test`.              |
| `bun run check`                                   | `tsc -p tsconfig.json && bun test`. |

Workspace-level equivalents:

- `pnpm --filter @axl-cloud/service-kit test`
- `pnpm --filter @axl-cloud/service-kit typecheck`
- `pnpm --filter @axl-cloud/service-kit lint`
- `pnpm --filter @axl-cloud/service-kit check`
