<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Go servicekit

Shared HTTP runtime for the Go services in `axl-cloud-service` (gateway,
updates, assets, mirrors, security, analytics, news). Built on Go 1.27 and
Echo v5.

It provides:

- environment-driven `Config` with validation and secret-redacted logging
- an Echo v5 server wrapper with graceful shutdown (`New`, `Start`, `Shutdown`, `Run`)
- request IDs (`X-Request-ID`) with safe pass-through or UUIDv4 generation
- structured JSON access logs via `log/slog`
- the shared error envelope and centralized error handling
- `/healthz` and `/readyz` endpoints
- Prometheus metrics served only on an internal listener (`/metrics`)
- trusted-proxy client IP resolution, optional Cloudflare-only origin gate
- security headers, CORS helper, admin/service authentication (static token and optional OIDC role-based authorization), GitHub webhook verification
- subpackages `ratelimit`, `etag`, and `httprange`

## Configuration

`servicekit.LoadConfigFromEnv()` reads the process environment and validates
the result. For tests, use `servicekit.ConfigFromLookup(func(string) string)`
(empty values mean unset) or `servicekit.ConfigFromLookupEnv(func(string) (string, bool))`
(explicit empty values override defaults). `servicekit.DefaultConfig(name)`
builds a validated-by-default config in code.

| Variable                 | Config field        | Default               | Notes                                                                    |
| ------------------------ | ------------------- | --------------------- | ------------------------------------------------------------------------ |
| `SERVICE_NAME`           | `ServiceName`       | required              | `[A-Za-z0-9._-]`, used in logs, health and metrics labels                |
| `SERVICE_VERSION`        | `Version`           | empty                 | shown in `/healthz` and attached to logs when set                        |
| `HTTP_ADDR`              | `HTTPAddr`          | `:8080`               | public listener (`host:port`)                                            |
| `INTERNAL_ADDR`          | `InternalAddr`      | `:9090`               | internal listener serving only `/metrics`; set to empty to disable       |
| `LOG_LEVEL`              | `LogLevel`          | `info`                | `debug`, `info`, `warn`, `error`                                         |
| `TRUSTED_PROXY_CIDRS`    | `TrustedProxyCIDRs` | `127.0.0.0/8,::1/128` | comma-separated CIDRs; empty trusts no forwarding headers                |
| `ADMIN_TOKEN`            | `AdminToken`        | empty                 | admin routes return `503 admin_auth_unconfigured` until set              |
| `INTERNAL_SERVICE_TOKEN` | `ServiceToken`      | empty                 | service routes return `503 service_auth_unconfigured` until set          |
| `GITHUB_WEBHOOK_SECRET`  | `WebhookSecret`     | empty                 | webhook routes return `503 webhook_secret_unconfigured` until set        |
| `REQUEST_TIMEOUT`        | `RequestTimeout`    | `15s`                 | Go duration (`15s`, `2m`) or integer seconds                             |
| `MAX_BODY_BYTES`         | `MaxBodyBytes`      | `1048576` (1 MiB)     | decimal bytes                                                            |
| `OIDC_ISSUER`            | `OIDCIssuer`        | empty                 | exact `iss` match and discovery base URL; all OIDC vars empty = disabled |
| `OIDC_AUDIENCE`          | `OIDCAudience`      | empty                 | required when OIDC is enabled; `aud` string or array                     |
| `OIDC_JWKS_URL`          | `OIDCJWKSURL`       | empty                 | optional absolute http(s) URL; otherwise discovery provides `jwks_uri`   |
| `OIDC_ROLE_CLAIM`        | `OIDCRoleClaim`     | `roles`               | claim with a string array or space/comma-separated string                |
| `OIDC_ROLE_MAP`          | `OIDCRoleMap`       | empty                 | optional JSON object mapping claim values to a role or role array        |
| `OIDC_DEFAULT_ROLES`     | `OIDCDefaultRoles`  | empty                 | comma-separated roles granted to every valid OIDC token                  |

Secrets are never logged. `Config` implements `slog.LogValuer` and
`fmt.Stringer` with redacted output (`admin_token_set`, etc.). `Validate()`
returns errors that never include secret values. OIDC access tokens are never
logged; verification failures are logged at debug/warn level without the
token. If any OIDC variable is set, `OIDC_ISSUER` and `OIDC_AUDIENCE` are
required, and configured URLs must be absolute `http(s)` URLs.
`OIDC_ROLE_MAP` must be a JSON object whose values are strings or arrays of
strings.

## Quick start

```go
package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func main() {
	cfg, err := servicekit.LoadConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	srv, err := servicekit.New(cfg,
		servicekit.WithReadinessCheck("postgres", func(ctx context.Context) error {
			// ping the database here
			return nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Public GET routes can opt into CORS individually...
	srv.Echo.GET("/v1/announcements", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, []string{})
	}, servicekit.CORS())

	// ...or enable it globally with servicekit.WithCORS(true).
	srv.Echo.GET("/v1/admin/announcements", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, []string{})
	}, srv.AdminAuth())

	// Run cancels on SIGINT/SIGTERM and drains in-flight requests.
	if err := srv.Run(context.Background()); err != nil {
		log.Printf("server stopped: %v", err)
		os.Exit(1)
	}
}
```

`New` mounts health endpoints and the core middleware on `srv.Echo`; mount
your own routes on `srv.Echo` (or Echo groups) before calling `Start` or
`Run`. `srv.Handler()` exposes the public `http.Handler` for tests with
`httptest`. `srv.Internal` is the internal Echo instance (nil when
`InternalAddr` is empty); `srv.MetricsHandler()` returns the raw Prometheus
handler.

### Options

| Option                                               | Effect                                                                     |
| ---------------------------------------------------- | -------------------------------------------------------------------------- |
| `WithLogger(*slog.Logger)`                           | use a custom logger instead of the JSON logger built from `LogLevel`       |
| `WithLogWriter(io.Writer)`                           | write the default JSON logger to a custom writer                           |
| `WithReadinessCheck(name, func(ctx) error)`          | add a named readiness check (names unique, non-empty)                      |
| `WithReadinessTimeout(d)`                            | bound parallel readiness checks (default `3s`)                             |
| `WithRouteClassResolver(func(*echo.Context) string)` | derive `route_class` for logs/metrics; empty falls back to `SetRouteClass` |
| `WithCloudflareOnly(bool)`                           | enable the Cloudflare-only origin gate                                     |
| `WithCloudflareCIDRs(...string)`                     | override the embedded Cloudflare ranges                                    |
| `WithMetricsRegistry(*prometheus.Registry)`          | reuse an existing registry                                                 |
| `WithCollectors(...prometheus.Collector)`            | register custom collectors at construction                                 |
| `WithHealthRoutes(bool)`                             | enable/disable automatic `/healthz` and `/readyz` (default enabled)        |
| `WithSecurityHeaders(bool)`                          | enable/disable default security headers (default enabled)                  |
| `WithCORS(bool)` / `WithCORSConfig(CORSConfig)`      | enable global CORS for public GET routes                                   |
| `WithAccessLog(bool)`                                | enable/disable the JSON access log (default enabled)                       |
| `WithMetrics(bool)`                                  | enable/disable metrics setup and `/metrics` (default enabled)              |
| `WithTimeoutMiddleware(bool)`                        | enable/disable the global request timeout middleware (default enabled)     |
| `WithShutdownTimeout(d)`                             | graceful drain budget for `Start`/`Run` (default `10s`)                    |

Custom collectors can also be added later with `srv.RegisterCollector(c)`.

## Middleware order

`New` installs this chain on the public Echo instance (outermost first):

1. internal context logger
2. `RequestIDMiddleware` — validates or generates `X-Request-ID`, stores it, always echoes it
3. `RealIPMiddleware` — resolves the client IP using `TrustedProxyCIDRs`
4. metrics middleware (outside access logging so it sees the final status)
5. access log middleware — writes the JSON access line and renders errors through `WriteError`
6. panic recovery (`middleware.Recover`)
7. security headers
8. CORS (when enabled with `WithCORS`/`WithCORSConfig`)
9. Cloudflare-only gate (when enabled)
10. timeout (`RequestTimeout`)
11. body limit (`MaxBodyBytes`)

The access log middleware owns error rendering: any error returned by a route
or later middleware is converted to the shared envelope before the response is
logged, so `status`, `response_bytes` and `error_code` are final.

Guidance for service-specific middleware:

- Mount route-level middleware on routes or groups: `srv.Echo.GET(path, handler, srv.AdminAuth())` for static tokens or `srv.Echo.GET(path, handler, srv.RequireRoles("release"))` for OIDC role checks with static `ADMIN_TOKEN` fallback.
- Rate limiting (`ratelimit.Middleware` / `(*ratelimit.Limiter).Middleware`) is
  route-level by design so different routes can use different rates and key
  functions (install ID, resolved IP, API key). The default key is `servicekit.RealIP`.
- Authentication middleware (`AdminAuth`, `ServiceAuth`, `GitHubWebhook`)
  should run on the specific routes that need it, not globally.
- For CORS on browser-facing public GET routes, prefer `WithCORS(true)` so
  `OPTIONS` preflight requests are answered even when only `GET` is registered.
  The per-route `servicekit.CORS()` helper adds headers to the route's own
  responses and overrides `Cross-Origin-Resource-Policy` to `cross-origin`;
  register an `OPTIONS` route (or use global CORS) if that route must answer
  preflight requests on its own.

## Error envelope

Every error response uses the same JSON shape:

```json
{
  "error": {
    "code": "not_found",
    "message": "not found",
    "request_id": "3a1f0d0e-6d0e-4d43-9a2d-6a4f5d0b1c2e"
  }
}
```

- `X-Request-ID` response header always matches `error.request_id`.
- `details` is included only when set with `(*APIError).WithDetails(...)`.
- Handlers return `*APIError` values built with `BadRequest(code, msg)`,
  `Unauthorized`, `Forbidden`, `NotFound`, `MethodNotAllowed`, `RequestTimeout`,
  `Conflict`, `PayloadTooLarge`, `TooManyRequests`, `Internal`,
  `ServiceUnavailable`, `GatewayTimeout`, or `NewAPIError(status, code, msg)`.
- `*echo.HTTPError` and Echo status errors map to their status with a default
  code (`bad_request`, `not_found`, `method_not_allowed`, `payload_too_large`,
  `rate_limited`, ...). The full mapping is `DefaultErrorCode`.
- Unknown errors become `500` with `code: "internal_error"` and message
  `"internal server error"`; the underlying error is logged server-side and
  never sent to the client. Panics are recovered through the same path.
- 404 and 405 responses use the envelope (`not_found`, `method_not_allowed`);
  405 keeps the `Allow` header.
- `servicekit.WriteError(c, err)` converts and writes an error from custom
  middleware. It is safe after the response is committed (it only logs).

Authentication failures:

| Middleware                               | Unconfigured                      | Bad credentials                                                                      |
| ---------------------------------------- | --------------------------------- | ------------------------------------------------------------------------------------ |
| `AdminAuth` / `srv.AdminAuth()`          | `503 admin_auth_unconfigured`     | `401 unauthorized` + `WWW-Authenticate: Bearer`                                      |
| `RequireRoles` / `srv.RequireRoles(...)` | `503 admin_auth_unconfigured`     | `401 unauthorized`; valid token without role → `403 forbidden` (`insufficient role`) |
| `ServiceAuth` / `srv.ServiceAuth()`      | `503 service_auth_unconfigured`   | `401 unauthorized`                                                                   |
| `GitHubWebhook` / `srv.GitHubWebhook()`  | `503 webhook_secret_unconfigured` | `401 invalid_signature`                                                              |
| Cloudflare-only gate                     | disabled by default               | `403 cloudflare_only`                                                                |
| Rate limiter                             | n/a                               | `429 rate_limited` + `Retry-After`                                                   |

All token comparisons are constant time (`ConstantTimeEqual`, `hmac.Equal`).

### OIDC role-based admin authorization

`RequireRoles(required ...string)` and `AuthorizeRoles(c, required...)` accept
an `Authorization: Bearer <token>` admin credential from either source:

1. **Static break-glass token**: when `ADMIN_TOKEN` is non-empty and matches in
   constant time, the request is allowed as full admin. `Operator(c)` stays
   empty so handlers keep using `X-Axl-Operator`/body operator handling.
2. **OIDC access token**: verified with `github.com/golang-jwt/jwt/v5` against
   the configured issuer/audience and cached JWKS. Supported algorithms are
   `RS256`, `RS384`, `RS512`, `ES256`, `ES384` and `EdDSA`; RSA, EC
   (`P-256`/`P-384`) and OKP (`Ed25519`) JWKs are supported. `alg=none` and
   HMAC tokens are rejected. `iss` must exactly equal `OIDC_ISSUER`, `aud`
   must contain `OIDC_AUDIENCE` (string or array), `exp`/`nbf` are checked
   with a 30 second leeway, and a non-empty `sub` or `email` is required.
   Verification failures return `401 unauthorized` without leaking details;
   tokens are never logged.

Resolved roles combine the `OIDC_ROLE_CLAIM` values (mapped through
`OIDC_ROLE_MAP`, unmapped values passing through), plus `OIDC_DEFAULT_ROLES`.
A token with the role `admin` passes every role check. `Required` roles are
matched as "any of"; passing no required roles accepts any valid OIDC token. A
valid token without a required role receives `403 forbidden` with message
`insufficient role`. When neither `ADMIN_TOKEN` nor OIDC is configured,
`RequireRoles` keeps the `AdminAuth` behavior (`503 admin_auth_unconfigured`).

On OIDC success the resolved identity (`email`, falling back to `sub`, then
`name`) is stored in the request context and exposed as `servicekit.Operator(c)`;
roles are exposed via `servicekit.Roles(c)`. Handlers should prefer
`Operator(c)` when non-empty for audit fields, then fall back to their existing
operator header/body handling.

`AuthorizeOIDC(c, required...)` performs the same OIDC verification and role
check without accepting the static admin token; services use it for endpoints
with their own dedicated static fallback token.

JWKS and discovery documents are fetched lazily with a 5 second HTTP timeout,
cached according to `Cache-Control: max-age` (default 5 minutes), and refreshed
when an unknown `kid` is encountered (rate limited to once per 30 seconds). If
`OIDC_JWKS_URL` is empty, the JWKS URL is read from
`${OIDC_ISSUER}/.well-known/openid-configuration` (`jwks_uri`).

#### Cloudflare Access

When Cloudflare Access protects the admin application, set:

```bash
OIDC_ISSUER=https://<team>.cloudflareaccess.com
OIDC_AUDIENCE=<Access application AUD tag>
OIDC_JWKS_URL=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs
# Either map Access groups/policies to roles or grant a default role:
OIDC_ROLE_MAP='{"Axolotl-Release":["release"],"Platform Admins":["admin"]}'
# or, when the Access application already restricts membership:
OIDC_DEFAULT_ROLES=release
```

## Health and readiness

`GET /healthz` (liveness) always returns `200` when the process is serving:

```json
{ "status": "ok", "service": "updates", "version": "1.2.3" }
```

`GET /readyz` runs registered checks in parallel, bounded by
`WithReadinessTimeout`, and returns `200` or `503`:

```json
{
  "status": "ok",
  "service": "updates",
  "checks": {}
}
```

A failing check returns `503` with `"status":"unavailable"` and per-check
`{"status":"error","error":"..."}` entries. Checks that do not finish before
the timeout are reported as `"check timed out"`. Check errors are included in
the readiness body, so checks should return safe, non-secret descriptions.

## Metrics

When enabled, Prometheus metrics are served at `GET /metrics` on the internal
listener only (`INTERNAL_ADDR`, default `:9090`). The public listener never
exposes `/metrics`.

- `http_requests_total{service,method,route,route_class,status}` — counter
- `http_request_duration_seconds{service,method,route,route_class,status}` — histogram
- Go collector (`go_*`) and process collector (`process_*`) metrics
- `route` is the matched route pattern (bounded cardinality); unmatched
  requests use `not_found` or `method_not_allowed`
- `route_class` comes from the resolver (or `SetRouteClass` inside a handler)
  and defaults to `other`

Each `Server` uses a fresh registry by default, so tests never collide. A
shared registry can be supplied with `WithMetricsRegistry`; existing HTTP
metric vectors and Go/process collectors are reused instead of panicking.

## Request IDs, client IP and Cloudflare gate

- `RequestIDMiddleware` accepts `X-Request-ID` only when supplied as a single
  value of 1–128 printable ASCII characters (`0x21`–`0x7E`, no whitespace or
  control characters); otherwise it generates a UUIDv4. The resolved ID is
  stored on the context (`RequestID(c)`) and written back to the request and
  response headers.
- `ResolveClientIP` / `RealIPMiddleware` ignore `X-Forwarded-For` and
  `X-Real-IP` unless the direct peer is inside `TrustedProxyCIDRs`. For trusted
  peers, `X-Forwarded-For` is walked right to left skipping trusted proxies,
  with `X-Real-IP` used only when `X-Forwarded-For` is absent. `RealIP(c)`
  returns the resolved IP and `c.RealIP()` is wired to the same logic.
- `CloudflareOnly(...)` / `WithCloudflareOnly(true)` rejects requests whose
  resolved client IP (from `RealIP`) is not in the embedded official
  Cloudflare IPv4/IPv6 ranges (`173.245.48.0/20`, `104.16.0.0/13`,
  `2400:cb00::/32`, ... from <https://www.cloudflare.com/ips-v4> and
  `/ips-v6`). Override the ranges with `WithCloudflareCIDRs(...)` or
  `CloudflareOnly(cidrs...)`. The gate expects the Cloudflare edge address to
  be the resolved client IP: for direct Cloudflare-to-origin traffic keep the
  default loopback-only trusted proxies; with a local reverse proxy in front,
  have it append the Cloudflare edge address to `X-Forwarded-For`. Local
  requests (for example through `cloudflared` on loopback) are rejected unless
  you disable the gate or override the ranges.

## Security headers and CORS

Default security headers on the public listener:

- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: no-referrer`
- `Cross-Origin-Resource-Policy: same-origin` (`cross-origin` when CORS is enabled)

`CORS()` applies `Access-Control-Allow-Origin: *`, allows
`GET, HEAD, OPTIONS` with `If-None-Match`, `If-Modified-Since`, `Range` and
`If-Range` request headers, exposes `ETag`, `Content-Range` and `Accept-Ranges`,
and answers `OPTIONS` preflight requests (with `Access-Control-Request-Method`)
with `204 No Content`. Use `CORSWithConfig` for a custom policy.

## Repository webhook verification

`GitHubWebhook(secret)` reads the raw request body once, verifies
`X-Hub-Signature-256: sha256=<hex>` with HMAC-SHA256 and constant-time
comparison, then restores `r.Body` (and `r.GetBody`) so handlers can decode the
payload. `VerifyGitHubWebhookSignature(secret, body, header)` is available for
custom flows. Requests rejected for size surface as `413 payload_too_large`.

## Subpackages

```go
import (
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/etag"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/httprange"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/ratelimit"
)
```

### `ratelimit`

In-memory token-bucket limiter keyed by caller-supplied strings:

```go
limiter, err := ratelimit.New(5, 10) // 5 req/s, burst 10
// or a ready-made middleware keyed by resolved client IP:
mw, err := ratelimit.Middleware(5, 10, nil)
srv.Echo.GET("/latest", handler, mw)
```

- `Allow(key) (allowed bool, retryAfter time.Duration, remaining int)`
- lazy refill, lazy periodic sweep (`WithSweepInterval`, `WithIdleTTL`),
  size bound (`WithMaxKeys`) and injectable clock (`WithClock`) for tests
- allowed requests get `X-RateLimit-Remaining`; denied requests get
  `429 rate_limited` and `Retry-After` in whole seconds

### `etag`

```go
tag := etag.Strong(body) // quoted SHA-256 ETag
if etag.NotModified(w, r, tag) {
	return // sets ETag and writes 304
}
```

`Match(ifNoneMatch, etag)` handles lists, weak validators (`W/"..."`), and `*`
using weak comparison as required for `If-None-Match`.

### `httprange`

```go
r, err := httprange.Parse(req.Header.Get("Range"), size)
if err != nil {
	if errors.Is(err, httprange.ErrInvalid) || errors.Is(err, httprange.ErrUnsatisfiable) {
		w.Header().Set("Content-Range", httprange.UnsatisfiedContentRange(size))
		// respond 416
	}
	// or ignore malformed headers and serve 200
}
if httprange.IfRangeMatches(req.Header.Get("If-Range"), etag, modTime) {
	w.Header().Set("Content-Range", httprange.ContentRange(r, size))
	// serve bytes [r.Start, r.End]
}
```

`Parse` resolves single ranges (`bytes=start-end`, `bytes=start-`, `bytes=-N`)
to inclusive `Start`/`End` and distinguishes malformed (`ErrInvalid`) from
unsatisfiable (`ErrUnsatisfiable`) headers. `IfRangeMatches` implements strong
ETag comparison and HTTP-date comparison.

## Development

```sh
cd packages/go/servicekit
GOWORK=off go vet ./...
GOWORK=off go test -race ./...
GOWORK=off go build ./...
```

On PowerShell: `$env:GOWORK = 'off'` before running the commands.
