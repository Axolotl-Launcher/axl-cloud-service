<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Updates service (`apps/updates`)

Core update discovery service for Axolotl Launcher v1 (legacy Tauri manifest)
and Project-Sundial (`/v1/updates/*`), plus the rollout-plan and revocation
administration APIs. It is the successor of `Axolotl-Update-Server` with a
staged-rollout engine, a normalized multi-channel catalog, and optimistic
concurrency for the v1 admin API.

This milestone implements the resolver, persistence (memory + PostgreSQL),
legacy public/admin compatibility surface, and v1 admin APIs. The GitHub
webhook/publisher pipeline, plugin tasks, asset staging calls, and
analytics/stats API are deliberately **not implemented** and return
`501 not_implemented` (webhook and `/api/admin/stats*` stubs).

## Running

```bash
cd apps/updates
SERVICE_NAME=axl-updates UPDATES_HTTP_ADDR=:8082 go run ./cmd/updates
```

### Environment variables

| Variable                                                                                        | Default                       | Notes                                                                             |
| ----------------------------------------------------------------------------------------------- | ----------------------------- | --------------------------------------------------------------------------------- |
| `SERVICE_NAME`                                                                                  | `axl-updates`                 | servicekit service name                                                           |
| `UPDATES_HTTP_ADDR` / `HTTP_ADDR`                                                               | `:8082`                       | `UPDATES_HTTP_ADDR` takes precedence                                              |
| `INTERNAL_ADDR`                                                                                 | `:9092`                       | internal metrics listener; set to empty to disable                                |
| `DATABASE_URL`                                                                                  | empty                         | PostgreSQL DSN; when empty an in-memory store is used and a warning is logged     |
| `ADMIN_TOKEN`                                                                                   | empty                         | bearer token protecting legacy `/api/admin/*` and v1 `/v1/admin/*`                |
| `UPDATES_HELP_URL`                                                                              | empty                         | repair `help_url` / `manual_download_url` in the v1 check `repair` block          |
| `PUBLIC_DIST_BASE_URL`                                                                          | `https://dist.axlmc.org/dist` | artifact download base; URLs are `<base>/<version>/<filename>`                    |
| `MIRRORS_PUBLIC_BASE_URL`                                                                       | empty                         | when set, `download_resolve_url` = `<base>/v1/downloads/resolve?artifact_id=<id>` |
| `LATEST_CACHE_SECONDS`                                                                          | `30`                          | `s-maxage` / CDN max-age for legacy `/latest`                                     |
| `LATEST_CDN_HEADER_CACHE_KEY`                                                                   | `false`                       | whether `X-Axolotl-*` header requests use the CDN cache policy                    |
| `LOG_LEVEL`, `SERVICE_VERSION`, `TRUSTED_PROXY_CIDRS`, `REQUEST_TIMEOUT`, `MAX_BODY_BYTES`, ... | servicekit defaults           | see `packages/go/servicekit/README.md`                                            |

Never hardcode secrets; `ADMIN_TOKEN` and `DATABASE_URL` are read from the
environment only. The servicekit logger redacts secret config values.

### Migrations

PostgreSQL migrations live in `internal/store/migrations/*.sql` (goose SQL,
schema `updates`) and are embedded with `embed.FS`.

- Apply explicitly: `go run ./cmd/updates migrate` (also `pnpm db:migrate` in this
  package). Requires `DATABASE_URL`.
- The server also runs migrations automatically on startup when
  `DATABASE_URL` is set.
- The in-memory store is seeded with the `release`, `beta` and `canary`
  channels and needs no migrations.

## Architecture

- `internal/domain` — catalog model (`Version`, `Artifact`, `Plan`,
  `MinSupported`, `AuditLog`), strict SemVer 2.0.0 and SHA-256 validation, and
  legacy platform/eligibility helpers.
- `internal/store` — `Store` interface with two interchangeable
  implementations and identical semantics:
  - `MemoryStore` for tests/dev (concurrency safe, seeded channels).
  - `PostgresStore` using `pgx/v5` (`pgxpool`) with embedded goose migrations.
  - Schema: `updates.channels`, `updates.versions`, `updates.version_channels`,
    `updates.artifacts`, `updates.plans`, `updates.min_supported`,
    `updates.audit_logs`.
  - `versions.version_core` (SemVer without build metadata) is unique, so two
    versions that differ only in build metadata cannot coexist. `plans.salt`
    is a random 32-hex string generated once when a plan is created and never
    changed by updates.
- `internal/rollout` — pure resolution engine (no DB/HTTP dependencies):
  - Channel aliases (`stable` -> `release`), prerelease exclusion on channels
    with `allows_prerelease=false`, strict SemVer precedence ignoring build
    metadata.
  - Candidate = published version, strictly newer than current, channel plan
    for `(channel, platform, package_kind)`, at least one ready target-matching
    artifact of kind `package_kind` (or a ready `updater` with role `updater`).
  - Candidates are visited in SemVer descending order. A paused plan or a rate
    `<= 0` is skipped; rate `>= 10000` is always eligible; otherwise
    `bucket = uint64(big-endian first 8 bytes of HMAC-SHA256(key=plan.salt,
    msg=install_id)) % 10000`, eligible iff `bucket < rate`. Priority checks use
    `priority_rate_bp`; regular checks use `normal_rate_bp`. Because the salt
    and hash input are immutable, raising a rate only adds clients and lowering
    it only removes clients. A non-eligible newer candidate falls through to
    the next lower eligible candidate.
- `internal/api` — Echo v5 handlers mounted on a servicekit server:
  - `v1_updates.go`: `/v1/updates/check`, `/v1/updates/recheck`,
    `/v1/updates/notices`.
  - `legacy_latest.go`: `GET/HEAD /latest` Tauri manifest.
  - `legacy_read.go`: `/api/health`, `/api/versions*`, `/api/downloads/*`.
  - `legacy_admin.go`: `/api/admin/*`.
  - `v1_admin.go`: `/v1/admin/*`.
- `cmd/updates/main.go` — configuration, store setup, migrations, route
  registration, graceful `Run(ctx)`, and the `migrate` subcommand.

### Force update and repair gating

A `min_supported` rule applies when the client's current version is strictly
lower than `min_version` (SemVer precedence) and the rule is active. A rule is
**suspended** when the version named by `min_version` does not exist or is not
`published` (in particular, when it has been revoked). Revoking a version
therefore disables recommendations for it (status filter) and automatically
suspends any force rule that references it.

- If the recommended version has at least one ready target-matching artifact
  with role `repair`: `force_update=true`, `repair=null`.
- Otherwise: `force_update=false` and `repair` is
  `{available:false, message, help_url?, manual_download_url?}` using
  `UPDATES_HELP_URL` (URLs omitted when empty).
- No recommendation: never forces; if the active rule still breaches, the
  repair guidance block is returned.

### v1 update check client context

`/v1/updates/check` and `/v1/updates/recheck` require all `X-Axl-*` headers:

| Header               | Validation                                                  |
| -------------------- | ----------------------------------------------------------- |
| `X-Axl-Source`       | trimmed non-empty, 1..64 chars (unknown values accepted)    |
| `X-Axl-Version`      | trimmed strict SemVer 2.0.0, <=64 chars                     |
| `X-Axl-Channel`      | `release`, `beta`, `canary`, or alias `stable` -> `release` |
| `X-Axl-Platform`     | `windows`, `linux`, `darwin`                                |
| `X-Axl-Arch`         | `x86_64`, `aarch64`                                         |
| `X-Axl-Package-Kind` | trimmed non-empty, <=64 chars                               |
| `X-Axl-Install-Id`   | trimmed non-empty, <=128 chars, `[A-Za-z0-9._:-]`           |
| `X-Axl-Priority`     | optional; `true`/`false` (case-insensitive), default false  |

`/v1/updates/notices` only requires `X-Axl-Version` and `X-Axl-Channel`
(matching `packages/contracts/spec/updates.v1.yaml`).

Invalid context never returns `204`/up-to-date. All missing and invalid fields
are collected and returned as HTTP 400 with the contract
`ClientContextError` shape (top-level `missing_fields` and `invalid_fields`
alongside the shared `error` envelope; `error.code` is
`invalid_client_context`, message `Client context is missing or invalid.`):

```json
{
  "error": {
    "code": "invalid_client_context",
    "message": "Client context is missing or invalid.",
    "request_id": "..."
  },
  "missing_fields": ["X-Axl-Version"],
  "invalid_fields": [
    { "field": "X-Axl-Platform", "reason": "must be one of windows, linux, darwin" }
  ]
}
```

For `/v1/updates/recheck`, body validation errors (`target_version`,
`artifact_sha256`, malformed JSON as `body`) are appended to the same
`missing_fields`/`invalid_fields` lists.

`/v1/updates/recheck` reasons: `revoked` (target version revoked),
`recommendation_changed` (target missing, not published, or not the current
recommendation), `artifact_unavailable` (no ready matching artifact with that
SHA-256 for the client target), or `unverifiable` is reserved by the contract
and not currently emitted. `installable:true` omits `reason`. The endpoint
returns 200 even when not installable. `revision` is a deterministic SHA-256
over the recommendation content, artifacts, force/repair state, notices and
target context (not `checked_at` or `install_id`).

`recommendation.size_bytes` is the size of the primary artifact (first
non-updater preferred, then first). `upgrade_method`,
`instructions_url` and `upgrade_hint` come from the primary artifact
(`in_app_updater` when only an updater artifact is available).

### API summary

Legacy public:

- `GET/HEAD /api/health` -> `{"status":"ok","service":"axolotl-update-server"}`
  (kept exact for legacy compatibility; servicekit also exposes `/healthz`
  and `/readyz`).
- `GET/HEAD /latest` — Tauri manifest or `204`. Header precedence
  `X-Axolotl-Channel/Platform/Version` over query
  `channel/platform/current_version`; empty header falls back to query.
  Defaults: channel `release`, platform all, no current filter. Only
  `release`/`beta` (anything else -> `400 invalid_channel`); invalid
  `current_version` -> `400 invalid_version`. Unknown platform simply matches
  nothing -> `204`. Windows x86_64 clients never fall back to an ARM64-only
  updater; if a newer version only has `windows-aarch64`, older compatible
  versions are considered. Manifest `platforms` map keys are Tauri target ids
  (`windows-x86_64`, ..., `darwin-aarch64`); a universal macOS updater maps to
  both Darwin targets unless another updater claims `darwin-x86_64`.
  Conflicting entries for the same platform yield
  `500 ambiguous_updater_platform`. `ETag` is `"<sha256(json)>"`; weak/list/
  `*` `If-None-Match` yields `304`; `Vary: X-Axolotl-Channel,
  X-Axolotl-Platform, X-Axolotl-Version` on every response; cache policy
  follows the legacy matrix (query mode public CDN-cacheable for 200/204/304,
  header mode `private` unless `LATEST_CDN_HEADER_CACHE_KEY=true`, `no-store`
  for errors, `Authorization` or `Cookie`).
  **Decision:** legacy `/latest` ignores staged rollout plans (rates, pauses,
  salts) and serves full legacy channel releases derived from version channel
  membership (`release` stable; `beta` stable or beta prerelease).
- `GET/HEAD /api/versions` (`{"versions":[...]}` descending SemVer, all
  statuses) and `GET/HEAD /api/versions/:version` (exact lookup, 404
  `version_not_found`, no strict SemVer validation on the path). `channel` is
  derived: `"release"` if the version belongs to `release`, otherwise its
  first channel, defaulting to `"release"`. Artifacts omit database ids and
  expose legacy fields (`platform`, `target_platforms`, `architecture`,
  `kind`, `variant`, `display_name`, `sort_order`, `is_public`, `filename`,
  `relative_path`, `size`, `sha256`, `signature`, `signature_filename`,
  `content_type`). `release_tag`/`release_id` are emitted as strings like the
  legacy model (`""` when unset).
- `GET/HEAD /api/downloads/latest?channel=&include_updater=&include_revoked=`
  and `GET/HEAD /api/downloads/:version?...`, plus `OPTIONS /api/downloads/*`
  -> 200 empty. `channel` defaults to `release` (`release|beta` only);
  `include_updater`/`include_revoked` are true only for case-insensitive
  literal `true`. `include_revoked=true` requires `ADMIN_TOKEN` (401
  `invalid_admin_token`, 503 `auth_not_configured`); on `latest` it only adds
  the auth gate and still selects published versions only. `:version` allows
  revoked only with auth + `include_revoked=true`; drafts/pending return 404.
  Filtering excludes non-public, `signature` kind, updater unless
  `include_updater`, and artifacts failing legacy metadata validation.
  Ordering: platform `windows` < `macos` < `linux`, kind `installer` <
  `portable` < `updater`, Windows `x86_64` before `aarch64`, then
  `sort_order`, then label (`display_name` or filename). `ETag` is the bare
  64-hex SHA-256 of the response JSON; `Cache-Control: no-cache, max-age=0,
  must-revalidate`; CORS `Access-Control-Allow-Origin: *` etc. on GET/HEAD/
  OPTIONS. `downloads` is always `[]`, never `null`. No `401/404/204` body
  except the shared error envelope on errors.

Legacy admin (`Authorization: Bearer <ADMIN_TOKEN>`, constant-time compare;
missing config -> `503 auth_not_configured`; wrong token -> `401
invalid_admin_token`):

- Body is empty or a JSON object with optional `operator` (default `admin`,
  trimmed 1..128 runes) and `reason` (string); invalid/null/non-object ->
  `400 invalid_admin_metadata`. Version path must be strict SemVer -> `400
  invalid_version`. Per-version mutation lock -> `409 version_busy`.
- `POST /api/admin/versions/:version/revoke` — sets status `revoked`,
  `revoked_at`, `revoke_reason`; optional `notice:{title,impact,remediation,
  advisory_url}` extension stores public notice fields; returns
  `{"status":"revoked","version":"..."}`. Audit action `revoke`.
- `POST /api/admin/versions/:version/restore` — validates every artifact and
  requires signed updaters else `400 artifact_validation_failed`; sets
  `published`, clears revocation, sets `published_at` when nil. This is the
  legacy compatibility exception to the "revoked is terminal" rule (there is
  no v1 admin restore). Returns `{"status":"published","version":"..."}`.
  Audit action `restore`.
- `PATCH /api/admin/versions/:version/force-update` — body requires non-null
  boolean `force_update` (`400 invalid_force_update`); only `published` or
  `revoked` versions (`409 invalid_version_state`); returns `{version,status,
  force_update,idempotent}`; audits `force_update_enabled`/
  `force_update_disabled` only when changed. No local manifest file check
  (the new service has no local distribution directory).
- `DELETE /api/admin/versions/:version` — deletes the version (cascade
  artifacts, plans, channel memberships), audits `delete_version`, returns
  `{status:"deleted",version,idempotent:false,deleted_artifacts,
  deleted_webhook_events:0,channel_pointers:{},files_cleanup_pending:false}`.
  `POST .../cleanup` returns the legacy idempotent response when the version
  is absent (`409 version_exists` when present).
- Every successful write sets `Cache-Control: no-store`. Audit rows include
  `operator`, `action`, `version`, `channel`, `reason`, `request_id`,
  `ip_address`, `created_at` (internal `before`/`after` JSONB are stored, not
  exposed on the legacy endpoint).
- `GET/HEAD /api/admin/audit-logs` -> `{"logs":[...]}` newest first (optional
  `limit` 1..1000).
- `GET/ANY /api/admin/stats*` -> `501 not_implemented` stub (M6 follow-up).
- Version object fields in legacy responses keep the old shape (no `title`).

v1 admin (`ADMIN_TOKEN` via `servicekit.AdminAuth` until OIDC RBAC in M6;
`X-Axl-Operator` header defaults to `admin`; all mutations audit their
operation; missing `If-Match` -> `400 if_match_required`, mismatch ->
`409 revision_conflict` with `error.details.current_revision`):

- `GET /v1/admin/versions` — filters `version`, `channel`, `platform`,
  `status`, `limit` (1..100, default 20), `cursor` (opaque base64url of the
  last version). Ordered SemVer descending. Response `{items:[VersionSummary],
  next_cursor}`.
- `POST /v1/admin/versions` — creates a `draft` at revision 1 (`201`,
  `ETag: "<revision>"`). Strict SemVer; duplicate version string or SemVer
  core (build metadata ignored) -> `409 version_exists`; invalid document ->
  `400 invalid_version_document` / `invalid_version` / `invalid_channel` /
  `invalid_artifact`. Optional `artifacts` use `ArtifactWrite`; this
  implementation also accepts extension fields `target_platforms`, `variant`,
  `display_name`, `sort_order`, `is_public`, `signature_filename`,
  `content_type`, `roles`, `install_method`, `instructions_url`,
  `upgrade_hint`, `ready` so rollout/repair behaviour can be configured
  before the publisher pipeline exists. Defaults: roles `updater` for kind
  `updater` else `full`; install method `in_app_updater` for updaters,
  `system_managed` for `system_managed`, `external_installer` otherwise;
  `is_public=true`; `ready=false`.
- `GET /v1/admin/versions/{version}` — full detail: all `VersionSummary`
  fields plus `force_update`, `minimum_version`, `created_at`, `updated_at`,
  `plans`, and revocation fields. `ETag: "<revision>"`.
- `PATCH /v1/admin/versions/{version}` — requires `If-Match`; accepts
  `title`, `notes`, `channels`; increments revision. `artifacts` is rejected
  with `400 artifacts_immutable` (publish a new version instead). Empty
  update -> `400 invalid_version_update`.
- `GET /v1/admin/versions/{version}/plans` -> `{"plans":[ChannelPlan]}`.
- `PUT /v1/admin/versions/{version}/plans/{channel}/{platform}/{package_kind}`
  — requires `If-Match` matching the **version** revision per the contract;
  validates rates `0..10000` and `priority_rate_bp >= normal_rate_bp` (`400
  invalid_plan`); creates or updates the plan while keeping the original salt
  immutable and bumping the version revision (response `ETag` is the new
  version revision). Also adds the channel to the version's channel set.
- `POST /v1/admin/versions/{version}/revoke` — requires `If-Match`; optional
  JSON body with `reason` and notice fields (top-level or nested `notice`);
  revoked is terminal in v1 (`409 version_revoked` if already revoked);
  returns `VersionSummary`, new `ETag`.
- `PUT /v1/admin/min-supported/{channel}/{target}` (contract route; target
  e.g. `windows-x86_64`, stored as wildcard package kind `*`) and
  `PUT /v1/admin/min-supported/{channel}/{platform}/{package_kind}`
  (prompt/3-segment variant). Both require `If-Match` (`"0"` when creating);
  validates channel and strict SemVer `min_version`; bump the rule revision on
  update. Resolver lookup precedence: exact `(channel, platform, package_kind)`
  -> `(channel, platform-arch, package_kind)` -> wildcard package kinds.
  `GET /v1/admin/min-supported` (extension) returns `{rules:[...]}`.
- `POST /api/webhook/release` and `POST /api/webhooks/github` ->
  `501 not_implemented` (M4).

Not implemented in this milestone and intentionally stubbed: GitHub webhook
verification/processing, release publisher worker, plugin tasks, mirror/asset
staging calls, analytics collection and stats API. Distribution `/dist/*`
serving lives in the assets/mirrors services. Rate limiting is enforced by the
gateway; the legacy in-process `/api/*` rate limiter is not ported. Legacy
CORS headers are emitted only for `/api/downloads/*` as before.

## Schema deviations / notes

- Added `updates.version_channels(version, channel)` to retain channel
  membership independently of plans (needed for drafts created via the v1
  admin API and for legacy version channel derivation). `PUT` plan also inserts
  the membership.
- Added `updates.versions.revocation_title` (optional notice title extension)
  and `updates.min_supported.revision` (contract `If-Match` concurrency).
- Added `updates.artifacts.position` (insertion order for deterministic API
  output) in addition to the contract fields.
- `release_id` is `BIGINT` in storage but legacy endpoints emit it as a string
  matching the old API model.

## Tests

```bash
cd apps/updates
go vet ./...
go test -race -count=1 ./...
go build ./...
```

Tests use `MemoryStore` and `httptest` (no network). PostgreSQL integration
tests in `internal/store` are skipped unless `TEST_DATABASE_URL` is set; when
set they apply the embedded migrations and exercise the PostgreSQL store.
