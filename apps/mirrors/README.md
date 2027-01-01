<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Mirrors service

The mirrors service owns the Axolotl Cloud mirror registry (managed agents and
static mirrors), mirror health/last-seen tracking, per-artifact mirror
availability, purge tracking for revoked artifacts, public download source
resolution (`/v1/downloads/resolve` and `/dl/{artifact_id}`) and the mirror
agent protocol (`/v1/mirror-agent/*`). It reads artifact metadata from the
updates service internal API and **never serves artifact bytes itself**.

Built on Go 1.27, Echo v5 and `packages/go/servicekit`.

## Layout

```text
cmd/mirrors/            service entrypoint (`mirrors` and `mirrors migrate`)
internal/config/        environment configuration and validation
internal/catalog/       cached HTTP client for updates' internal artifact API
internal/geo/           longest-prefix CIDR geo hint rule table
internal/domain/        mirror, artifact state, audit and validation helpers
internal/store/         Store interface, MemoryStore, PostgresStore, goose migrations
internal/api/           public resolution, mirror agent protocol, admin API
```

## Configuration

All configuration comes from environment variables. Secrets are never logged.

| Variable                      | Default                 | Notes                                                                                                                                                                                                                                           |
| ----------------------------- | ----------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SERVICE_NAME`                | `axl-mirrors`           | Service name in logs, health and metrics.                                                                                                                                                                                                       |
| `SERVICE_VERSION`             | _(empty)_               | Build version; also used in the catalog client `User-Agent`.                                                                                                                                                                                    |
| `LOG_LEVEL`                   | `info`                  | `debug`, `info`, `warn` or `error`.                                                                                                                                                                                                             |
| `MIRRORS_HTTP_ADDR`           | `:8084`                 | Public listener address. Takes precedence over `HTTP_ADDR`.                                                                                                                                                                                     |
| `HTTP_ADDR`                   | `:8084`                 | Fallback public listener address.                                                                                                                                                                                                               |
| `INTERNAL_ADDR`               | `:9094`                 | Internal `/metrics` listener. Explicitly setting it to empty disables the listener.                                                                                                                                                             |
| `DATABASE_URL`                | _(empty)_               | PostgreSQL DSN. Empty uses the in-memory store and logs a warning (data is not persisted).                                                                                                                                                      |
| `ADMIN_TOKEN`                 | _(empty)_               | Static break-glass admin bearer token. Unset and OIDC disabled makes the admin API return 503 `admin_auth_unconfigured`.                                                                                                                        |
| `OIDC_*`                      | _(empty)_               | Optional OIDC access-token authorization (`OIDC_ISSUER`, `OIDC_AUDIENCE`, `OIDC_JWKS_URL`, `OIDC_ROLE_CLAIM`, `OIDC_ROLE_MAP`, `OIDC_DEFAULT_ROLES`); admin routes require role `mirrors` (or `admin`). See `packages/go/servicekit/README.md`. |
| `UPDATES_INTERNAL_URL`        | `http://127.0.0.1:8082` | Base URL of the updates service internal API. Must be an absolute http(s) URL without query or fragment.                                                                                                                                        |
| `INTERNAL_SERVICE_TOKEN`      | _(empty)_               | Sent as `Authorization: Bearer <token>` to the updates internal artifact API.                                                                                                                                                                   |
| `MIRROR_HEARTBEAT_TTL`        | `10m`                   | A mirror is healthy while its last heartbeat/manifest contact is within this TTL. Must be positive.                                                                                                                                             |
| `UPDATES_CACHE_TTL`           | `30s`                   | TTL of the cached `/internal/artifacts` snapshot. Must be positive.                                                                                                                                                                             |
| `MIRRORS_DEFAULT_REGION`      | _(empty)_               | Optional two-letter ISO country code used when neither a CIDR rule nor `CF-IPCountry` yields a region.                                                                                                                                          |
| `MIRRORS_CLIENT_GEO_RULES`    | _(empty)_               | Optional JSON array of `{cidr, region?, asn?, isp?}` geo rules. Validated at startup; invalid CIDR fails.                                                                                                                                       |
| `MIRROR_MANIFEST_SIGNING_KEY` | _(empty)_               | Base64 (standard or URL-safe) Ed25519 32-byte seed or 64-byte private key used to sign agent manifests.                                                                                                                                         |
| `MIRROR_MANIFEST_KEY_ID`      | `mirrors-v1`            | Key identifier embedded in signed manifests. Defaults to `ephemeral-dev` when the key is generated.                                                                                                                                             |
| `TRUSTED_PROXY_CIDRS`         | `127.0.0.0/8,::1/128`   | servicekit client IP resolution and trust boundary for the `CF-IPCountry` hint.                                                                                                                                                                 |
| `REQUEST_TIMEOUT`             | `15s`                   | servicekit request timeout.                                                                                                                                                                                                                     |
| `MAX_BODY_BYTES`              | `1048576`               | servicekit request body limit.                                                                                                                                                                                                                  |

When `MIRROR_MANIFEST_SIGNING_KEY` is unset the service generates an ephemeral
Ed25519 key at startup and logs a warning. Agents cannot verify persistent
manifests across restarts until a real key is configured.

`MIRRORS_CLIENT_GEO_RULES` example:

```json
[
  { "cidr": "10.20.30.0/24", "region": "CN", "asn": 4134, "isp": "Chinanet" },
  { "cidr": "10.0.0.0/8", "region": "US", "asn": 701 }
]
```

Each rule requires a valid CIDR and at least one of `region`, `asn` or `isp`.
Unknown JSON fields are rejected. Matching uses longest-prefix first; equal
prefix lengths keep configuration order.

`mirrors migrate` applies the embedded goose migrations to `DATABASE_URL`.

## Architecture

### Catalog client (`internal/catalog`)

The updates service is the source of truth for artifact metadata. The client
calls:

- `GET {UPDATES_INTERNAL_URL}/internal/artifacts` with the service bearer
  token, decoding `{artifacts:[...]}`.
- `GET {UPDATES_INTERNAL_URL}/internal/artifacts/{id}` decoding
  `{artifact:{...}}`; an upstream `404` yields `ErrArtifactNotFound`.

Behavior:

- Successful list responses are cached for `UPDATES_CACHE_TTL`.
- Concurrent list/get refreshes for the same key are coalesced (single-flight)
  and each upstream request has a 2 second timeout independent of one caller
  disconnecting.
- A fresh cached list answers `GetArtifact` lookups without an upstream call.
- On upstream failure (`5xx`, transport error, timeout, malformed body or
  `401/403`), the last snapshot or single-artifact entry is reused while it is
  within the 5 minute stale grace window (`catalog.DefaultStaleGrace`).
- Otherwise callers receive `catalog.ErrUnavailable`; resolve, `/dl` and the
  agent manifest translate that into `503 artifact_catalog_unavailable`
  (`Retry-After: 30`). The heartbeat endpoint stays available during a catalog
  outage and simply omits `desired_revision`.

The client is isolated behind the `catalog.Catalog` interface so tests use a
fake and production uses `HTTPClient`.

### Registry and health (`internal/store`)

- `MemoryStore` is used for tests and when `DATABASE_URL` is empty.
- `PostgresStore` uses `pgx/v5` and the `mirrors` schema created by embedded
  goose migration `00001_init.sql`.
- `healthy` is computed as `last_seen_at != null && now - last_seen_at <=
  MIRROR_HEARTBEAT_TTL`. Heartbeats and agent manifest fetches update
  `last_seen_at`. Heartbeat telemetry does not bump `revision`; `revision`
  tracks admin configuration mutations for optimistic concurrency.
- Artifact rows track `state` (`available`, `pending`, `failed`, `purged`),
  `reported_at`, `purge_requested_at` and `purged_at`.

### Source resolution and selection scoring (`internal/api`)

Both `/v1/downloads/resolve` and `/dl/{artifact_id}` load the artifact from
the catalog, reject revoked artifacts (`404 artifact_revoked`) and artifacts
that are missing or not ready (`404 artifact_not_found`), then build the same
candidate list.

Client hints:

- Client IP is resolved by servicekit using `TRUSTED_PROXY_CIDRS`.
- The longest-prefix matching `MIRRORS_CLIENT_GEO_RULES` entry supplies
  `region`/`asn`/`isp`.
- When the matching rule has no region, `CF-IPCountry` is honored **only if
  the direct TCP peer is a configured trusted proxy or a Cloudflare edge
  address** (embedded servicekit Cloudflare ranges). Otherwise the header is
  ignored.
- `MIRRORS_DEFAULT_REGION` is the final region fallback.
- Client-supplied ASN/ISP headers (for example `X-Client-ASN`) are never
  trusted.

Candidate sources (contract rule: **lower `priority` values are preferred**):

1. Healthy mirrors (`enabled`, heartbeat within TTL) that reported the
   artifact `available` and have `purge_requested_at` and `purged_at` unset.
   - Region match = client region is known and the mirror lists that code or
     `*`; ASN match = client rule ASN is listed; ISP match = case-insensitive
     match with the mirror ISP list.
   - Matching mirrors: `priority = 1000 - (bonus + floor(weight/100))`, where
     `bonus` is `400` (region) + `200` (ASN) + `100` (ISP). Range `200..900`.
   - Non-matching mirrors: `priority = 3000 + (10000 - weight)`. Range
     `3000..13000`.
2. Origin: `{url: artifact.url_origin, source: "origin", priority: 2000}`.
3. GitHub: `{url: artifact.url_github, source: "github", priority: 2100}` when
   `url_github` is non-empty.
4. Non-matching mirrors (after GitHub), ordered by weight via their priority.

Final sort: `priority` ascending, then mirror weight descending, then mirror id
ascending (deterministic tie-break). Mirror URLs are built as
`<public_base_url>/<url-escaped version>/<url-escaped filename>`. Mirror
candidates carry `mirror_id` and `region` (the first configured region). The
service trusts the agent report that an `available` artifact is complete and
checksum-verified.

A ready artifact always yields at least the origin/GitHub candidates in
practice; if no candidate exists, the response is `503
download_sources_unavailable` with `Retry-After: 30`.

Caching:

- `GET /v1/downloads/resolve`: `Cache-Control: private, max-age=30` on 200
  (ordering depends on client hints), `Cache-Control: no-store` on errors,
  `Vary: CF-IPCountry`. `expires_at = now + 5m`.
- `GET /dl/{artifact_id}`: `302 Found` with `Location` set to the top
  candidate and `Cache-Control: no-store`; optional `platform`/`arch` query
  parameters are accepted and ignored. The service never proxies bytes.

### Mirror agent protocol

All agent endpoints authenticate with `X-Mirror-Token`. The service stores
only the lowercase SHA-256 hex digest of tokens, looks mirrors up by digest
and compares in constant time. Missing, unknown or disabled mirrors yield an
identical `401 unauthorized`.

Manifest (`GET /v1/mirror-agent/manifest`) conforms to `MirrorManifest` in
`packages/contracts/spec/downloads.v1.yaml`:

- desired artifacts are ready, non-revoked catalog entries with a non-empty
  fetch URL (`url_origin`, falling back to `url_github`), sorted by artifact
  id;
- purge list contains previously tracked rows in state `available`, `pending`
  or `failed` with `purged_at` unset whose artifact is no longer desired;
  `purge_requested_at` is stamped once on first detection;
- `revision` is `mrev_` + the first 16 bytes (hex) of SHA-256 over the
  canonical JSON of `{desired_artifacts, purge_artifact_ids}`;
- `signature` is an Ed25519 signature over the canonical JSON of the manifest
  without `signature` (`revision`, `issued_at`, `key_id`, `desired_artifacts`,
  `purge_artifact_ids`). Canonical JSON is compact UTF-8 JSON using Go struct
  field order, RFC 3339 timestamps and HTML escaping disabled, with no trailing
  newline. `signature` is standard padded base64.

Heartbeat (`POST /v1/mirror-agent/heartbeat`) accepts the contract
`MirrorHeartbeatRequest` (`agent_version` required, optional `capacity_bytes`,
`used_bytes`, `artifacts_synced`), validates it, updates `last_seen_at`,
`agent_version`, capacity/used bytes (omitted values keep the previous value)
and returns `MirrorHeartbeatResponse` (`server_time`, `acknowledged`,
`heartbeat_interval_seconds: 60`, optional `desired_revision`). Because the
contract schema has no per-artifact field, this service adds two additive
extensions:

- An optional `artifacts` array inside the heartbeat body.
- `POST /v1/mirror-agent/artifacts` with `{artifacts:[...]}` returning
  `{server_time, acknowledged, reported}` for agents that validate strictly
  against the OpenAPI heartbeat schema.

Each report item is `{artifact_id, state, version?, filename?, size_bytes?,
sha256?, error?}` where `state` is `available`, `pending`, `failed` or
`purged` (`purged` is accepted as an extension of the report enum and stamps
`purged_at`). Known artifact ids take version/filename from the catalog;
unknown ids use report values (falling back to existing row values). Reporting
`available` while a purge is pending updates `state` but keeps
`purge_requested_at`, so the row remains in the manifest purge list and stays
excluded from candidates. Reporting a non-purged state for an artifact that is
desired again clears stale purge flags so it can be served again.

Purge acknowledgement (`POST /v1/mirror-agent/purge-ack`) accepts the contract
`MirrorPurgeAckRequest` (`artifact_ids`, optional `completed_at` defaulting to
server time) and returns `MirrorPurgeAckResponse` (`acknowledged`,
`server_time`). Acknowledged rows become `state=purged`, keep
`purge_requested_at` and receive `purged_at` once (first acknowledgement wins),
making the call idempotent.

### Admin API

Admin routes require role `mirrors` via `servicekit.RequireRoles("mirrors")`:
a valid OIDC access token with role `mirrors` (or `admin`) is accepted, and the
static `ADMIN_TOKEN` remains a constant-time break-glass full-admin fallback.
When neither is configured → 503 `admin_auth_unconfigured`; missing/invalid
credentials → 401 `unauthorized`; valid tokens lacking the role → 403
`forbidden`. The audit actor prefers `servicekit.Operator(c)` (OIDC `email`,
fallback `sub`) when present, otherwise `X-Axl-Operator` (default `admin`).
Audit rows never contain token material. Mirror-agent routes keep
`X-Mirror-Token` authentication and `/v1/downloads/*` stays public.

For Cloudflare Access set `OIDC_ISSUER=https://<team>.cloudflareaccess.com`,
`OIDC_AUDIENCE=<Access app AUD tag>`,
`OIDC_JWKS_URL=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`, and
map Access groups with `OIDC_ROLE_MAP`
(e.g. `{"Mirror Ops":["mirrors"]}`) or set `OIDC_DEFAULT_ROLES=mirrors` when
the Access application itself restricts membership.

| Method & path                                          | Purpose                                                                               |
| ------------------------------------------------------ | ------------------------------------------------------------------------------------- |
| `GET /v1/admin/mirrors`                                | List mirrors (no tokens/hashes) with `healthy` and `artifact_counts`.                 |
| `POST /v1/admin/mirrors`                               | Create a mirror; returns `{mirror, token}` once (201).                                |
| `GET /v1/admin/mirrors/{id}`                           | Mirror detail with `ETag: "<revision>"`.                                              |
| `PATCH /v1/admin/mirrors/{id}`                         | Update fields and/or `rotate_token: true`; optional `If-Match` revision precondition. |
| `DELETE /v1/admin/mirrors/{id}`                        | Delete mirror and cascade artifact rows (204).                                        |
| `POST /v1/admin/mirrors/{id}/token/rotate`             | Rotate and return a new agent token once.                                             |
| `GET /v1/admin/mirrors/{id}/artifacts`                 | List tracked mirror artifact rows with purge timestamps.                              |
| `GET /v1/admin/purges` (alias `/v1/admin/revocations`) | Pending purge requests across all mirrors.                                            |
| `GET /v1/admin/audit`                                  | Audit log (`mirror_id`, `limit` 1..500, newest first).                                |

Create fields: `name` (1..100 chars), `public_base_url` (absolute http/https,
no query/fragment/userinfo, trailing slashes stripped), `regions` (ISO alpha-2
or `*`), `asns` (1..4294967295), `isps` (1..128 chars), `weight` (0..10000,
default 100), `enabled` (default true), `kind` (`managed`|`static`, default
`managed`). Tokens are 32 random bytes encoded as unpadded base64url and are
only returned by create/rotate; the store keeps only `sha256(token)`.

`If-Match` on PATCH accepts `"<revision>"`, `W/"<revision>"`, bare integers or
`*`; mismatches return `409 revision_conflict` with `details.current_revision`.
Unknown mirrors return `404 mirror_not_found`; invalid bodies return `400
invalid_json`, `400 invalid_mirror` or `400 invalid_mirror_update`.

Mirror views include `healthy`, `last_seen_at`, `agent_version`,
`capacity_bytes`, `used_bytes`, timestamps, `revision` and
`artifact_counts: {total, available, pending, failed, purged, pending_purge}`.

## HTTP surface summary

Public (no auth, GET + HEAD):

- `GET /v1/downloads/resolve?artifact_id=&platform=&arch=` — `200 {artifact,
  candidates, expires_at}`; `400 missing_artifact_id` / `invalid_artifact_id` /
  `invalid_platform` / `invalid_arch`; `404 artifact_not_found` /
  `artifact_revoked`; `503 artifact_catalog_unavailable` /
  `download_sources_unavailable` (with `Retry-After: 30`).
- `GET /dl/{artifact_id}` — `302` redirect, `404` as above, `503` as above.

Mirror agent (`X-Mirror-Token`):

- `GET /v1/mirror-agent/manifest`
- `POST /v1/mirror-agent/heartbeat`
- `POST /v1/mirror-agent/purge-ack`
- `POST /v1/mirror-agent/artifacts` (additive extension)

Admin (OIDC `mirrors`/`admin` role or static `ADMIN_TOKEN` fallback): see the
admin table above.

Every error uses the shared envelope `{"error":{"code","message","request_id"}}`
and every response carries `X-Request-ID`.

## Data model (`mirrors` schema)

Migration: `internal/store/migrations/00001_init.sql`.

- `mirrors.mirrors` — `id` PK, `name`, `public_base_url`, `regions jsonb`,
  `asns jsonb`, `isps jsonb`, `weight`, `enabled`, unique `token_hash`, `kind`
  (`managed`|`static`), `last_seen_at`, `agent_version`, `capacity_bytes`,
  `used_bytes`, `created_at`, `updated_at`, `revision`.
- `mirrors.mirror_artifacts` — PK `(mirror_id, artifact_id)`, FK cascade to
  mirrors, `version`, `filename`, `state` check (`available`, `pending`,
  `failed`, `purged`), `reported_at`, `purge_requested_at`, `purged_at`.
- `mirrors.mirror_audit` — `id`, `actor`, `action`, `mirror_id`, `before
  jsonb`, `after jsonb`, `created_at` (no FK so delete history survives).

## Testing and verification

From `apps/mirrors` with `$env:GOWORK='off'`:

```powershell
go mod tidy
gofmt -l .
go vet ./...
go test -race -count=1 ./...
go build ./...
```

From the repository root:

```powershell
pnpm exec turbo run check --filter=@axl-cloud/mirrors
```

Tests use `httptest`, `MemoryStore`, a fake catalog and an injected fixed
clock. `TestPostgresStoreIntegration` runs the shared store behavior suite
against PostgreSQL when `TEST_DATABASE_URL` is set and is skipped otherwise.

## Limitations and follow-ups

- **GeoIP/ASN is static configuration only.** Region/ASN/ISP hints come from
  the optional CIDR rule table, the `CF-IPCountry` hint from trusted
  proxies/Cloudflare edges, and `MIRRORS_DEFAULT_REGION`. A real GeoIP/ASN
  database is a follow-up and can replace `internal/geo`.
- **`CF-IPCountry` is a routing hint, not a security boundary.** All sources
  serve the same verified artifact; the header is ignored unless the direct
  peer is trusted.
- **Static mirrors use the same heartbeat TTL rule.** A `kind=static` entry is
  not selected until an agent (or future active health probe) updates
  `last_seen_at`; active probing is a follow-up.
- **No bytes are served.** The mirror upload/sync agent is external; this
  service only issues manifests, redirects and verifies nothing beyond
  trusting agent reports that `available` artifacts passed checksum
  verification.
- **Manifest signing key management** is environment-based; rotation requires
  deploying a new `MIRROR_MANIFEST_SIGNING_KEY`/`MIRROR_MANIFEST_KEY_ID` pair
  and distributing the public key to agents.
- **Purge semantics rely on terminal revocation.** A purged artifact that
  becomes desired again is cleared when the agent reports a non-purged state;
  revocation is terminal in the updates plan.
- **No `/internal/*` listener routes** are exposed by this service; metrics
  and health/readiness are provided by servicekit on the public and internal
  listeners.
