<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# axl-analytics

Central analytics service for Axolotl Cloud. It ingests privacy-minimized
access events from other services over an internal batch endpoint, maintains
long-lived daily rollups, counts distinct egress IPs per day with a rotating
HMAC salt, enforces raw-event retention and serves administrator reports plus
an audited raw-detail endpoint.

Built on Go 1.27, Echo v5 and `packages/go/servicekit`. Storage is an in-memory
`MemoryStore` (tests/development) or PostgreSQL via `pgx` with goose migrations
in schema `analytics`.

## Configuration

The service reads `servicekit` variables plus its own:

| Variable                                 | Default             | Notes                                                                                                                                                                                                                                                                                                                                     |
| ---------------------------------------- | ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SERVICE_NAME`                           | `axl-analytics`     | Service name in logs, health and metrics.                                                                                                                                                                                                                                                                                                 |
| `SERVICE_VERSION`                        | empty               | Deployed build version.                                                                                                                                                                                                                                                                                                                   |
| `LOG_LEVEL`                              | `info`              | `debug`, `info`, `warn` or `error`.                                                                                                                                                                                                                                                                                                       |
| `ANALYTICS_HTTP_ADDR` / `HTTP_ADDR`      | `:8087`             | Public listener. `ANALYTICS_HTTP_ADDR` wins when both are set.                                                                                                                                                                                                                                                                            |
| `INTERNAL_ADDR`                          | `:9097`             | Internal listener serving `/metrics`; empty disables it.                                                                                                                                                                                                                                                                                  |
| `DATABASE_URL`                           | empty               | PostgreSQL DSN. Empty uses the in-memory store (with a warning) and data is not persisted.                                                                                                                                                                                                                                                |
| `INTERNAL_SERVICE_TOKEN`                 | empty               | Protects `POST /internal/events` (`X-Service-Token` or `Authorization: Bearer`). Empty → 503 `service_auth_unconfigured`.                                                                                                                                                                                                                 |
| `ADMIN_TOKEN`                            | empty               | Static break-glass token protecting aggregate report APIs (`Authorization: Bearer`). Empty and OIDC disabled → 503 `admin_auth_unconfigured`.                                                                                                                                                                                             |
| `OIDC_*`                                 | empty               | Optional OIDC access-token authorization (`OIDC_ISSUER`, `OIDC_AUDIENCE`, `OIDC_JWKS_URL`, `OIDC_ROLE_CLAIM`, `OIDC_ROLE_MAP`, `OIDC_DEFAULT_ROLES`). Aggregate reports require role `analytics`; raw detail requires `analytics.raw` (or `admin`). Static `ADMIN_TOKEN` never grants raw access. See `packages/go/servicekit/README.md`. |
| `ANALYTICS_RAW_TOKEN`                    | empty               | Dedicated static token for `GET /v1/admin/analytics/requests`. When both this and OIDC are unset → 403 `raw_access_disabled`. Must not be the admin token (presenting the admin token is denied with 403 `raw_access_denied`).                                                                                                            |
| `ANALYTICS_IP_HASH_SECRET`               | empty               | Master secret for daily IP/install hashes. Empty → a random 32-byte secret is generated per process (with a warning); hashes will not be stable across restarts.                                                                                                                                                                          |
| `ANALYTICS_RAW_RETENTION_DAYS`           | `14`                | Raw event retention in days (`>= 1`).                                                                                                                                                                                                                                                                                                     |
| `ANALYTICS_RETENTION_INTERVAL`           | `1h`                | Retention worker tick interval (positive duration).                                                                                                                                                                                                                                                                                       |
| `ANALYTICS_MAX_EVENT_AGE_DAYS`           | `7`                 | Events older than this many 24h periods are rejected (`>= 1`).                                                                                                                                                                                                                                                                            |
| `TRUSTED_PROXY_CIDRS`, `REQUEST_TIMEOUT` | servicekit defaults | Standard servicekit settings.                                                                                                                                                                                                                                                                                                             |
| `MAX_BODY_BYTES`                         | `2097152` (2 MiB)   | Raised above the servicekit 1 MiB default so 500 maximum-length events fit in one batch.                                                                                                                                                                                                                                                  |

Invalid numeric/duration values, bad listen addresses, invalid log levels and
invalid service names fail startup. Secret values are never logged.

## Event ingestion

`POST /internal/events` requires the service token. Request body:

```json
{
  "events": [
    { "occurred_at": "2027-01-05T10:00:00Z", "route_class": "update_check", "outcome": "ok" }
  ]
}
```

- A batch may contain at most **500** events. Malformed JSON, a missing/null
  or non-array `events` field, or more than 500 events returns `400` with the
  shared error envelope (`invalid_request`).
- Unknown top-level and per-event fields are ignored. Unknown fields never
  reach storage.
- Per-event validation failures do not fail the batch: they are counted and
  returned in `202 {"accepted": N, "rejected": M}`. An empty array returns
  `202` with zeros.
- `occurred_at` (RFC3339, required) and `route_class` (required) are the only
  mandatory fields. `outcome` defaults to `ok`.

### Event fields

The JSON Schema lives at [`docs/events.schema.json`](docs/events.schema.json).

| Field                   | Limits / values       | Handling                                                                                                                                                                                           |
| ----------------------- | --------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `occurred_at`           | RFC3339               | Normalized to UTC, microsecond precision. Rejected if older than `ANALYTICS_MAX_EVENT_AGE_DAYS * 24h` or more than **24h** in the future (i.e. up to +1 day future skew is accepted).              |
| `service`               | ≤ 64                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `route_class`           | ≤ 64; known classes   | Required. Must be one of `update_check`, `download_resolve`, `download_fetch`, `security_fetch`, `announcement_fetch`, `news_fetch`, `admin`, `webhook`, `other`; anything else rejects the event. |
| `outcome`               | enum                  | `ok`, `not_modified`, `invalid`, `rejected`, `rate_limited`, `error`; default/empty → `ok`; unknown rejects the event.                                                                             |
| `status`                | integer 100..599      | Optional; out of range rejects the event.                                                                                                                                                          |
| `latency_ms`            | number ≥ 0            | Optional; negative/non-finite rejects the event.                                                                                                                                                   |
| `bytes`                 | integer ≥ 0           | Optional, default 0; negative rejects the event.                                                                                                                                                   |
| `source`                | ≤ 64                  | Optional; trimmed, truncated. Allowlist for consistency checks: `auto`, `manual`, `website`, `mirror`, `cli`, `browser`, `tool`, `unknown`, `healthcheck`.                                         |
| `launcher_version`      | ≤ 64                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `channel`               | ≤ 32                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `platform`              | ≤ 32                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `arch`                  | ≤ 32                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `package_kind`          | ≤ 64                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `priority`              | bool                  | Optional, default false. Stored on raw rows only (not a rollup key).                                                                                                                               |
| `user_agent`            | ≤ 512                 | Optional raw value, stored restricted. Truncated, not trimmed.                                                                                                                                     |
| `client_ip`             | ≤ 64                  | Optional raw value, stored restricted. Trimmed, canonicalized when it parses as an IP (`net.ParseIP(...).String()`), truncated; invalid non-empty strings are kept trimmed and hashed.             |
| `install_id`            | ≤ 128                 | Optional. Trimmed, truncated, then **immediately HMAC-hashed**; the raw value is never stored or returned.                                                                                         |
| `request_id`            | ≤ 128                 | Optional; trimmed, truncated.                                                                                                                                                                      |
| `upstream`              | ≤ 64                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `error_code`            | ≤ 64                  | Optional; trimmed, truncated.                                                                                                                                                                      |
| `inconsistency_reasons` | array ≤ 10, each ≤ 64 | Optional client hints, trimmed, truncated, empty strings dropped, deduplicated and merged with automatic reasons.                                                                                  |

Overlong strings are truncated by Unicode code points after trimming where
noted. Wrong JSON types (for example `"status": "200"`), negative numbers,
out-of-range status and invalid enums reject the event. JSON `null` for an
optional field is treated as omitted.

### Privacy derivations

Let `day` be the UTC calendar date (`YYYY-MM-DD`) of the event's
`occurred_at`. With master secret `S`:

```text
ip_key(day)       = HMAC-SHA256(key = S, msg = "ip:" + day)
ip_hash_daily     = hex(HMAC-SHA256(key = ip_key(day), msg = normalized_client_ip))
install_key(day)  = HMAC-SHA256(key = S, msg = "install:" + day)
install_id_hash   = hex(HMAC-SHA256(key = install_key(day), msg = truncated_install_id))
```

The `ip:` / `install:` labels domain-separate the two hash families. Empty
`client_ip` or `install_id` yields an empty hash (stored as `NULL` in
PostgreSQL) and no daily egress row. Because the key rotates with the UTC day
of `occurred_at`, hashes are stable within a UTC day, differ across days, and
cannot be correlated across days. Changing the secret re-keys every hash.

### User-agent classes

`user_agent_class` is derived from the lowercased, trimmed (truncated) raw
user agent; first match wins:

1. `launcher` — contains `axolotl` or `sundial`
2. `curl` — contains `curl/`
3. `wget` — contains `wget/`
4. `axios` — contains `axios/`
5. `okhttp` — contains `okhttp`
6. `python-requests` — contains `python-requests` or `python-urllib`
7. `go-http-client` — contains `go-http-client`
8. `java` — contains `java/` or `apache-httpclient`
9. `browser` — contains `mozilla/`
10. `unknown` — empty or anything else

### Inconsistency heuristics

Automatic reasons are computed in this order, then merged with the provided
`inconsistency_reasons` (automatic first, deduplicated, total capped at 10).
`inconsistent` is true when the merged list is non-empty.

| Reason                     | Rule                                                                                                                                                                                                                                                                                                                                                                                                   |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `platform_ua_mismatch`     | Declared `platform` maps to a known OS family (`windows`: windows/win/win32/win64/win-_; `linux`: linux_; `macos`: mac/macos/osx/darwin; `android`: android*; `ios`) and the user agent clearly names a _different_ OS (`windows`, `android`, `ios` via iphone/ipad, `macos` via mac os x/macintosh/macos, `linux`). Unknown declared platforms or user agents without OS keywords never trigger this. |
| `missing_check_fields`     | `route_class == update_check` and any of `launcher_version`, `channel`, `platform`, `arch`, `package_kind` is empty.                                                                                                                                                                                                                                                                                   |
| `unknown_source`           | `source` is non-empty and not in the source allowlist (case-insensitive).                                                                                                                                                                                                                                                                                                                              |
| `invalid_launcher_version` | `launcher_version` is non-empty and does not match semver-like `^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`.                                                                                                                                                                                                                                                                           |

## Storage and rollups

Migration `internal/store/migrations/00001_init.sql` creates schema
`analytics` and its tables. `MemoryStore` implements identical semantics with
an injectable clock (used for `ingested_at` and raw audit timestamps).

- **`events`** — raw retained events: all event fields plus `client_ip`,
  `user_agent`, `user_agent_class`, `ip_hash_daily`, `install_id_hash`
  (nullable), `inconsistent`, `inconsistency_reasons jsonb`, `request_id`,
  `upstream`, `error_code`, `ingested_at`. Indexes on `(occurred_at DESC, id DESC)`,
  `(route_class)` and `(occurred_at, route_class)`. No raw `install_id`.
- **`daily_rollups`** — long-lived aggregate keyed by
  `(day, service, route_class, outcome, source, launcher_version, channel, platform, arch, package_kind, user_agent_class)`.
  Ingest upserts increment `requests` (1), `failures` (1 when outcome is not
  `ok`/`not_modified`), `bytes`, `inconsistent_requests` (1 when inconsistent),
  `latency_sum_ms` (per-event `round(latency_ms)`) and `latency_count`.
- **`daily_failure_rollups`** — keyed by `(day, route_class, error_code)`;
  upserted for failure outcomes with code `error_code`, falling back to the
  outcome string, then `"unknown"`.
- **`daily_egress_ips`** — keyed by `(day, route_class, ip_hash)`; inserted
  with `ON CONFLICT DO NOTHING` for events with a non-empty IP hash. Distinct
  IPs per day are `COUNT(DISTINCT ip_hash)` over the day (the same daily hash
  repeats across route classes for one IP, so distinct-over-all-rows is
  correct).
- **`traffic_5m`** — one request counter per five-minute UTC interval and
  daily IP hash across all routes. The empty hash counts requests with no IP.
  Migration `00002_traffic_5m.sql` backfills the window from available raw
  events. Previously deleted events cannot be reconstructed from daily data.
- **`raw_access_log`** — append-only audit rows `(id, actor, request_id,
  query_params jsonb, occurred_at)` recorded for every successful raw detail
  query.

All ingests for a batch are applied atomically (MemoryStore lock; PostgreSQL
transaction with a pgx batch).

### Retention

`internal/retention.Worker` runs immediately on start and then every
`ANALYTICS_RETENTION_INTERVAL`. `RunRetention(ctx)` is exported for tests and
computes cutoffs from the worker clock:

- Raw `events` with `occurred_at` **strictly before** `now - ANALYTICS_RAW_RETENTION_DAYS * 24h`
  are deleted. Events exactly at the cutoff are kept. Once deleted, they no
  longer contribute to latency percentiles or raw detail queries.
- `raw_access_log` rows with `occurred_at` strictly before `now - 90d` are
  deleted (audit retention is fixed at 90 days).
- `traffic_5m` rows expire independently of raw retention. The worker deletes
  intervals starting before the last five-minute boundary minus 14 days.
- `daily_rollups`, `daily_failure_rollups` and `daily_egress_ips` are kept
  forever. Rollups are only incremented from ingested events; pruning raw rows
  never changes them.

## Report API

All report routes return `Cache-Control: no-store`, the shared
`X-Request-ID` header and the shared error envelope
`{"error":{"code","message","request_id"}}`.

Aggregate endpoints (`overview`, `breakdown`, `failures`, `active`, `traffic`) require
role `analytics` via `servicekit.RequireRoles("analytics")`: a valid OIDC
access token with role `analytics` (or `admin`) is accepted, and the static
`ADMIN_TOKEN` remains a full-admin break-glass fallback. When neither
`ADMIN_TOKEN` nor OIDC is configured → 503 `admin_auth_unconfigured`;
missing/invalid credentials → 401 `unauthorized`; valid tokens lacking the role
→ 403 `forbidden`. Malformed parameters return `400 invalid_query`.

Audit operators prefer `servicekit.Operator(c)` (OIDC `email`, fallback `sub`)
when present; otherwise `X-Axl-Operator` (default `admin`, max 128 characters)
names the actor recorded for raw access audits. For Cloudflare Access set
`OIDC_ISSUER=https://<team>.cloudflareaccess.com`,
`OIDC_AUDIENCE=<Access app AUD tag>`,
`OIDC_JWKS_URL=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`, and
map groups with `OIDC_ROLE_MAP` (for example
`{"Analytics Team":["analytics"],"Analytics Raw":["analytics.raw"]}`) or grant
`OIDC_DEFAULT_ROLES` when the Access app restricts membership.

### Reporting window

The `traffic` endpoint has its own fixed window and takes no parameters.
For the other reports,
`from` and `to` accept either RFC3339 timestamps or `YYYY-MM-DD` dates and are
converted to UTC days. Reports cover the **inclusive** UTC day range
`[fromDay, toDay]`:

- Both bounds optional: the default is the last 7 UTC days including today
  (`fromDay = today - 6d`, `toDay = today`). If only `to` is given, `from`
  defaults to 6 days earlier; if only `from` is given, `to` defaults to today.
- `to` before `from` (timestamp or resulting day) → 400.
- The inclusive span may not exceed **366 days** → 400.
- Overview responses echo `from = fromDay 00:00:00Z` and `to = (toDay + 1) 00:00:00Z`
  (exclusive end), matching the contract's half-open timestamp wording while
  aggregating whole UTC days.
- Raw event queries (latency percentiles and raw detail) use the full window
  `occurred_at >= fromDay 00:00:00Z AND occurred_at < (toDay + 1) 00:00:00Z`.

`route_class` filters are optional and limited to 64 characters; no enum is
enforced on filters.

### `GET /v1/admin/analytics/overview`

Aggregates `daily_rollups` per `route_class` (sorted ascending by class):
`requests`, `failures`, `failure_rate` (`failures/requests`, else 0), `bytes`
and the `inconsistent_requests` count folded into `checks`. `p50_ms` and
`p95_ms` are computed from **retained raw** `events` with non-null `latency_ms`
in the window using linear interpolation (`percentile_cont` definition); they
are omitted when no raw samples exist (for example after raw retention
deletes them).

`checks` is present when no `route_class` filter is given or the filter is
`update_check`, and contains:

- `total`: update-check `requests` in the window;
- `inconsistent_requests`: update-check `inconsistent_requests`;
- `distinct_egress_ips_daily_avg`: sum over days in the window **that have at
  least one update-check egress IP row** of `COUNT(DISTINCT ip_hash)` divided
  by the number of those days (0 when there are no such days). This is an
  egress-point estimate with a daily rotating salt, not a user count.

### `GET /v1/admin/analytics/breakdown`

Requires `dimension` one of `client_version` (`launcher_version`), `channel`,
`platform`, `arch`, `package_kind`, `source`, `user_agent_class`. Aggregates
rollup requests per dimension value (empty strings are reported as `""`),
sorted by `requests` descending then `value` ascending. `share` is
`requests / total` (0 when total is 0). At most the top 50 values are returned;
the remaining values are merged into an `other` item (if an `other` value is
already in the top 50, counts are merged into it and the list is re-sorted).

### `GET /v1/admin/analytics/failures`

Returns `items: [{route_class, code, count}]` from `daily_failure_rollups`
summed over the window, sorted by `count` descending, then `route_class`,
then `code` ascending.

### `GET /v1/admin/analytics/active`

Returns one `days` entry for every UTC day in the inclusive window, ascending:
`{date, distinct_egress_ips, check_requests, download_requests, security_requests}`.
`distinct_egress_ips` is the count of distinct `ip_hash` values in
`daily_egress_ips` for that day across all route classes. Requests are
`update_check`, `download_resolve + download_fetch`, and `security_fetch`
respectively. Days without data report zeros. `notes` explains that egress IP
counts estimate network egress points, not users.

### `GET /v1/admin/analytics/traffic`

Returns 4,032 `points` in ascending order for the last 14 days of completed
five-minute intervals, including zeros for intervals with no events. Each
point has a UTC `start` (inclusive), `distinct_egress_ips` and `requests`.
An IP counts once within each interval regardless of route. Repeated requests
and requests with no IP all count towards `requests`. Summing interval IP
counts does not yield daily unique IPs. Daily reports use their own IP sets.

### `GET /v1/admin/analytics/requests` (raw detail, additive)

Not part of `analytics.v1.yaml`; protected by the dedicated raw token or OIDC
role `analytics.raw` (role `admin` also passes):

- `ANALYTICS_RAW_TOKEN` unset and OIDC disabled → 403 `raw_access_disabled`
  (checked before credentials).
- Missing/invalid bearer or non-raw token → 401 `unauthorized` with
  `WWW-Authenticate: Bearer realm="analytics raw"`.
- Presenting the static `ADMIN_TOKEN` → 403 `raw_access_denied`. The static
  admin token never grants raw access; if both static tokens are configured
  identically the admin check wins, so raw access stays disabled.
- A valid OIDC token with `analytics.raw` (or `admin`) is accepted even when
  `ANALYTICS_RAW_TOKEN` is unset; a valid OIDC token without that role → 403
  `forbidden`.

Parameters: `from`, `to` (same UTC-day window rules), optional `route_class`,
`limit` 1..200 (default 50), and opaque `cursor`. Invalid parameters → 400
`invalid_query`; invalid `X-Axl-Operator` → 400 `invalid_operator`.

Returns retained raw events ordered by `occurred_at DESC, id DESC`:
`{items, next_cursor, notes}`. Each item includes `id`, `occurred_at`,
`ingested_at`, `service`, `route_class`, `outcome`, `status`, `latency_ms`,
`bytes`, `source`, `launcher_version`, `channel`, `platform`, `arch`,
`package_kind`, `priority`, `user_agent`, `client_ip`, `user_agent_class`,
`ip_hash_daily`, `install_id_hash`, `inconsistent`, `inconsistency_reasons`,
`request_id`, `upstream` and `error_code`. Raw `install_id` is never present.
`next_cursor` encodes the last returned `(occurred_at, id)` and is `null` on
the final page.

Every successful query writes one `raw_access_log` row with the actor
(`servicekit.Operator(c)` from OIDC when present, otherwise `X-Axl-Operator`
or `admin`), `X-Request-ID`, the raw query parameters
(`from`, `to`, `route_class`, `limit`, `cursor` when present) and the store
timestamp. Rejected (400/401/403) queries write no audit row. Rows deleted by
raw retention are no longer visible.

## Service endpoints

`servicekit` provides `GET /healthz`, `GET /readyz` (checks `store.Ping`) and
`GET /metrics` on the internal listener (`INTERNAL_ADDR`).

## Privacy notes

- Raw detail access requires a separate token from aggregate reports, is
  restricted to retained rows (`ANALYTICS_RAW_RETENTION_DAYS`) and is audited.
- Raw `client_ip` and `user_agent` are stored only on raw rows; aggregates
  only keep the derived `user_agent_class` and daily hashes.
- Raw `install_id` is hashed immediately and never persisted or returned.
- Daily distinct IP counts use a per-UTC-day rotating HMAC salt; counts from
  different days cannot be joined, and **distinct egress IPs are not users**
  (NAT, campuses, proxies and mirrored downloads collapse or split naturally).
- The event contract captures no URLs, query strings, request bodies, cookies
  or credentials; unknown fields are dropped.
- An empty `ANALYTICS_IP_HASH_SECRET` produces an ephemeral per-process secret
  and a warning; configure a stable secret to preserve daily counts across
  restarts.

## Running and testing

```powershell
cd apps/analytics
$env:GOWORK='off'
go mod tidy
go vet ./...
go test -race -count=1 ./...
go build ./...
```

Run locally (memory store):

```powershell
$env:ADMIN_TOKEN='...'; $env:INTERNAL_SERVICE_TOKEN='...'; $env:ANALYTICS_RAW_TOKEN='...'
$env:ANALYTICS_IP_HASH_SECRET='...'
go run ./cmd/analytics
```

With PostgreSQL, apply migrations automatically at startup or explicitly with
`go run ./cmd/analytics migrate`. PostgreSQL integration tests skip unless
`TEST_DATABASE_URL` is set:

```powershell
$env:TEST_DATABASE_URL='postgres://axl:axl@127.0.0.1:5432/axl_cloud?sslmode=disable'
go test -race -count=1 ./internal/store
```

Repository gate: `pnpm exec turbo run check --filter=@axl-cloud/analytics`.

## Deviations and follow-ups

- Deviations from `analytics.v1.yaml`: `from`/`to` are optional (default last
  7 UTC days) and accept `YYYY-MM-DD` in addition to RFC3339; `checks` is a
  summary object rather than a list and its egress average uses days with
  update-check egress data as the denominator; raw detail is an additive
  endpoint outside the published spec.
- Aggregate reports require the OIDC role `analytics` (or `admin`) with the
  static `ADMIN_TOKEN` break-glass fallback; raw detail requires OIDC role
  `analytics.raw` (or `admin`) or the separate `ANALYTICS_RAW_TOKEN`. The
  static admin token is intentionally not accepted for raw access.
- Emitters in gateway/services (async batching via servicekit) and
  route-class rate limiting remain to be implemented in those services.
- Latency percentiles scan raw events for the window; a very large retained
  window may warrant a pre-aggregated latency histogram or approximate
  sketch. Breakdown counts are exact because they come from rollups.
- `raw_access_log` retention is fixed at 90 days and is not exported to a
  separate audit sink yet.
