<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# gateway

Public entry point for the Axolotl cloud ecosystem: request gatekeeper,
classifier, rate limiter and reverse proxy that routes requests to the owning
services. It contains routing, gating and proxying logic only — no domain
logic and no response caching. Admin endpoints rely on the owning upstream to
verify the bearer token/JWT; the gateway only checks that an
`Authorization: Bearer <token>` header is present.

See `docs/plans/2026-12-31-axl-cloud-service-plan.md` §6.1 and
`docs/compat/legacy-contracts.md` for legacy paths.

## Architecture

- `internal/routes` — declarative ordered route table (`{param}` segments and
  trailing `*` wildcards), producing a route class, upstream name, flags and
  `Allow` method union.
- `internal/app` — config/env loading, per-class gates, per-quota token-bucket
  rate limiters (`servicekit/ratelimit`), CORS/preflight handling, one
  `httputil.ReverseProxy` per configured upstream and the non-blocking
  analytics event emitter.
- `cmd/gateway` — loads config, builds the Echo v5 `servicekit.Server` with
  `WithRouteClassResolver`, mounts the gateway wildcard handler, runs until
  interrupted, then calls `App.Close()` to stop the analytics worker and flush
  pending events.

`servicekit` provides request IDs (`X-Request-ID`), structured access logs
(with `route_class`), panic recovery, security headers, trusted-proxy client
IP resolution (`TRUSTED_PROXY_CIDRS`), body limit, the shared error envelope,
`/healthz`, `/readyz` and the internal `/metrics` listener. The global
servicekit timeout middleware is disabled (`WithTimeoutMiddleware(false)`):
the gateway applies request-context timeouts per route class instead.
`/healthz`, `/readyz` and `/internal/*` are never proxied; `/internal/*` paths
hit the gateway fallback and return a `404 not_found` envelope.

Request flow:

1. `servicekit` middleware (request ID, real IP, access log, recover, body
   limit).
2. Route classifier (404 `not_found`; 405 `method_not_allowed` with sorted
   `Allow` header; union of declared methods for the path).
3. Per-class request timeout: streaming classes `assets.download` and
   `downloads.public` get no request-context deadline (long transfers are
   bounded only by upstream response-header timeouts and client disconnect);
   every other class, including CORS preflight and 404/405 handling, gets
   `context.WithTimeout(cfg.RequestTimeout)`.
4. CORS response header for CORS classes.
5. Cloudflare-only origin gate for `assets.download` when enabled
   (403 `cloudflare_only`).
6. Per-class / update-check token-bucket rate limit (429 `rate_limited` +
   `Retry-After`; allowed responses carry `X-RateLimit-Remaining`).
7. Admin header-presence gate for admin classes (401 `unauthorized`).
8. Upstream configured check (503 `upstream_unconfigured`; empty/unconfigured
   upstreams are never dialed).
9. CORS preflight answered at the gateway (204); otherwise reverse proxy.
10. If analytics emission is enabled, one whitelisted access event is enqueued
    non-blockingly after the response is written (dropped when the queue is
    full; it never affects the proxied response).

## Route classes

| Class                   | Paths                                                                                                                                                                 | Methods                                    | Gate                                                      | Upstream      |
| ----------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------ | --------------------------------------------------------- | ------------- |
| `announcements.public`  | `/api/public/announcements`, `/v1/announcements`                                                                                                                      | GET, HEAD, OPTIONS                         | CORS `*`                                                  | announcements |
| `announcements.admin`   | `/v1/admin/announcements`, `/v1/admin/announcements/{id}`, `/v1/admin/announcements/{id}/publish`, `/v1/admin/announcements/{id}/withdraw`                            | any method                                 | admin `Authorization: Bearer` header presence, rate limit | announcements |
| `updates.public`        | `/api/health`, `/latest`, `/api/versions`, `/api/versions/{version}`, `/api/downloads/latest`, `/api/downloads/{version}`, `/v1/updates/check`, `/v1/updates/notices` | GET, HEAD (OPTIONS for `/api/downloads/*`) | update check uses install-ID quota; others per-IP         | updates       |
| `updates.public`        | `/v1/updates/recheck`                                                                                                                                                 | POST                                       | update check quota                                        | updates       |
| `updates.admin`         | `/api/admin/*`, `/v1/admin/versions*`, `/v1/admin/min-supported*`                                                                                                     | any method                                 | admin `Authorization: Bearer` header presence, rate limit | updates       |
| `updates.webhook`       | `/api/webhook/release`, `/api/webhooks/github`                                                                                                                        | POST                                       | rate limit only (HMAC verified upstream)                  | updates       |
| `assets.download`       | `/dist/*`                                                                                                                                                             | GET, HEAD, OPTIONS                         | Cloudflare origin gate when enabled; rate limit           | assets        |
| `downloads.public`      | `/dl/*`, `/v1/downloads/resolve`                                                                                                                                      | GET, HEAD                                  | rate limit only                                           | mirrors       |
| `mirrors.agent`         | `/v1/mirror-agent/*`                                                                                                                                                  | any method                                 | rate limit only (mirror token verified upstream)          | mirrors       |
| `mirrors.admin`         | `/v1/admin/mirrors*`                                                                                                                                                  | any method                                 | admin `Authorization: Bearer` header presence, rate limit | mirrors       |
| `security.public`       | `/v1/security/feed`                                                                                                                                                   | GET, HEAD, OPTIONS                         | CORS `*`, rate limit                                      | security      |
| `security.admin`        | `/v1/admin/security/*`                                                                                                                                                | any method                                 | admin `Authorization: Bearer` header presence, rate limit | security      |
| `news.public`           | `/v1/news/*`                                                                                                                                                          | GET, HEAD, OPTIONS                         | CORS `*`, rate limit                                      | news          |
| `analytics.admin`       | `/v1/admin/analytics/*`                                                                                                                                               | any method                                 | admin `Authorization: Bearer` header presence, rate limit | analytics     |
| default / `/internal/*` | anything else                                                                                                                                                         | —                                          | 404 `not_found` envelope                                  | —             |

## Configuration

### Shared `servicekit` variables

| Variable                 | Default               | Notes                                                                                                             |
| ------------------------ | --------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `SERVICE_NAME`           | `axl-gateway`         | Falls back to `axl-gateway` when unset or empty.                                                                  |
| `SERVICE_VERSION`        | unset                 | Reported by `/healthz` and logs.                                                                                  |
| `HTTP_ADDR`              | `:8080`               | Public listener address.                                                                                          |
| `GATEWAY_HTTP_ADDR`      | unset                 | When non-empty, overrides `HTTP_ADDR`.                                                                            |
| `INTERNAL_ADDR`          | `:9090`               | Internal `/metrics` listener; explicit empty disables it.                                                         |
| `LOG_LEVEL`              | `info`                | `debug`, `info`, `warn`, `error`.                                                                                 |
| `TRUSTED_PROXY_CIDRS`    | `127.0.0.0/8,::1/128` | Peers whose `X-Forwarded-For`/`X-Real-IP` are trusted for real IP.                                                |
| `REQUEST_TIMEOUT`        | `15s`                 | Servicekit timeout value; used as the fallback general per-class timeout (global timeout middleware is disabled). |
| `MAX_BODY_BYTES`         | `1048576`             | Request body cap.                                                                                                 |
| `GATEWAY_MAX_BODY_BYTES` | unset                 | When non-empty, overrides `MAX_BODY_BYTES` (positive integer).                                                    |
| `INTERNAL_SERVICE_TOKEN` | unset                 | Service bearer token; also used as the analytics emitter `Authorization: Bearer` token.                           |

### Gateway variables

| Variable                           | Default                            | Notes                                                                                                                                                                                |
| ---------------------------------- | ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GATEWAY_UPSTREAM_ANNOUNCEMENTS`   | `http://127.0.0.1:8081`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_UPDATES`         | `http://127.0.0.1:8082`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_ASSETS`          | `http://127.0.0.1:8083`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_MIRRORS`         | `http://127.0.0.1:8084`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_SECURITY`        | `http://127.0.0.1:8085`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_NEWS`            | `http://127.0.0.1:8086`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_ANALYTICS`       | `http://127.0.0.1:8087`            | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_REQUEST_TIMEOUT`          | fallback `REQUEST_TIMEOUT` (`15s`) | General per-class request timeout for non-streaming classes; Go duration or integer seconds; must be positive. Streaming classes (`assets.download`, `downloads.public`) are exempt. |
| `GATEWAY_CLOUDFLARE_ONLY`          | `true`                             | Cloudflare-only origin gate for `assets.download` (`servicekit` embedded Cloudflare CIDRs + resolved client IP).                                                                     |
| `GATEWAY_RATE_LIMIT_DISABLED`      | `false`                            | Disables all gateway rate limiting.                                                                                                                                                  |
| `ANALYTICS_INTERNAL_URL`           | empty                              | Base URL of the analytics service (for example `http://127.0.0.1:8087`); events POST to `{url}/internal/events`. Empty disables emission.                                            |
| `GATEWAY_ANALYTICS_QUEUE_SIZE`     | `1024`                             | Bounded in-memory event queue capacity (`>= 1`).                                                                                                                                     |
| `GATEWAY_ANALYTICS_BATCH_SIZE`     | `100`                              | Maximum events per ingest request (`1..500`).                                                                                                                                        |
| `GATEWAY_ANALYTICS_FLUSH_INTERVAL` | `1s`                               | Background worker flush interval (positive duration).                                                                                                                                |
| `GATEWAY_ANALYTICS_TIMEOUT`        | `3s`                               | Per-batch HTTP POST timeout / shutdown flush timeout (positive duration).                                                                                                            |

Upstream URLs must be absolute `http`/`https` URLs with a host and no query,
fragment or userinfo. Route classes whose upstream is empty or unknown return
`503 upstream_unconfigured`. `ANALYTICS_INTERNAL_URL` follows the same URL
rules. If `ANALYTICS_INTERNAL_URL` is set while `INTERNAL_SERVICE_TOKEN` is
empty, the emitter is disabled and a warning is logged; if the URL is empty,
the emitter is disabled with no worker and no per-request overhead.

### Rate limit tuning

Each route class has an independent token-bucket limiter, and update-check
traffic (`/v1/updates/check` and `/v1/updates/recheck`) has a separate quota so
an exhausted check quota never blocks `/latest`, downloads, security, news or
announcements. Rate limit variables use the uppercase class name with `.`
replaced by `_`:

`GATEWAY_RATE_<CLASS>_RPS` and `GATEWAY_RATE_<CLASS>_BURST`, plus
`GATEWAY_RATE_CHECK_RPS` / `GATEWAY_RATE_CHECK_BURST` for update checks.
`RPS` must be a positive finite number and `BURST` an integer `>= 1`.

| Quota                  | Env prefix                          | Default RPS | Default burst | Key                                                      |
| ---------------------- | ----------------------------------- | ----------- | ------------- | -------------------------------------------------------- |
| `announcements.public` | `GATEWAY_RATE_ANNOUNCEMENTS_PUBLIC` | 20          | 60            | resolved client IP                                       |
| `announcements.admin`  | `GATEWAY_RATE_ANNOUNCEMENTS_ADMIN`  | 2           | 20            | resolved client IP                                       |
| `updates.public`       | `GATEWAY_RATE_UPDATES_PUBLIC`       | 10          | 60            | resolved client IP (NAT-friendly)                        |
| `updates.check`        | `GATEWAY_RATE_CHECK`                | 2           | 20            | `X-Axl-Install-Id` when present, else resolved client IP |
| `updates.admin`        | `GATEWAY_RATE_UPDATES_ADMIN`        | 2           | 20            | resolved client IP                                       |
| `updates.webhook`      | `GATEWAY_RATE_UPDATES_WEBHOOK`      | 1           | 10            | resolved client IP                                       |
| `assets.download`      | `GATEWAY_RATE_ASSETS_DOWNLOAD`      | 20          | 80            | resolved client IP                                       |
| `downloads.public`     | `GATEWAY_RATE_DOWNLOADS_PUBLIC`     | 10          | 60            | resolved client IP                                       |
| `mirrors.agent`        | `GATEWAY_RATE_MIRRORS_AGENT`        | 10          | 40            | resolved client IP                                       |
| `mirrors.admin`        | `GATEWAY_RATE_MIRRORS_ADMIN`        | 2           | 20            | resolved client IP                                       |
| `security.public`      | `GATEWAY_RATE_SECURITY_PUBLIC`      | 10          | 60            | resolved client IP                                       |
| `security.admin`       | `GATEWAY_RATE_SECURITY_ADMIN`       | 2           | 20            | resolved client IP                                       |
| `news.public`          | `GATEWAY_RATE_NEWS_PUBLIC`          | 10          | 60            | resolved client IP                                       |
| `analytics.admin`      | `GATEWAY_RATE_ANALYTICS_ADMIN`      | 2           | 20            | resolved client IP                                       |

The resolved client IP uses `servicekit`'s trusted-proxy-aware
`ResolveClientIP`; untrusted inbound `X-Forwarded-*` headers are ignored.

## Proxy and error semantics

- One `httputil.ReverseProxy` per configured upstream; method, escaped path and
  raw query are preserved (including unparsable query parameters), rewriting
  with `SetURL` + `SetXForwarded`.
- Hop-by-hop headers and inbound `Forwarded` / `X-Forwarded-*` headers are
  stripped by the reverse proxy; all other client headers (`X-Axl-*`, `Accept-Language`,
  `Authorization`, ...) are forwarded unchanged.
- `X-Request-ID` from the gateway context is sent upstream and written to the
  response, replacing any upstream-generated value.
- Upstream status, headers and body are passed through. Upstream redirects are
  returned untouched (never followed). Compression is not negotiated or
  transcoded (`DisableCompression: true`). Requests are never retried.
- Upstream transport defaults: dial timeout 5s, TLS handshake 10s, response
  header timeout 10s general / 30s for assets, idle conn 90s, max idle conns
  100 (32 per host), no environment HTTP proxy. Idle timeout values are
  overridable through `internal/app.ProxyConfig` for tests.
- CORS classes (`announcements.public`, `security.public`, `news.public`) add a
  single `Access-Control-Allow-Origin: *` on responses (including errors).
  `OPTIONS` with `Access-Control-Request-Method` is answered directly with
  `204`, `Access-Control-Allow-Methods: GET, HEAD, OPTIONS`,
  `Access-Control-Max-Age: 86400` and `Access-Control-Allow-Headers` echoing
  safe printable-ASCII `Access-Control-Request-Headers` or the default
  `X-Axl-*, Accept-Language, Content-Type, Authorization, If-None-Match`.
  Non-preflight `OPTIONS` and all `assets.download` `OPTIONS` are proxied.
- Errors use the shared envelope
  `{"error":{"code","message","request_id"}}` and always carry `X-Request-ID`:

| Status | Code                    | When                                                                 |
| ------ | ----------------------- | -------------------------------------------------------------------- |
| 401    | `unauthorized`          | Admin route without `Authorization: Bearer <token>`.                 |
| 403    | `cloudflare_only`       | `assets.download` request from a non-Cloudflare client when enabled. |
| 404    | `not_found`             | Unknown path, `/internal/*`.                                         |
| 405    | `method_not_allowed`    | Known path, undeclared method; `Allow` lists sorted methods.         |
| 429    | `rate_limited`          | Quota exhausted; `Retry-After` in integer seconds.                   |
| 502    | `upstream_unavailable`  | Connection failure or other upstream transport error.                |
| 503    | `upstream_unconfigured` | Upstream URL is empty/disabled or otherwise unconfigured.            |
| 504    | `upstream_timeout`      | Per-class request-context deadline or upstream transport timeout.    |

Proxy failure diagnostics are logged via `slog` with `request_id`,
`route_class`, `upstream`, method, path, a `failure` classification
(`context_deadline`, `transport_timeout`, `canceled`, `transport_error`) and
the real error; the client response never includes the upstream URL or error
details. A request-context deadline maps to `504 upstream_timeout`, while a
client cancellation maps to `502 upstream_unavailable` when a response can
still be written.

## Analytics events

When `ANALYTICS_INTERNAL_URL` and `INTERNAL_SERVICE_TOKEN` are both set, each
handled request produces one gateway access event. Event derivation never
reads or emits request bodies, query strings, `Authorization` or `Cookie`
headers; only the whitelisted fields below are included:

`occurred_at`, `service` (`gateway`), `route_class`, `outcome`, `status`,
`latency_ms`, `bytes` (actual response body bytes written, including streaming,
redirect and error bodies), `source`, `launcher_version`, `channel`,
`platform`, `arch`, `package_kind`, `priority`, `user_agent`, `client_ip`
(resolved via servicekit `RealIP`), `install_id` (raw header value),
`request_id`, `upstream`, `error_code`. Strings are truncated to the analytics
schema limits (source/version 64, channel/platform/arch 32, package_kind 64,
user_agent 512, client_ip 64, install_id/request_id 128, upstream/error_code 64).

Metadata sources (first non-empty wins):

| Field              | Sources                                                                                                  |
| ------------------ | -------------------------------------------------------------------------------------------------------- |
| `source`           | `X-Axl-Source` header, query `source`, legacy `X-Axolotl-Client` header                                  |
| `launcher_version` | `X-Axl-Version`, `X-Axl-Launcher-Version`, `X-Axolotl-Version`, query `current_version`, query `version` |
| `channel`          | `X-Axl-Channel`, `X-Axolotl-Channel`, query `channel`                                                    |
| `platform`         | `X-Axl-Platform`, `X-Axolotl-Platform`, query `platform`                                                 |
| `arch`             | `X-Axl-Arch`                                                                                             |
| `package_kind`     | `X-Axl-Package-Kind`                                                                                     |
| `priority`         | `X-Axl-Priority` (`true` or `1`)                                                                         |
| `install_id`       | `X-Axl-Install-Id` (raw, ≤128; omitted value is empty)                                                   |

`route_class` mapping:

| Gateway class / path                                                                       | Analytics `route_class`                                |
| ------------------------------------------------------------------------------------------ | ------------------------------------------------------ |
| `updates.public`: `/v1/updates/check`, `/v1/updates/recheck`, `/latest`                    | `update_check`                                         |
| `updates.public`: `/api/downloads/*`                                                       | `download_resolve`                                     |
| `updates.public`: everything else (`/api/health`, `/api/versions*`, `/v1/updates/notices`) | `other`                                                |
| `assets.download` (`/dist/*`)                                                              | `download_fetch`                                       |
| `downloads.public`: `/dl/*`                                                                | `download_fetch`                                       |
| `downloads.public`: `/v1/downloads/resolve`                                                | `download_resolve`                                     |
| `security.public` / `news.public` / `announcements.public`                                 | `security_fetch` / `news_fetch` / `announcement_fetch` |
| `announcements.admin`, `updates.admin`, `security.admin`, `analytics.admin`                | `admin`                                                |
| `updates.webhook`                                                                          | `webhook`                                              |
| `mirrors.agent`, unmatched, 404 and 405                                                    | `other`                                                |

`upstream` is the matched owning upstream name, or empty for unmatched paths
(404/405).

`outcome` rules:

| Status                                         | `outcome`      |
| ---------------------------------------------- | -------------- |
| 304                                            | `not_modified` |
| 2xx / 3xx (except 304)                         | `ok`           |
| 400, 405, 409, 416, 422, other non-special 4xx | `invalid`      |
| 401, 403, 404                                  | `rejected`     |
| 429                                            | `rate_limited` |
| 5xx                                            | `error`        |

`error_code` is the gateway error-envelope code when the gateway itself
produced the error (`not_found`, `method_not_allowed`, `unauthorized`,
`cloudflare_only`, `rate_limited`, `upstream_unavailable`, `upstream_timeout`,
`upstream_unconfigured`, ...) and empty when the response came from an upstream
or succeeded.

Emission is non-blocking: events enter a bounded channel; when full the event
is dropped immediately, the atomic dropped counter increases and a rate-limited
warning is logged. The background worker sends batches of up to
`GATEWAY_ANALYTICS_BATCH_SIZE` events (or on `GATEWAY_ANALYTICS_FLUSH_INTERVAL`)
with `POST {ANALYTICS_INTERNAL_URL}/internal/events`,
`Authorization: Bearer <INTERNAL_SERVICE_TOKEN>` and JSON
`{"events":[...]}` with at most 500 events per request. Delivery is best-effort:
non-2xx or network errors log a warning, drop the batch and increment the failed
counter without retries. `App.AnalyticsStats()` exposes `Enqueued`, `Sent`,
`Dropped` and `Failed`; `App.FlushAnalytics(ctx)` flushes deterministically and
`WithoutAnalyticsWorker()` disables the background goroutine for tests.
`App.Close()` stops the worker and flushes pending events with the configured
timeout; `cmd/gateway/main.go` calls it after `srv.Run` returns.

## Running locally

```sh
cd apps/gateway
SERVICE_NAME=axl-gateway HTTP_ADDR=:8080 go run ./cmd/gateway
```

PowerShell:

```powershell
$env:SERVICE_NAME = 'axl-gateway'
$env:HTTP_ADDR = ':8080'
go run ./cmd/gateway
```

The default upstream ports are `8081`–`8087` (announcements, updates, assets,
mirrors, security, news, analytics). Set any `GATEWAY_UPSTREAM_*` to empty to
disable that upstream locally.

## Checks

```sh
cd apps/gateway
go mod tidy
gofmt -l .
go vet ./...
go test -race -count=1 ./...
go build ./...
```

From the repository root: `pnpm exec turbo run check --filter=@axl-cloud/gateway`.
