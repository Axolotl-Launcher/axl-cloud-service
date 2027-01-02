<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# gateway

Public entry point for the Axolotl cloud ecosystem: request gatekeeper,
classifier, rate limiter and reverse proxy that routes requests to the owning
services. It contains routing, gating and proxying logic only — no domain
logic and no response caching. Admin endpoints rely on the owning upstream to
verify the bearer token/JWT; the gateway only checks that an
`Authorization: Bearer <token>` header is present. Requests for the AxoAdmin
hosts (`admin.axlmc.org`, `admin-new.axlmc.org` by default) are routed to the
`axoadmin` upstream as the `admin.ui` class without a gateway header gate or
CORS headers. AxoAdmin validates its own GitHub-backed sessions.

The gateway can also resolve every route class through a hot-reloaded routing
file (`GATEWAY_ROUTING_FILE`) that maps upstreams to named profiles (`legacy`,
`new`, `blue`, `green`, ...) for blue-green cutovers. Without the routing file
(or before it is mounted) the `GATEWAY_UPSTREAM_*` environment URLs are used.

See `docs/plans/2026-12-31-axl-cloud-service-plan.md` §6.1 and
`docs/compat/legacy-contracts.md` for legacy paths.

## Architecture

- `internal/routes` — declarative ordered route table (`{param}` segments and
  trailing `*` wildcards, optional host-scoped rules evaluated before path
  rules), producing a route class, upstream name, flags and `Allow` method
  union.
- `internal/app` — config/env loading, per-class gates, per-quota token-bucket
  rate limiters (`servicekit/ratelimit`), CORS/preflight handling,
  `httputil.ReverseProxy` entries (environment upstreams plus cached proxies
  built from the hot-reloaded routing snapshot), routing status/metrics and
  the non-blocking analytics event emitter.
- `cmd/gateway` — loads config, builds the Echo v5 `servicekit.Server` with
  `WithRouteClassResolver` (using the app's admin hosts), mounts the gateway
  wildcard handler, registers routing metrics, mounts `GET /internal/routing`
  and `GET /internal/probe` on the internal listener, runs until interrupted,
  then calls `App.Close()` to stop the routing poller and analytics worker and
  flush pending events.

`servicekit` provides request IDs (`X-Request-ID`), structured access logs
(with `route_class`), panic recovery, security headers, trusted-proxy client
IP resolution (`TRUSTED_PROXY_CIDRS`), body limit, the shared error envelope,
`/healthz`, `/readyz` and the internal `/metrics` listener. The global
servicekit timeout middleware is disabled (`WithTimeoutMiddleware(false)`):
the gateway applies request-context timeouts per route class instead.
`/healthz`, `/readyz` and `/internal/*` are never proxied; `/internal/*` paths
on the public listener hit the gateway fallback and return a `404 not_found`
envelope. The internal listener (when enabled) serves `/metrics`,
`GET /internal/routing` (routing status JSON, no auth) and
`GET /internal/probe?url=<http(s) URL>&timeout_ms=<100..10000>` (GET probe
from inside the compose network for `deploy/scripts/route.mjs` health checks;
no redirects are followed, returns `{ok,status,timeout?,error?}`).

Request flow:

1. `servicekit` middleware (request ID, real IP, access log, recover, body
   limit).
2. Route classifier on method, host and path (host rules first, e.g.
   `admin.ui` for the configured AxoAdmin hosts; 404 `not_found`; 405
   `method_not_allowed` with sorted `Allow` header; union of declared methods
   for the path).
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
7. Admin header-presence gate for admin classes (401 `unauthorized`);
   `admin.ui` has no gateway header gate and no CORS headers.
8. Upstream configured check (503 `upstream_unconfigured`; empty/unconfigured
   upstreams are never dialed). With an active routing snapshot, the class URL
   comes from the snapshot; otherwise from the environment upstream map.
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
| `admin.ui`              | any path on hosts `admin.axlmc.org`, `admin-new.axlmc.org` (or `GATEWAY_ADMIN_HOSTS`)                                                                                 | any method                                 | no gateway admin header gate, no CORS, rate limit         | axoadmin      |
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

| Variable                           | Default                               | Notes                                                                                                                                                                                |
| ---------------------------------- | ------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GATEWAY_UPSTREAM_ANNOUNCEMENTS`   | `http://127.0.0.1:8081`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_UPDATES`         | `http://127.0.0.1:8082`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_ASSETS`          | `http://127.0.0.1:8083`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_MIRRORS`         | `http://127.0.0.1:8084`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_SECURITY`        | `http://127.0.0.1:8085`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_NEWS`            | `http://127.0.0.1:8086`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_ANALYTICS`       | `http://127.0.0.1:8087`               | Base URL; explicitly empty disables the upstream.                                                                                                                                    |
| `GATEWAY_UPSTREAM_AXOADMIN`        | `http://127.0.0.1:3000`               | AxoAdmin upstream base URL for `admin.ui`; explicitly empty disables the upstream.                                                                                                   |
| `GATEWAY_ADMIN_HOSTS`              | `admin.axlmc.org,admin-new.axlmc.org` | Comma-separated host list for `admin.ui`; matched case-insensitively without port/trailing dot.                                                                                      |
| `GATEWAY_ROUTING_FILE`             | empty                                 | Optional routing JSON file path. Empty disables file routing and uses `GATEWAY_UPSTREAM_*`.                                                                                          |
| `GATEWAY_ROUTING_POLL_INTERVAL`    | `1s`                                  | Routing file poll interval (positive duration).                                                                                                                                      |
| `GATEWAY_REQUEST_TIMEOUT`          | fallback `REQUEST_TIMEOUT` (`15s`)    | General per-class request timeout for non-streaming classes; Go duration or integer seconds; must be positive. Streaming classes (`assets.download`, `downloads.public`) are exempt. |
| `GATEWAY_CLOUDFLARE_ONLY`          | `true`                                | Cloudflare-only origin gate for `assets.download` (`servicekit` embedded Cloudflare CIDRs + resolved client IP).                                                                     |
| `GATEWAY_RATE_LIMIT_DISABLED`      | `false`                               | Disables all gateway rate limiting.                                                                                                                                                  |
| `ANALYTICS_INTERNAL_URL`           | empty                                 | Base URL of the analytics service (for example `http://127.0.0.1:8087`); events POST to `{url}/internal/events`. Empty disables emission.                                            |
| `GATEWAY_ANALYTICS_QUEUE_SIZE`     | `1024`                                | Bounded in-memory event queue capacity (`>= 1`).                                                                                                                                     |
| `GATEWAY_ANALYTICS_BATCH_SIZE`     | `100`                                 | Maximum events per ingest request (`1..500`).                                                                                                                                        |
| `GATEWAY_ANALYTICS_FLUSH_INTERVAL` | `1s`                                  | Background worker flush interval (positive duration).                                                                                                                                |
| `GATEWAY_ANALYTICS_TIMEOUT`        | `3s`                                  | Per-batch HTTP POST timeout / shutdown flush timeout (positive duration).                                                                                                            |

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
| `admin.ui`             | `GATEWAY_RATE_ADMIN_UI`             | 20          | 200           | resolved client IP                                       |

The resolved client IP uses `servicekit`'s trusted-proxy-aware
`ResolveClientIP`; untrusted inbound `X-Forwarded-*` headers are ignored.

## Blue-green routing file

`GATEWAY_READ_SLOT=blue` or `green` requires `GATEWAY_ROUTING_FILE`.
It resolves canonical `new` targets for public read routes and AxoAdmin to
the matching Compose slot. Control routes and explicit operator targets retain
their configured upstreams.

When `GATEWAY_ROUTING_FILE` is set, the gateway polls the file every
`GATEWAY_ROUTING_POLL_INTERVAL` and atomically swaps a routing snapshot that
maps every route class to a named profile URL:

```json
{
  "revision": 1,
  "profiles": {
    "updates": {
      "legacy": "http://legacy-update:8082",
      "new": "http://updates:8082",
      "blue": "http://updates-blue:8082",
      "green": "http://updates-green:8082"
    },
    "assets": { "legacy": "http://legacy-update:8082", "new": "http://assets:8083" },
    "announcements": {
      "legacy": "https://admin-old.axlmc.org",
      "new": "http://announcements:8081"
    },
    "mirrors": { "new": "http://mirrors:8084" },
    "security": { "new": "http://security:8085" },
    "news": { "new": "http://news:8086" },
    "analytics": { "new": "http://analytics:8087" },
    "axoadmin": { "new": "http://axoadmin:3000" }
  },
  "classes": {
    "updates.public": "new",
    "updates.admin": "new",
    "updates.webhook": "new",
    "assets.download": "new",
    "announcements.public": "new",
    "announcements.admin": "new",
    "downloads.public": "new",
    "mirrors.agent": "new",
    "mirrors.admin": "new",
    "security.public": "new",
    "security.admin": "new",
    "news.public": "new",
    "analytics.admin": "new",
    "admin.ui": "new"
  }
}
```

Validation and semantics:

- Unknown fields and duplicate JSON keys are rejected; `revision` is an
  optional integer `>= 0` (default `0`).
- `profiles` keys must be known upstream names (`announcements`, `updates`,
  `assets`, `mirrors`, `security`, `news`, `analytics`, `axoadmin`). Profile
  names match `[a-z0-9][a-z0-9_-]{0,31}`. URLs must be absolute `http`/`https`
  URLs with a host and no userinfo, query or fragment.
- `classes` keys must be known route classes; values must be profiles defined
  for that class's upstream. Omitted classes default to profile `new`, which
  must exist for their upstream.
- If the file is missing at startup, a warning is logged, the environment
  `GATEWAY_UPSTREAM_*` upstreams serve traffic and polling continues so a file
  mounted later activates routing. An existing file that is invalid at startup
  fails startup with a clear error.
- Hot reload compares file content hashes. On a valid change, new proxies are
  built/reused per unique URL (`assets.download` and `downloads.public` use the
  asset response-header timeout, other classes the general timeout), the
  snapshot is swapped under an RWMutex (in-flight requests keep the previous
  proxy), idle connections of removed proxies are closed, and old/new revision
  are logged. On an invalid change or unreadable file, the last good snapshot
  stays active, an error is logged and the failure counter increments; unchanged
  invalid content does not re-trigger reloads.
- Proxies are cached per `(URL, transport class)`; all per-class gates, rate
  limiters, CORS/admin gates, timeouts, error classification (502/504),
  `X-Request-ID` propagation and analytics events are unchanged. Analytics
  `upstream` remains the upstream name (for example `axoadmin`).
- A class that resolves to no configured URL returns the existing
  `503 upstream_unconfigured` envelope.

Status and metrics:

- `GET /internal/routing` on the internal listener (no auth; not mounted on the
  public listener) returns:

  ```json
  {
    "enabled": true,
    "source": "/etc/axl-cloud/routing.json",
    "revision": 4,
    "loaded_at": "2027-01-01T12:00:00Z",
    "last_error": "",
    "classes": {
      "updates.public": { "upstream": "updates", "profile": "new", "url": "http://updates:8082" }
    }
  }
  ```

  When routing is disabled, or the file has not loaded yet, `classes` reports
  the environment upstream fallback with an empty `profile`.

- Prometheus metrics (registered on the servicekit metrics registry):
  `gateway_routing_revision` (gauge, current loaded revision; `0` when no
  snapshot is loaded) and `gateway_routing_reloads_total{result="success|error"}`
  (counter of accepted/rejected load attempts).
- `App.RoutingStatus()` returns the same status struct for embedding/tests.
- `deploy/scripts/route.mjs` manages the file (`init`, `status`, `verify`,
  `set`, `set-slot`, `list`), atomically rewrites it with `revision + 1`,
  records history in `routing-history.jsonl`, health-checks targets and waits
  for the gateway `/internal/routing` revision to catch up. See
  `deploy/routing/routing.example.json`.

## Proxy and error semantics

- Without a routing snapshot, one `httputil.ReverseProxy` per configured
  upstream; with a routing snapshot, one cached proxy per unique
  `(URL, transport class)` pair. Method, escaped path and raw query are
  preserved (including unparsable query parameters), rewriting with `SetURL` +
  `SetXForwarded`.
- Hop-by-hop headers and inbound `Forwarded` / `X-Forwarded-*` headers are
  stripped by the reverse proxy; all other client headers (`X-Axl-*`, `Accept-Language`,
  `Authorization`, ...) are forwarded unchanged.
- For `admin.ui`, the gateway uses the matched request host for both `Host`
  and `X-Forwarded-Host` so AxoAdmin can check the browser's `Origin`. When
  the direct peer belongs to `TRUSTED_PROXY_CIDRS`, a single
  `X-Forwarded-Proto: https` preserves HTTPS across the internal HTTP hop.
  Otherwise the gateway uses its own connection scheme. The TLS terminator
  must preserve the public host and overwrite any client-supplied scheme.
- `X-Request-ID` from the gateway context is sent upstream and written to the
  response, replacing any upstream-generated value.
- Upstream status, headers and body are passed through. Upstream redirects are
  returned untouched (never followed). Compression is not negotiated or
  transcoded (`DisableCompression: true`). Requests are never retried.
- Upstream transport defaults: dial timeout 5s, TLS handshake 10s, response
  header timeout 10s general / 30s for assets (`assets.download` and
  `downloads.public` in routing snapshots), idle conn 90s, max idle conns 100
  (32 per host), no environment HTTP proxy. Timeout values are overridable
  through `internal/app.ProxyConfig` for tests.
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

| Gateway class / path                                                                                     | Analytics `route_class`                                |
| -------------------------------------------------------------------------------------------------------- | ------------------------------------------------------ |
| `updates.public`: `/v1/updates/check`, `/v1/updates/recheck`, `/latest`                                  | `update_check`                                         |
| `updates.public`: `/api/downloads/*`                                                                     | `download_resolve`                                     |
| `updates.public`: everything else (`/api/health`, `/api/versions*`, `/v1/updates/notices`)               | `other`                                                |
| `assets.download` (`/dist/*`)                                                                            | `download_fetch`                                       |
| `downloads.public`: `/dl/*`                                                                              | `download_fetch`                                       |
| `downloads.public`: `/v1/downloads/resolve`                                                              | `download_resolve`                                     |
| `security.public` / `news.public` / `announcements.public`                                               | `security_fetch` / `news_fetch` / `announcement_fetch` |
| `announcements.admin`, `updates.admin`, `mirrors.admin`, `security.admin`, `analytics.admin`, `admin.ui` | `admin`                                                |
| `updates.webhook`                                                                                        | `webhook`                                              |
| `mirrors.agent`, unmatched, 404 and 405                                                                  | `other`                                                |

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
mirrors, security, news, analytics) and `3000` for `axoadmin`. Set any
`GATEWAY_UPSTREAM_*` to empty to disable that upstream locally. Set
`GATEWAY_ROUTING_FILE=deploy/routing/routing.json` (created from
`deploy/routing/routing.example.json` with `node deploy/scripts/route.mjs init`)
to exercise file-based blue-green routing locally.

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
