<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Updates service (`apps/updates`)

Core update discovery service for Axolotl Launcher v1 (legacy Tauri manifest)
and Project-Sundial (`/v1/updates/*`), plus the rollout-plan and revocation
administration APIs, the release ingestion webhooks, the asynchronous release
publisher task pipeline, and the internal service endpoints consumed by the
assets/mirrors/announcements services.

The GitHub webhook/publisher pipeline and internal endpoints are implemented in
this milestone. Analytics/stats APIs remain stubbed (`501 not_implemented`).

## Running

```bash
cd apps/updates
SERVICE_NAME=axl-updates UPDATES_HTTP_ADDR=:8082 go run ./cmd/updates
```

### Environment variables

| Variable                                                                                                  | Default                               | Notes                                                                                                                                                                                     |
| --------------------------------------------------------------------------------------------------------- | ------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SERVICE_NAME`                                                                                            | `axl-updates`                         | servicekit service name                                                                                                                                                                   |
| `UPDATES_HTTP_ADDR` / `HTTP_ADDR`                                                                         | `:8082`                               | `UPDATES_HTTP_ADDR` takes precedence                                                                                                                                                      |
| `INTERNAL_ADDR`                                                                                           | `:9092`                               | internal metrics listener; set to empty to disable                                                                                                                                        |
| `DATABASE_URL`                                                                                            | empty                                 | PostgreSQL DSN; when empty an in-memory store is used and a warning is logged                                                                                                             |
| `ADMIN_TOKEN`                                                                                             | empty                                 | static break-glass admin bearer token (full admin) for legacy `/api/admin/*` and v1 `/v1/admin/*`; when unset and OIDC is disabled those routes return `503 admin_auth_unconfigured`      |
| `OIDC_ISSUER`, `OIDC_AUDIENCE`, `OIDC_JWKS_URL`, `OIDC_ROLE_CLAIM`, `OIDC_ROLE_MAP`, `OIDC_DEFAULT_ROLES` | empty                                 | optional OIDC access-token authorization for admin routes; all require `release` role (or `admin`) via `servicekit.RequireRoles`; see `packages/go/servicekit/README.md`                  |
| `INTERNAL_SERVICE_TOKEN`                                                                                  | empty                                 | bearer token protecting inbound `/internal/*` and sent to the assets service; when unset inbound internal routes return `503 service_auth_unconfigured`                                   |
| `ASSETS_INTERNAL_URL`                                                                                     | `http://127.0.0.1:8083`               | assets service base URL; explicitly set to empty to disable (stage/prune tasks fail with a clear error, notifications are skipped)                                                        |
| `GITHUB_WEBHOOK_SECRET`                                                                                   | empty                                 | GitHub webhook HMAC secret (`X-Hub-Signature-256`)                                                                                                                                        |
| `WEBHOOK_SECRET`                                                                                          | falls back to `GITHUB_WEBHOOK_SECRET` | legacy webhook HMAC secret                                                                                                                                                                |
| `WEBHOOK_MAX_AGE_SECONDS`                                                                                 | `300`                                 | accepted legacy webhook timestamp skew                                                                                                                                                    |
| `UPDATES_WEBHOOK_REPO`                                                                                    | `Axolotl-Launcher/Axolotl`            | GitHub payloads from other `repository.full_name` values are ignored with `202`; empty payload repositories are allowed                                                                   |
| `GITHUB_REPO`                                                                                             | `Axolotl-Launcher/Axolotl`            | repository used for `url_github`                                                                                                                                                          |
| `GITHUB_TOKEN`                                                                                            | empty                                 | optional bearer token used when fetching `.sig` assets                                                                                                                                    |
| `UPDATES_BETA_TAG_REGEX`                                                                                  | `(?i)(^                               | [.-])beta([.-]                                                                                                                                                                            | $)` | prerelease tag pattern for `beta`   |
| `UPDATES_CANARY_TAG_REGEX`                                                                                | `(?i)(^                               | [.-])(canary\|alpha\|rc)([.-]                                                                                                                                                             | $)` | prerelease tag pattern for `canary` |
| `UPDATES_APPROVED_PRERELEASE`                                                                             | empty                                 | comma-separated tags/versions accepted as `beta` even without a matching pattern                                                                                                          |
| `UPDATES_TASK_POLL_INTERVAL`                                                                              | `2s`                                  | publisher worker poll interval (Go duration)                                                                                                                                              |
| `UPDATES_PUBLISHER_ENABLED`                                                                               | `true`                                | Set to `false` on additional read-slot instances. The control-plane instance runs the publisher.                                                                                          |
| `UPDATES_HELP_URL`                                                                                        | empty                                 | repair `help_url` / `manual_download_url` in the v1 check `repair` block                                                                                                                  |
| `PUBLIC_DIST_BASE_URL`                                                                                    | `https://dist.axlmc.org`              | download origin; artifact URLs are `<base>/dist/<version>/<filename>` (`https://dist.axlmc.org/dist/...`). A base already ending in `/dist` is accepted as-is for backwards compatibility |
| `MIRRORS_PUBLIC_BASE_URL`                                                                                 | empty                                 | when set, `download_resolve_url` = `<base>/v1/downloads/resolve?artifact_id=<id>`                                                                                                         |
| `LATEST_CACHE_SECONDS`                                                                                    | `30`                                  | `s-maxage` / CDN max-age for legacy `/latest`                                                                                                                                             |
| `LATEST_CDN_HEADER_CACHE_KEY`                                                                             | `false`                               | whether `X-Axolotl-*` header requests use the CDN cache policy                                                                                                                            |
| `LOG_LEVEL`, `SERVICE_VERSION`, `TRUSTED_PROXY_CIDRS`, `REQUEST_TIMEOUT`, `MAX_BODY_BYTES`, ...           | servicekit defaults                   | see `packages/go/servicekit/README.md`                                                                                                                                                    |

Never hardcode secrets; `ADMIN_TOKEN`, `INTERNAL_SERVICE_TOKEN`, webhook
secrets and `DATABASE_URL` are read from the environment only.

Admin RFC: every `/api/admin/*` and `/v1/admin/*` route requires the `release`
role through `servicekit.RequireRoles("release")`. A valid OIDC access token
with mapped/claimed role `release` (or `admin`) is accepted; the static
`ADMIN_TOKEN` remains a break-glass full-admin fallback. When neither is
configured, v1 routes return `503 admin_auth_unconfigured` and legacy routes
keep `503 auth_not_configured`. Invalid OIDC tokens return `401 unauthorized`
(legacy routes keep `401 invalid_admin_token`); valid tokens without `release`
return `403 forbidden`. For Cloudflare Access set `OIDC_ISSUER=https://<team>.cloudflareaccess.com`,
`OIDC_AUDIENCE=<Access app AUD tag>`,
`OIDC_JWKS_URL=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`,
and either map Access groups via `OIDC_ROLE_MAP`
(e.g. `{"Axolotl-Release":["release"]}`) or set `OIDC_DEFAULT_ROLES=release`
when the Access app itself restricts membership. Audit operators use
`servicekit.Operator(c)` (OIDC email, fallback `sub`) when present; static
tokens keep the existing `X-Axl-Operator`/body operator/default handling.
Internal `/internal/*` stays `INTERNAL_SERVICE_TOKEN`, webhooks stay HMAC.

### Migrations

PostgreSQL migrations live in `internal/store/migrations/*.sql` (goose SQL,
schema `updates`) and are embedded with `embed.FS`:

- `00001_init.sql`: channels, versions, `version_channels`, artifacts, plans,
  `min_supported`, audit logs.
- `00002_release_tasks.sql`: `artifacts.source_url` and `release_tasks`.

- Apply explicitly: `go run ./cmd/updates migrate` (also `pnpm db:migrate` in
  this package). Requires `DATABASE_URL`.
- The server also runs migrations automatically on startup when
  `DATABASE_URL` is set.
- The in-memory store is seeded with `release`, `beta` and `canary` channels
  and needs no migrations.

## Architecture

- `internal/domain` — catalog model (`Version`, `Artifact`, `Plan`,
  `MinSupported`, `AuditLog`, `ReleaseTask`), strict SemVer 2.0.0 and SHA-256
  validation, and legacy platform/eligibility helpers.
- `internal/store` — `Store` interface with `MemoryStore` and `PostgresStore`
  (pgx/v5 + embedded goose migrations), identical semantics:
  - Catalog tables plus `release_tasks` (`id`, `version`, `plugin`,
    `position`, `required`, `state`, `attempts`, `last_error`, `log`,
    `created_at`, `updated_at`, `finished_at`, unique `(version, plugin)`).
  - `PublishPendingVersion` performs an atomic `pending -> published`
    transition (`WHERE status='pending'`); revoked versions can never become
    published again.
  - Artifact staging/readiness updates refuse to mutate artifacts of a
    revoked version (`ErrInvalidState`).
- `internal/rollout` — pure resolution engine (no DB/HTTP dependencies):
  - Channel aliases (`stable` -> `release`), prerelease exclusion on channels
    with `allows_prerelease=false`, strict SemVer precedence ignoring build
    metadata.
  - Candidate = published version, strictly newer than current, channel plan
    for `(channel, platform, package_kind)`, at least one ready target-matching
    artifact of kind `package_kind` (or a ready `updater` with role `updater`).
  - Candidates visited in SemVer descending order. Paused plan or rate `<= 0`
    is skipped; rate `>= 10000` is always eligible; otherwise
    `bucket = uint64(big-endian first 8 bytes of HMAC-SHA256(key=plan.salt,
    msg=install_id)) % 10000`, eligible iff `bucket < rate`. Priority checks use
    `priority_rate_bp`; regular checks use `normal_rate_bp`. Raising a rate
    only adds clients and lowering only removes them. Non-eligible newer
    candidates fall through to lower eligible versions.
  - When the client architecture is empty (used by `/internal/resolve` and
    `/internal/resolve` with `arch` omitted), any artifact architecture is
    accepted; the plan key `(channel, platform, package_kind)` is unchanged.
- `internal/assetsclient` — small internal HTTP client for the assets service
  (stage, prune, restore/revoke/delete notifications).
- `internal/publisher` — publisher plugin registry and background worker:
  - Plugins implement `Plugin` and are registered in a `Registry`;
    `DefaultRegistry()` provides `assets.stage`, `artifact.verify`,
    `assets.prune`.
  - `Worker.ProcessTasks(ctx)` runs one deterministic pass and is exported for
    tests; `Worker.Run(ctx)` polls (`UPDATES_TASK_POLL_INTERVAL`), processes on
    startup and wakes immediately when a webhook/retry enqueues work.
- `internal/api` — Echo v5 handlers mounted on a servicekit server:
  - `v1_updates.go`: `/v1/updates/check`, `/v1/updates/recheck`,
    `/v1/updates/notices`.
  - `internal.go`: `/internal/resolve`, `/internal/artifacts`,
    `/internal/artifacts/{id}`.
  - `ingest.go` / `legacy_webhook.go` / `webhooks.go`: GitHub and legacy
    release webhooks, tag/channel recognition, asset classification, release
    deduplication, task creation.
  - `tasks.go`: `/v1/admin/versions/{version}/tasks`,
    `/v1/admin/versions/{version}/readiness`,
    `/v1/admin/tasks/{id}/retry`.
  - `legacy_latest.go`, `legacy_read.go`, `legacy_admin.go`, `v1_admin.go`:
    legacy and v1 public/admin surfaces.
- `cmd/updates/main.go` — configuration, store + migrations, assets client,
  publisher worker goroutine, servicekit server, graceful shutdown, `migrate`
  and `import-legacy` subcommands (`cmd/updates/import_legacy.go`).

### Publisher task pipeline

Every accepted release creates a `pending` version and these tasks in order:

| Position | Plugin            | Required | Behavior                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| -------- | ----------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 0        | `assets.stage`    | yes      | Calls `POST {ASSETS_INTERNAL_URL}/internal/releases/{version}/stage` with service bearer and `{release_tag, release_id, channels, artifacts:[{filename, url, size_bytes, sha256?, signature_filename?, signature?}]}`. Expected `200 {version, stored:[{filename, size_bytes, sha256, relative_path, content_type}]}`. Updates artifact `sha256`, `size_bytes`, `relative_path`, `content_type`, sets `ready=true` for stored artifacts and `ready=false` for the rest. Assets URL empty or non-2xx fails the task with a retryable error. |
| 1        | `artifact.verify` | yes      | Validates every artifact has safe filename, `size_bytes > 0`, valid platform/architecture/kind/roles and a valid SHA-256; updater artifacts (kind `updater` or role `updater`) also need a non-empty signature. Sets artifact readiness (`false` for invalid). Fails if any issue exists or a represented platform has neither a valid updater nor a valid non-updater artifact.                                                                                                                                                           |
| 2        | `assets.prune`    | no       | Computes `keep_versions` = last 3 published versions by SemVer descending per channel (`release`, `beta`, `canary`) union all `pending` versions, then calls `POST {ASSETS_INTERNAL_URL}/internal/prune {keep_versions:[...]}`. Failure is logged in the task but never blocks publish.                                                                                                                                                                                                                                                    |

Tasks are claimed atomically (`pending -> running`, `attempts` incremented on
claim) and finished as `succeeded` or `failed` with `last_error` and `log`.
Tasks run in `position` order; a pending task only runs after all earlier
required tasks succeeded. `Worker.ProcessTasks` then checks all required tasks
are `succeeded` and calls `PublishPendingVersion` (`status=pending` only,
`published_at` set when null, revision bumped). The version is reloaded before
every task and before the publish transition; if it was revoked, no further
tasks run and the publish transition fails safely. Completing a task only
updates the task row and never changes a revoked version.

`POST /v1/admin/tasks/{id}/retry` (`release` role via OIDC or static
`ADMIN_TOKEN` fallback; `X-Axl-Operator` or OIDC operator; audited as
`task_retry`) resets a `failed` task to `pending` while keeping its `attempts`
count and clearing `last_error`/`finished_at`; only tasks of `pending` versions
are retryable (`409 task_not_retryable`, `409 version_not_pending`).

Cross-service notifications are best-effort (failures logged, never fail the
local admin action): v1/legacy revoke -> `POST /internal/releases/{version}/revoke`,
legacy restore -> `POST /internal/releases/{version}/restore`, legacy delete ->
`DELETE /internal/releases/{version}`. When `ASSETS_INTERNAL_URL` is empty
notifications are skipped. No notification is sent on auto-publish (channels
are passed in the stage request). No `mirror.sync` task is created in this
milestone; mirrors are expected to derive desired state from
`/internal/artifacts`.

### Release webhooks and ingestion

Both webhooks share one ingestion pipeline and return:

- `202 {"status":"ignored","reason":"..."}` for drafts, unsupported events/
  actions, disallowed repositories, unrecognized tags and releases with no
  launcher-relevant assets.
- `202 {"status":"duplicate","version":"..."}` when the version exists with the
  same `release_id` or the `release_id`/SemVer core is already present for the
  same release. No new tasks are created and revoked versions are never
  resurrected.
- `409 release_conflict` error envelope when the version string exists with a
  different `release_id`, another version already owns the `release_id`, or a
  different release has the same SemVer core.
- `202 {"status":"accepted","version":"...","release_id":<id>}` after creating
  the `pending` version, artifacts and three release tasks and waking the
  worker.

#### `POST /api/webhooks/github`

- Requires non-empty `GITHUB_WEBHOOK_SECRET`; otherwise
  `503 webhook_unconfigured`.
- Verifies `X-Hub-Signature-256: sha256=<hex>` HMAC-SHA256 over the exact raw
  body; missing/invalid -> `401 invalid_signature`.
- `X-GitHub-Event` (when present) must be `release`, otherwise `202 ignored`.
- Payload: `action`, `repository.full_name`, `release.id`, `release.tag_name`,
  `release.prerelease`, `release.draft`, `release.name`, `release.body`,
  `release.assets[]` (`name`, `size`, `browser_download_url`, `content_type`,
  `digest`). Accepted actions: `published` and `released`; other actions and
  `release.draft == true` are ignored. `release.id` must be positive.
- Tag recognition:
  - Tag must match `^v?<strict SemVer>$` (leading `v` stripped for the
    version string); otherwise ignored `unrecognized_tag`.
  - Non-prerelease stable tags (and semver without prerelease) -> channels
    `["release"]`.
  - Prerelease tags (GitHub `prerelease=true` and/or semver prerelease) match
    `UPDATES_BETA_TAG_REGEX` -> `beta` and/or
    `UPDATES_CANARY_TAG_REGEX` -> `canary`; tags/versions listed in
    `UPDATES_APPROVED_PRERELEASE` also get `beta`. No match ->
    ignored `unrecognized_tag`.
- `title` = `release.name` or `Axolotl <version>`; `notes` = `release.body`;
  `release_tag` = `release.tag_name`; `release_id` = `release.id`;
  `published_at` stays `null` until auto-publish.

#### `POST /api/webhook/release` (legacy signing and payload)

- Secret: `WEBHOOK_SECRET` or fallback `GITHUB_WEBHOOK_SECRET`; empty ->
  `503 webhook_unconfigured`.
- Headers: `X-Webhook-Timestamp` (Unix seconds; missing/non-integer ->
  `400 invalid_webhook_timestamp`) and `X-Webhook-Signature:
  sha256=<hex>` where the HMAC-SHA256 message is
  `timestamp + "." + rawBody` over the exact raw bytes.
- Timestamps outside ±`WEBHOOK_MAX_AGE_SECONDS` (default 300s) or invalid
  signatures -> `401 invalid_signature` (deviation from the old server's
  `400 stale_webhook`/`401 invalid_webhook_signature` codes per the task
  contract).
- Accepted payload (`docs/compat/legacy-contracts.md` §1.7):
  - `event_id` (optional here, ≤255 bytes when present), `version`, `tag`
    (must equal `version` or `v`+`version`; `release.tag_name` must match when
    present), `channel` (`release`, `beta`, `canary`; `release` rejects
    prerelease with `400 prerelease_release`, `beta` requires prerelease with
    `400 stable_beta`; omitted channel falls back to tag recognition),
    `force_update` (optional bool; explicit `null` -> `400
    invalid_force_update`).
  - `release`: `id` (>0, required), `tag_name`, `body`, `draft`,
    `published_at` (RFC3339Nano when present), `assets[]` (same shape as
    GitHub assets).
  - `catalog` (optional extension; when present maps explicit metadata):
    `version`, `files[{filename,size,sha256,downloadUrl}]`,
    `artifacts[{filename,kind,platform,architecture,targetPlatforms|
    target_platforms,signatureFilename|signature_filename,variant,
    display_name,sort_order,is_public}]`.
    - Legacy Tauri updater targets (`windows-x86_64`, `darwin-aarch64`, ...)
      and package platforms (`windows`, `macos`, `linux`) are normalized to
      the v1 `platform`/`arch`/`target_platforms` model.
    - Signature files referenced by `signatureFilename` are fetched at
      ingestion and stored as the artifact's `signature` attribute; signature
      files are not separate artifact rows.
    - Without a catalog, assets fall back to the automatic classification
      below.
- Legacy successful ingestion returns the same `202 {"status":"accepted",
  "version":"...","release_id":...}` shape as GitHub (async pending publish;
  the old synchronous `published` response is intentionally not returned).
- Drafts are ignored `202 ignored`, duplicates/conflicts follow the shared
  rules.

#### Automatic asset classification (defaults)

Applied to GitHub `release.assets[]` and legacy fallback assets. Files ending
in `.sig` are signature attachments paired with `<base filename>` (signature
content fetched over HTTP with a 64 KiB limit; failures leave the signature
empty so `artifact.verify` fails). Metadata files (`.txt`, `.json`, etc.) are
skipped.

| Filename pattern (case-insensitive)                                                           | Kind        | Roles               | Install method       |
| --------------------------------------------------------------------------------------------- | ----------- | ------------------- | -------------------- |
| contains `updater`, or ends `.nsis.zip` / `.msi.zip` / `.tar.gz` / `.appimage.tar.gz`         | `updater`   | `["updater"]`       | `in_app_updater`     |
| ends `.exe`, `.msi`, `.dmg`, `.pkg`, `.deb`, `.rpm`, or `.zip` containing `setup`/`installer` | `installer` | `["full","repair"]` | `external_installer` |
| other `.zip` or `.appimage`                                                                   | `portable`  | `["full"]`          | `external_installer` |

Everything else is ignored. Platform inference: `.exe`/`.msi`/`.nsis.zip`/
`.msi.zip`/`windows`/`win*`/`nsis` -> `windows`; `.dmg`/`.pkg`/`darwin`/`macos`/
`osx`/`.app.`/`mac-` -> `darwin`; `.deb`/`.rpm`/`linux`/`appimage` -> `linux`;
generic `.tar.gz` defaults to `linux`, other generic packages to `windows`.
Architecture: `aarch64`/`arm64` -> `aarch64`; `x86_64`/`x64`/`amd64`/
`x86-64` -> `x86_64`; `universal` on darwin -> `universal`; default `x86_64`.
Non-universal updater artifacts get `target_platforms =
[<platform>-<arch>]`. `sha256` comes from GitHub `digest` (`sha256:<hex>`)
when well-formed, otherwise remains empty for `assets.stage` to fill.
`source_url` stores `browser_download_url`. Classification rules are fixed
defaults in this milestone (only tag patterns are configurable via env).

### Internal service endpoints

Protected by `Authorization: Bearer <INTERNAL_SERVICE_TOKEN>` (constant-time
compare; `503 service_auth_unconfigured` when unset, `401` on missing/wrong).
The gateway is responsible for blocking `/internal/*` publicly; these routes
are mounted on the service HTTP listener.

- `POST /internal/resolve` — body
  `{version, channel, platform, arch?, package_kind, install_id, priority?, source?}`.
  `arch` is optional (empty/omitted accepts any artifact architecture; plan
  lookup is unchanged). Runs the same rollout resolver as
  `/v1/updates/check`. Returns `200 {channel, recommended: <recommendation> |
  null, force_update, repair, notices, revision, checked_at}` (at minimum
  `recommended.version`/null and `revision`; the recommendation object is the
  same shape as `/v1/updates/check`). Validation errors return `400` in the
  `ClientContextError` envelope (`error.code = invalid_client_context`,
  `missing_fields`, `invalid_fields`); malformed JSON returns `400
  invalid_request`.
- `GET /internal/artifacts` — returns
  `{artifacts:[{id, version, filename, size_bytes, sha256, signature?,
  platform, target_platforms?, arch, package_kind, kind, roles, ready,
  revoked, published_at?, url_origin, url_github}]}` for public artifacts of
  non-draft versions (`pending`, `published`, `revoked`), ordered by version
  SemVer descending. `package_kind` is the artifact kind. `url_origin =
  <PUBLIC_DIST_BASE_URL>/dist/<version>/<filename>`; `url_github =
  https://github.com/<GITHUB_REPO>/releases/download/<release_tag>/<filename>`
  when the version has a `release_tag`, otherwise `null`. Signature files are
  attributes (`signature`), not separate artifact rows. `revoked` is true for
  artifacts of revoked versions.
- `GET /internal/artifacts/{id}` — `200 {artifact:{...}}` for the same
  visibility rules, or `404 artifact_not_found` envelope.

### Publisher admin endpoints

- `GET /v1/admin/versions/{version}/tasks` (`release` role via OIDC or static
  `ADMIN_TOKEN`) ->
  `{"tasks":[{id,version,plugin,position,required,state,attempts,last_error,
  log,created_at,updated_at,finished_at?}]}`.
- `GET /v1/admin/versions/{version}/readiness` (`release` role via OIDC or
  static `ADMIN_TOKEN`) ->
  `{version,status,ready,required_tasks,required_succeeded,tasks,platforms:{
  <platform>:{artifacts,ready_artifacts,ready}}}`. Overall `ready` requires all
  required tasks succeeded and every represented platform having at least one
  ready artifact; per-platform `ready` means at least one ready artifact.
- `POST /v1/admin/tasks/{id}/retry` (`release` role via OIDC or static
  `ADMIN_TOKEN`, `X-Axl-Operator` or OIDC operator, audited `task_retry`) — see
  pipeline section.
- `GET /v1/admin/versions/{version}` detail additively includes `tasks` and
  `readiness` alongside the previous detail fields. `GET /v1/admin/versions`
  list items keep the contract `VersionSummary` fields (`channels` included);
  task/readiness details are exposed via the endpoints above and detail view.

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

`/v1/updates/notices` only requires `X-Axl-Version` and `X-Axl-Channel`.

Invalid context never returns `204`/up-to-date. All missing and invalid fields
are collected and returned as HTTP 400 with the contract
`ClientContextError` shape (top-level `missing_fields` and `invalid_fields`
alongside the shared `error` envelope; `error.code` is
`invalid_client_context`, message `Client context is missing or invalid.`).
For `/v1/updates/recheck`, body validation errors (`target_version`,
`artifact_sha256`, malformed JSON as `body`) are appended to the same lists.

`/v1/updates/recheck` reasons: `revoked`, `recommendation_changed`,
`artifact_unavailable` (`unverifiable` reserved but not emitted). `installable:
true` omits `reason`; HTTP 200 even when not installable. `revision` is a
deterministic SHA-256 over the recommendation content, artifacts, force/repair
state, notices and target context (not `checked_at` or `install_id`).
`recommendation.size_bytes` is the primary artifact size; `upgrade_method`,
`instructions_url` and `upgrade_hint` come from the primary artifact.

### Force update and repair gating

A `min_supported` rule applies when the current version is strictly lower than
`min_version` and the rule is active. The rule is suspended when the version
named by `min_version` does not exist or is not `published` (including when
revoked). Revoking a version disables recommendations for it (status filter)
and automatically suspends force rules referencing it.

- Recommended version has a ready target-matching artifact with role
  `repair`: `force_update=true`, `repair=null`.
- Otherwise: `force_update=false` and `repair = {available:false, message,
  help_url?, manual_download_url?}` using `UPDATES_HELP_URL` (URLs omitted when
  empty). No recommendation never forces.

### API summary

Legacy public:

- `GET/HEAD /api/health` -> `{"status":"ok","service":"axolotl-update-server"}`
  (kept exact for legacy compatibility; servicekit also exposes `/healthz`
  and `/readyz`).
- `GET/HEAD /latest` — Tauri manifest or `204`. Header precedence
  `X-Axolotl-Channel/Platform/Version` over query
  `channel/platform/current_version`; empty header falls back to query.
  `release` selects stable releases; `beta` selects stable or beta
  prereleases. Only `release`/`beta` channels (`400 invalid_channel`);
  invalid `current_version` -> `400 invalid_version`; unknown platform -> no
  match -> `204`. Windows x64 never falls back to ARM64-only updaters.
  Universal macOS updater maps to both Darwin targets unless another updater
  claims `darwin-x86_64`; conflicting entries -> `500
  ambiguous_updater_platform`. `ETag` is `"<sha256(json)>"`; weak/list/`*`
  `If-None-Match` -> `304`; `Vary: X-Axolotl-Channel, X-Axolotl-Platform,
  X-Axolotl-Version` on every response; cache policy follows the legacy matrix
  (query mode public CDN-cacheable for 200/204/304, header mode `private`
  unless `LATEST_CDN_HEADER_CACHE_KEY=true`, `no-store` for errors,
  `Authorization` or `Cookie`). Legacy `/latest` ignores staged rollout plans.
- `GET/HEAD /api/versions` (`{"versions":[...]}` descending SemVer, all
  statuses) and `GET/HEAD /api/versions/:version` (exact lookup, 404
  `version_not_found`, no strict SemVer validation on path). `channel` derives
  as `release` when present, else first channel, default `release`. Legacy
  artifact fields omit DB ids; `release_tag`/`release_id` emitted as strings.
- `GET/HEAD /api/downloads/latest` and `/api/downloads/:version` plus
  `OPTIONS /api/downloads/*` -> 200 empty. Channel default `release`
  (`release|beta`); `include_updater`/`include_revoked` true only for
  case-insensitive literal `true`. `include_revoked=true` requires the
  `release` role via OIDC or static `ADMIN_TOKEN` (401 `invalid_admin_token`,
  503 `auth_not_configured`, 403 `forbidden`); latest
  still selects published only; `:version` allows revoked only with auth +
  flag. Filters exclude non-public, `signature` kind, updater unless included
  and invalid metadata. Ordering: platform `windows` < `macos` < `linux`, kind
  `installer` < `portable` < `updater`, Windows `x86_64` before `aarch64`,
  then `sort_order`, then label. `ETag` is bare 64-hex SHA-256 of response
  JSON; `Cache-Control: no-cache, max-age=0, must-revalidate`; CORS headers.
  `downloads` is always `[]`.

Legacy admin (`Authorization: Bearer <token>`; OIDC `release` role or static
`ADMIN_TOKEN` fallback; missing config `503 auth_not_configured`, wrong token
`401 invalid_admin_token`, valid OIDC token without role `403 forbidden`):

- Body empty or JSON object with optional `operator` (default `admin`, trimmed
  1..128 runes) and `reason` (string); invalid -> `400
  invalid_admin_metadata`. Version path strict SemVer -> `400 invalid_version`.
  Per-version mutation lock -> `409 version_busy`.
- `POST /api/admin/versions/:version/revoke` — revoked + optional `notice:
  {title,impact,remediation,advisory_url}` extension; response
  `{"status":"revoked","version":"..."}`; audit `revoke`.
- `POST /api/admin/versions/:version/restore` — validates artifacts/signed
  updaters (`400 artifact_validation_failed`), publishes and clears
  revocation (legacy-only exception to terminal revoked); response `{"status":
  "published","version":"..."}`; audit `restore`.
- `PATCH /api/admin/versions/:version/force-update` — requires non-null bool
  `force_update`; `published`/`revoked` only; response `{version,status,
  force_update,idempotent}`; audits `force_update_enabled`/`disabled` when
  changed.
- `DELETE /api/admin/versions/:version` — deletes version (cascades
  artifacts/plans/tasks), audit `delete_version`, legacy response shape.
  `POST .../cleanup` returns idempotent response when absent (`409
  version_exists` when present).
- Successful writes set `Cache-Control: no-store`. Audit rows expose
  `operator`, `action`, `version`, `channel`, `reason`, `request_id`,
  `ip_address`, `created_at` (internal before/after JSONB not exposed).
- `GET/HEAD /api/admin/audit-logs` -> `{"logs":[...]}` newest first (optional
  `limit` 1..1000).
- `GET/ANY /api/admin/stats*` -> `501 not_implemented` stub (M6).

v1 admin (`servicekit.RequireRoles("release")`: OIDC `release`/`admin` role or
static `ADMIN_TOKEN` fallback; operator prefers `servicekit.Operator(c)` (OIDC
email fallback `sub`) when present, else `X-Axl-Operator` default `admin`; all
mutations audited; `If-Match` required for mutations, missing -> `400
if_match_required`, mismatch -> `409 revision_conflict` with
`error.details.current_revision`):

- `GET /v1/admin/versions` — filters `version`, `channel`, `platform`,
  `status`, `limit` (1..100 default 20), `cursor`; ordered SemVer descending;
  `{items:[VersionSummary], next_cursor}`.
- `POST /v1/admin/versions` — draft at revision 1 (`201`, `ETag: "<rev>"`);
  duplicate version or SemVer core -> `409 version_exists`; optional artifacts
  accept contract fields plus extensions (`target_platforms`, `variant`,
  `display_name`, `sort_order`, `is_public`, `signature_filename`,
  `content_type`, `roles`, `install_method`, `instructions_url`,
  `upgrade_hint`, `ready`). Defaults: roles `updater`/`full`, install method
  by kind, `is_public=true`, `ready=false`.
- `GET /v1/admin/versions/{version}` — full detail plus `tasks`/`readiness`;
  `ETag: "<rev>"`.
- `PATCH /v1/admin/versions/{version}` — `title`, `notes`, `channels`;
  `artifacts` rejected `400 artifacts_immutable`; empty update `400
  invalid_version_update`.
- `GET /v1/admin/versions/{version}/plans` -> `{"plans":[ChannelPlan]}`.
- `PUT /v1/admin/versions/{version}/plans/{channel}/{platform}/{package_kind}`
  — requires version `If-Match`; rates `0..10000`,
  `priority_rate_bp >= normal_rate_bp` (`400 invalid_plan`); keeps salt
  immutable and bumps version revision (`ETag` new revision).
- `POST /v1/admin/versions/{version}/revoke` — requires `If-Match`; optional
  `reason` and notice fields; terminal (`409 version_revoked`); returns
  `VersionSummary`.
- `PUT /v1/admin/min-supported/{channel}/{target}` and 3-segment
  `PUT /v1/admin/min-supported/{channel}/{platform}/{package_kind}` — require
  `If-Match` (`"0"` to create); strict SemVer; revision increments. Resolver
  lookup precedence: exact `(channel, platform, package_kind)` ->
  `(channel, platform-arch, package_kind)` -> wildcard package kinds. `GET
  /v1/admin/min-supported` returns `{rules:[...]}`.
- Task endpoints documented above.

Webhook and internal routes are documented in their sections above.

## Schema notes / deviations

- Added `updates.version_channels(version, channel)` for channel membership
  independent of plans.
- Added `updates.versions.revocation_title`, `updates.min_supported.revision`,
  `updates.artifacts.position`, `updates.artifacts.source_url`, and
  `updates.release_tasks` (migration `00002_release_tasks.sql`).
- `release_id` is `BIGINT` in storage; legacy endpoints emit it as a string.
- `PUBLIC_DIST_BASE_URL` now defaults to the origin `https://dist.axlmc.org`
  and artifact URLs include `/dist`; a configured base ending in `/dist` is
  accepted without doubling the segment.
- Legacy `/api/webhook/release` uses the new async `accepted` response and
  unified `401 invalid_signature` for bad signatures/stale timestamps and
  `503 webhook_unconfigured` for a missing secret.
- Automatic asset classification patterns are fixed defaults; only tag
  recognition regexes and approved prereleases are env-configurable.
- No `mirror.sync` task is created; mirrors read `/internal/artifacts`.
- Analytics collection and stats APIs remain unimplemented (`501`); rate
  limiting is handled by the gateway; legacy CORS headers apply only to
  `/api/downloads/*`.

## Legacy import (`import-legacy`)

One-time command that imports versions, artifacts and rollout plans from the
legacy Axolotl Update Server (`GET {legacy-origin}/api/versions`) into the
updates PostgreSQL schema and, unless skipped, stages public artifacts through
the assets service internal API. No new migration is required; the command
applies the existing embedded migrations (`store.Migrate`) before connecting.

```bash
cd apps/updates
DATABASE_URL='postgres://...' INTERNAL_SERVICE_TOKEN='...' \
  go run ./cmd/updates import-legacy \
  --legacy-origin https://update.axlmc.org \
  --legacy-dist-base https://dist.axlmc.org/dist \
  --assets-internal-url http://127.0.0.1:8083 \
  --only 1.9.4,2.0.0-beta.1 \
  --timeout 30s
```

Flags and environment fallbacks:

| Flag                       | Env fallback             | Default                 | Notes                                                                                                                                                                                                                                                                 |
| -------------------------- | ------------------------ | ----------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `--legacy-origin`          | `LEGACY_UPDATE_ORIGIN`   | required                | Legacy API base URL; `GET {origin}/api/versions` is fetched once.                                                                                                                                                                                                     |
| `--legacy-dist-base`       | `LEGACY_DIST_BASE`       | `<legacy-origin>/dist`  | Public base stored in generated artifact `source_url` values.                                                                                                                                                                                                         |
| `--legacy-fetch-base`      | `LEGACY_FETCH_BASE`      | `--legacy-dist-base`    | URL prefix used to download artifacts/signatures (e.g. a loopback mirror); defaults to `--legacy-dist-base`.                                                                                                                                                          |
| `--assets-internal-url`    | `ASSETS_INTERNAL_URL`    | `http://127.0.0.1:8083` | Assets service internal origin used for `POST /internal/releases/{version}/stage`.                                                                                                                                                                                    |
| `--internal-service-token` | `INTERNAL_SERVICE_TOKEN` | empty                   | Required for real runs unless `--skip-assets` (sent as `Authorization: Bearer`).                                                                                                                                                                                      |
| `--only`                   |                          | all versions            | Comma-separated version list; other fetched versions are reported as `skipped` (`not_selected`); a requested missing version fails.                                                                                                                                   |
| `--dry-run`                |                          | `false`                 | Fetch and map/report planned imports without database access, migrations or assets calls; no `DATABASE_URL`/token required.                                                                                                                                           |
| `--skip-assets`            |                          | `false`                 | Do not call the assets service; all artifacts are imported with `ready=false`.                                                                                                                                                                                        |
| `--pruned-assets`          |                          | `false`                 | Metadata-only import: register `state=pruned` manifests in assets (no downloads) so `/dist` returns the GitHub 302 fallback; re-registers manifests for existing versions for backfill. Requires the internal service token; cannot be combined with `--skip-assets`. |
| `--timeout`                |                          | `30s`                   | Timeout applied to each legacy metadata/signature fetch. The assets stage call allows up to 45m (bounded by the assets service download timeout).                                                                                                                     |

Real (non-dry-run) runs require `DATABASE_URL` and use `store.PostgresStore`;
`--dry-run` touches neither the database nor the assets service. HTTP/JSON
errors fetching `/api/versions` abort before any writes. Per-version mapping,
staging or persistence failures are recorded in the summary, leave no partial
database write for that version, and processing continues with other versions.

### Field mapping

| Legacy input                                                 | Imported value / behavior                                                                                                                                                                                                                                                                                                                                                                                                                   |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `version`                                                    | Strict SemVer 2.0.0 `Version.Version`; invalid/missing fails that version.                                                                                                                                                                                                                                                                                                                                                                  |
| `title`                                                      | Trimmed legacy `title`, else `Axolotl <version>`.                                                                                                                                                                                                                                                                                                                                                                                           |
| `channel`                                                    | Normalized to one of `release`/`beta`/`canary` (`stable` → `release`); empty defaults to `["release"]`; unknown channels fail that version.                                                                                                                                                                                                                                                                                                 |
| `status`                                                     | `published` and `revoked` are imported. Empty/`draft`/`deleted` are skipped (`status_empty`, `status_draft`, `status_deleted`); other statuses fail.                                                                                                                                                                                                                                                                                        |
| `notes`, `release_tag`, `release_id`, `force_update`         | Copied. `release_id` accepts a JSON number or numeric string (`BIGINT` in storage); non-numeric values fail that version.                                                                                                                                                                                                                                                                                                                   |
| `minimum_version`                                            | Copied only when strict SemVer, otherwise cleared.                                                                                                                                                                                                                                                                                                                                                                                          |
| `published_at`                                               | Preserved in UTC; when absent, `now` for `published` (nil for `revoked`).                                                                                                                                                                                                                                                                                                                                                                   |
| `revoked_at`, `revoke_reason`/`reason`, `revocation_*`       | For `revoked`: `revoked_at` defaults to `now`; `revoke_reason` from `revoke_reason`/`reason`; revocation notice falls back to title `Axolotl <version>`, impact = reason or a generic message, remediation = a generic message. Optional `revocation_title`/`revocation_impact`/`revocation_remediation`/`revocation_advisory_url` win when present.                                                                                        |
| artifact `id`                                                | Fresh `art_...` ID.                                                                                                                                                                                                                                                                                                                                                                                                                         |
| artifact `platform`                                          | Normalized to `windows`/`linux`/`darwin`; legacy `macos` → `darwin`; composite updater platforms such as `windows-x86_64` map to platform + arch hint.                                                                                                                                                                                                                                                                                      |
| artifact `architecture` / `arch`                             | Normalized to `x86_64`, `aarch64` or `universal`; defaults to `x86_64` (or the updater platform arch hint). `target_platforms` copied.                                                                                                                                                                                                                                                                                                      |
| artifact `kind`, `variant`, `sort_order`, `target_platforms` | Copied; empty `kind` defaults to `updater`.                                                                                                                                                                                                                                                                                                                                                                                                 |
| artifact `display_name` / `label`                            | `display_name`, else `label`, else `filename`.                                                                                                                                                                                                                                                                                                                                                                                              |
| artifact `is_public`                                         | Defaults to `true` when omitted.                                                                                                                                                                                                                                                                                                                                                                                                            |
| artifact `filename`, `relative_path`                         | Filename required, safe and unique per version; `relative_path` defaults to `<version>/<filename>`.                                                                                                                                                                                                                                                                                                                                         |
| artifact `size` / `size_bytes`, `sha256`                     | `size` wins over `size_bytes`; integers ≥ 0 only. Non-empty `sha256` must be 64 hex chars (lowercased); a missing `sha256`/size may be filled from the assets stage response.                                                                                                                                                                                                                                                               |
| artifact `signature`, `signature_filename`, `content_type`   | Copied as pointers; `content_type` defaults to `application/octet-stream`. Detached `kind="signature"` artifacts are not standalone artifacts: they attach to the public artifact whose `signature_filename` matches them (or `<filename>.sig`), and their content is fetched from `<legacy-fetch-base>/<version>/<signature_filename>`, validated (≤64 KiB, declared size/sha256, non-empty UTF-8) and stored as the parent's `Signature`. |
| artifact `source_url`                                        | Always `<legacy-dist-base>/<version>/<filename>`.                                                                                                                                                                                                                                                                                                                                                                                           |
| artifact `roles`                                             | `updater` → `["updater"]`; `installer` → `["full","repair"]`; `portable` → `["full"]`; other kinds → `["full"]`.                                                                                                                                                                                                                                                                                                                            |
| artifact `install_method`                                    | Valid legacy `install_method` wins; otherwise `updater` → `in_app_updater`, all other kinds → `external_installer`.                                                                                                                                                                                                                                                                                                                         |
| artifact `ready`                                             | Only public artifacts successfully staged in the assets service become `ready=true`; private artifacts, `--skip-assets`, non-http(s) URLs and unstaged artifacts stay `ready=false`.                                                                                                                                                                                                                                                        |
| rollout plans                                                | For each channel on the version and each distinct `(platform, package_kind)` over public artifacts whose `kind != "updater"`: `normal_rate_bp=10000`, `priority_rate_bp=10000`, `paused=false`, fresh 32-char salt.                                                                                                                                                                                                                         |
| audit row                                                    | `operator="legacy-import"`, `action="import_legacy"`, version, primary channel, reason `legacy import from <origin>`, `request_id="import-legacy:<timestamp>"`.                                                                                                                                                                                                                                                                             |

### Staging, idempotency and rollback

- Before staging, the command checks existing versions by exact version and
  SemVer core. Existing versions go straight to the store's classification
  path without calling the assets service or fetching signature files, so
  idempotent re-runs never re-stage artifacts.
- Detached signature files are fetched after the existing-version check and
  before staging; a signature fetch or validation failure fails that version
  without writing the database or calling the assets stage API. With
  `--skip-assets` neither signature downloads nor staging run (metadata-only
  import; artifacts remain `ready=false` with `signature_filename` preserved).
- Staging sends only public artifacts whose `source_url` is `http`/`https`:
  `POST {assets-internal-url}/internal/releases/{version}/stage` with the
  service bearer token and `{release_tag, release_id, channels, artifacts:[{filename, url, size_bytes, sha256, signature_filename, signature}]}`.
  Returned stored `sha256`/`size_bytes` values overwrite the mapped values
  (filling missing legacy values) and mark those artifacts `ready=true`. A
  staging failure records the version as `failed`, writes nothing to the
  database for it, and leaves any already staged files as ordinary harmless
  assets for the retry.
- `Store.ImportLegacyVersion` performs the version, channel associations,
  artifacts, plans and audit insert in one transaction (and seeds the standard
  channels). It validates the SemVer core is absent before inserting. If the
  version already exists:
  - identical material data → `exists` (idempotent no-op; no audit/plan/asset
    changes);
  - existing `revoked` version and legacy `published` → `exists` with reason
    `revoked_exists`; the version is never resurrected;
  - different material data (status, metadata, channels, artifacts or
    revocation fields) → `conflict` with reason and no mutation.
    Comparison ignores staging-only fields (`artifact.id`, `artifact.ready`, and
    a missing legacy `sha256`/`size_bytes` that staging filled), ignores an
    omitted incoming inline `signature` (detached files are fetched only for
    new versions) and ignores timestamps for idempotency when legacy omitted
    them.
- Mapping errors, stage failures, store errors and conflicts never leave a
  partial version row. The command continues with remaining versions and exits
  non-zero.

### Output summary

`import-legacy` prints one JSON object to stdout:

```json
{
  "legacy_origin": "https://update.axlmc.org",
  "dry_run": false,
  "fetched": 3,
  "imported": 1,
  "skipped": 1,
  "failed": 1,
  "versions": [
    { "version": "1.9.4", "action": "imported" },
    { "version": "1.9.3", "action": "exists" },
    {
      "version": "2.0.0-beta.1",
      "action": "conflict",
      "reason": "existing version differs: artifacts"
    }
  ]
}
```

Actions are `imported`, `exists`, `skipped`, `conflict` or `failed`
(with optional `reason`). `imported` counts writes (or planned writes in
`--dry-run`), `skipped` counts `skipped` + `exists`, and `failed` counts
`failed` + `conflict`. Exit code is `0` only when there are no failed or
conflict entries, otherwise `1`.

## Tests

```bash
cd apps/updates
go vet ./...
go test -race -count=1 ./...
go build ./...
```

Tests use `MemoryStore`, `httptest` fakes for GitHub assets and the assets
service, and run without network access. PostgreSQL integration tests in
`internal/store` skip unless `TEST_DATABASE_URL` is set; when set they apply
all embedded migrations (including `00002_release_tasks.sql`) and exercise the
PostgreSQL store.
