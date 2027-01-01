<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Announcements service

Bun 1.5 + Elysia 1.4 service that owns announcement authoring, publication and
delivery for Axolotl Launcher v1 (legacy AxoAdmin contract) and Project-Sundial
(v1 contract). The authoritative wire shapes live in
`packages/contracts/spec/announcements.v1.yaml`.

Announcements are authored through the admin API (`/v1/admin/announcements*`);
AxoAdmin calls it server-side.

The service exposes:

- `GET /api/public/announcements` — legacy compatibility surface for launcher
  v1 (`parseAnnouncements` constraints, AxoAdmin cache headers).
- `GET /v1/announcements` — context-targeted announcement delivery with server
  side translation fallback, sanitized Markdown rendering and ETag/304 support.
- `/v1/admin/announcements*` — bearer/OIDC-protected authoring API with
  optimistic concurrency (`If-Match`), lifecycle transitions and audit records.
- `/healthz`, `/readyz`, `/metrics`, `/openapi` — provided by
  `@axl-cloud/service-kit`.

## Environment

Configuration is loaded and validated at startup (`src/config.ts`); errors name
the offending variable and never echo values.

| Variable                 | Required | Default | Description                                                                                                                    |
| ------------------------ | -------- | ------- | ------------------------------------------------------------------------------------------------------------------------------ |
| `PORT`                   | no       | `8081`  | TCP listen port (1–65535). The service always binds `0.0.0.0`.                                                                 |
| `DATABASE_URL`           | no       | —       | Postgres URL. When empty the service uses the in-memory repository and logs a warning.                                         |
| `ADMIN_TOKEN`            | no       | —       | Static bearer token fallback for `/v1/admin/*`. When neither this nor OIDC is set these routes return `503 auth_unconfigured`. |
| `OIDC_ISSUER`            | no       | —       | Exact OIDC `iss` value. Required when any `OIDC_*` variable is set.                                                            |
| `OIDC_AUDIENCE`          | no       | —       | Expected OIDC `aud` value. Required when any `OIDC_*` variable is set.                                                         |
| `OIDC_JWKS_URL`          | no       | —       | Explicit JWKS URL; when empty `${OIDC_ISSUER}/.well-known/openid-configuration` is discovered and cached.                      |
| `OIDC_ROLE_CLAIM`        | no       | `roles` | Claim carrying role names (array of strings or space/comma-separated string).                                                  |
| `OIDC_ROLE_MAP`          | no       | —       | JSON object mapping IdP role names to a local role or array of local roles; unmapped roles pass through.                       |
| `OIDC_DEFAULT_ROLES`     | no       | —       | Comma-separated roles granted to every authenticated OIDC identity.                                                            |
| `UPDATES_INTERNAL_URL`   | no       | —       | Base URL of the updates service internal resolver. Required for `recommended_version_range` targeting.                         |
| `UPDATES_INTERNAL_TOKEN` | no       | —       | Optional bearer token sent to the updates resolver as `Authorization: Bearer <token>`.                                         |
| `LOG_LEVEL`              | no       | `info`  | `debug`, `info`, `warn` or `error`.                                                                                            |
| `SERVICE_VERSION`        | no       | `0.1.0` | Version reported by `/healthz`, `/metrics` labels and OpenAPI.                                                                 |

`TEST_DATABASE_URL` is only used by the skipped-by-default Postgres integration
test.

## Endpoints

### `GET /api/public/announcements`

Legacy compatibility endpoint (`version` and `channel=stable|beta` optional).
Only stored `published` announcements inside their visibility window are
considered. `channel` maps `stable -> release`, `beta -> beta`; an announcement
with a `channels` predicate matches only when the mapped channel is included.
When a `version_range` predicate exists, the legacy `version` query parameter
must be present and satisfy it; otherwise the announcement is excluded. Sorted
by priority (`critical > high > normal > low`) then `published_at` descending,
capped at 200 entries.

Returns `{"announcements":[LegacyAnnouncement...]}` using the default-language
translation. `target_version` is the exact version when `targeting.version_range`
is an exact version, otherwise `null`; `target_channel` is `stable` when the
channels target only `release`, `beta` when only `beta`, otherwise `null`. A
`null` presentation type projects to `notification` for legacy clients, and
`published_at`/`starts_at` fall back to `created_at` when absent.

Headers: `Cache-Control: public, max-age=7200, s-maxage=7200,
stale-while-revalidate=86400`, `Cloudflare-CDN-Cache-Control: public,
max-age=7200`, `CDN-Cache-Control: public, max-age=7200`,
`Access-Control-Allow-Origin: *`, plus a strong `ETag` and `If-None-Match` →
`304`.

### `GET /v1/announcements`

Query parameters: `version` (required SemVer), `channel` (required
`release|stable|beta|canary`; `stable` normalizes to `release`), optional
`platform`, `package_kind`, `install_id`, `lang` (default `zh-CN`) and
`priority=true|false`. Missing or invalid client context returns `400` with
code `invalid_client_context`; malformed `lang`/`priority` return `400`
`validation_failed`.

Targeting is evaluated against active published announcements: `all: true`
matches everyone; otherwise every present predicate (`channels`,
`version_range`, `platforms`, `package_kinds`, `recommended_version_range`)
must match. When any remaining candidate has `recommended_version_range`, the
service resolves the recommended version once per request through the injected
`RecommendedVersionResolver`. If resolution fails or returns `null`, only
announcements with a recommended-version predicate are excluded; all others are
served. `priority=true` restricts delivery to `high`/`critical` priority.

Translations resolve by exact `lang`, then case-insensitive match, then
`default_lang`, then the first translation. `resolved.content_html` is rendered
from the supported safe Markdown subset (no raw HTML), and `resolved.links`
contains deduplicated http(s) links with their hostname domains. The response
uses the contract `AnnouncementList` shape (`translations` carry the full
contract `Translation` fields). Sorted by priority descending, then
`published_at` descending, capped at 200 entries.

Headers: `Cache-Control: public, max-age=60, s-maxage=300,
stale-while-revalidate=600`, `Access-Control-Allow-Origin: *`, strong `ETag`
over the response body and `If-None-Match` → `304`.

### Admin API (`/v1/admin/announcements`)

All routes require `Authorization: Bearer <token>`. The token may be the static
`ADMIN_TOKEN` (constant-time check, full access, audit actor from
`X-Axl-Operator` or `admin`) or an OIDC/Access JWT verified against
`OIDC_ISSUER`/`OIDC_AUDIENCE` and the configured or discovered JWKS. OIDC
tokens must carry the `announcement` role (or the wildcard `admin` role); roles
come from `OIDC_ROLE_CLAIM` (default `roles`), are mapped through
`OIDC_ROLE_MAP`, and are merged with `OIDC_DEFAULT_ROLES`. Invalid credentials
return `401 unauthorized`; valid tokens lacking the role return `403
forbidden`; when neither `ADMIN_TOKEN` nor OIDC is configured routes return
`503 auth_unconfigured`. Successful admin responses include `Cache-Control:
no-store`; single-resource and mutation responses carry `ETag: "<revision>"`.

| Method   | Path                                    | Behavior                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| -------- | --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET`    | `/v1/admin/announcements`               | Cursor-paginated `AnnouncementPage` `{ items, next_cursor }`. Filters: `status` (`draft\|scheduled\|active\|expired\|withdrawn`), `lang`, `version`; `limit` 1–100 (default 20 in the contract), opaque `cursor`. Stable order: `created_at DESC, id DESC`.                                                                                                                                                                                      |
| `POST`   | `/v1/admin/announcements`               | Creates a `draft` (`revision=1`, `notify_revision=1`) with `201`. `notify_on_edit` is accepted but ignored on create.                                                                                                                                                                                                                                                                                                                            |
| `GET`    | `/v1/admin/announcements/{id}`          | Returns the full contract `Announcement` document, including computed status and resolved default-language content.                                                                                                                                                                                                                                                                                                                              |
| `PATCH`  | `/v1/admin/announcements/{id}`          | Full replacement of editable fields (`translations`, `placements`, `priority`, `targeting`, optional `type`/`starts_at`/`ends_at`, optional `default_lang`). Requires `If-Match` (`N`, `"N"` or `W/"N"`). Missing/malformed → `400 if_match_required`; stale → `409 revision_conflict` with `details.current_revision`. Increments `revision`; increments `notify_revision` only when `notify_on_edit` is `true` on an already published record. |
| `DELETE` | `/v1/admin/announcements/{id}`          | Deletes drafts only (`204`); published/withdrawn → `409 announcement_not_draft`; missing → `404`. `If-Match` is validated when supplied.                                                                                                                                                                                                                                                                                                         |
| `POST`   | `/v1/admin/announcements/{id}/publish`  | Draft → `published` (wire status `scheduled` when `starts_at` is in the future, otherwise `active`), sets `published_at` if unset, increments `revision`. Non-draft → `409 announcement_not_draft`. Optional `If-Match` is validated when supplied.                                                                                                                                                                                              |
| `POST`   | `/v1/admin/announcements/{id}/withdraw` | `published` → `withdrawn`, sets `ends_at = coalesce(ends_at, now)`, increments `revision`. Already withdrawn is an idempotent `200` no-op; draft → `409 announcement_not_published`. Optional `If-Match` is validated when supplied.                                                                                                                                                                                                             |

Stored statuses are `draft`, `published` and `withdrawn`. Wire status projects
`published` to `scheduled` / `active` / `expired` from `starts_at`/`ends_at` at
request time. `revision` is bumped by content replacements, publish and
withdraw; `notify_revision` is independent and stable for clients' read state.

Audit actor selection: for OIDC-authenticated requests, the token's `email`
(falling back to `sub`) is always used and `X-Axl-Operator` / body `operator`
are ignored. For the static `ADMIN_TOKEN`, the `X-Axl-Operator` header, else
the optional top-level `operator` body helper (stripped before strict document
validation), else `admin`. Unknown body fields are always rejected with `400
validation_failed`.
Every mutating operation writes an `announcement_audit` row with `action`,
`actor`, `before`/`after` snapshots, `request_id` (`X-Request-ID`) and
`created_at`. There is no public audit-list route (not defined by the
contract); `AnnouncementRepository.listAudit()` is available for tests and
future admin tooling.

Shared error envelope: `{"error":{"code","message","request_id"}}`. Error codes
used here include `validation_failed`, `invalid_client_context`,
`if_match_required`, `revision_conflict`, `announcement_not_draft`,
`announcement_not_published`, `not_found`, `unauthorized`, `forbidden` and
`auth_unconfigured`.

### OIDC and Cloudflare Access

Configure `OIDC_ISSUER`, `OIDC_AUDIENCE` and either `OIDC_JWKS_URL` or discovery
to accept OIDC bearer tokens alongside `ADMIN_TOKEN`. Accepted JWT algorithms
are `RS256`, `RS384`, `RS512`, `ES256`, `ES384` and `EdDSA`; `none` and HMAC
tokens are rejected.

Cloudflare Access example:

```dotenv
OIDC_ISSUER=https://<team>.cloudflareaccess.com
OIDC_JWKS_URL=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs
OIDC_AUDIENCE=<Access application AUD tag>
# Either grant the role to every authenticated Access user:
OIDC_DEFAULT_ROLES=announcement
# or map an Access role/group claim:
# OIDC_ROLE_CLAIM=roles
# OIDC_ROLE_MAP={"announcement-editors":"announcement"}
```

AxoAdmin should forward the operator's Access JWT as `Authorization: Bearer
<token>` (for example from `Cf-Access-Jwt-Assertion`) so audit records capture
the operator's email, or use the static `ADMIN_TOKEN` service token when acting
without a user identity. Keep `ADMIN_TOKEN` configured as a fallback if service
callers still rely on it; when an OIDC identity is present, `X-Axl-Operator`
and body `operator` are ignored.

### Validation summary

- `translations` non-empty; `default_lang` defaults to `zh-CN` and must exist
  among translations; language tags match `^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`
  (2–35 chars) and are unique case-insensitively.
- Per translation: `title` trimmed 1–120; `summary` trimmed ≤300 (empty → null);
  `content_markdown` trimmed 1–20000; `action_label` ≤80 and `action_url`
  absolute `http(s)` ≤2048 both present or both absent; URLs reject embedded
  credentials and fragments (legacy client constraint).
- `placements` non-empty unique subset of `banner`/`list`; `priority` enum;
  optional `type` enum or null.
- `targeting`: `all` boolean (not combinable with other predicates) or
  predicates — `channels` unique subset of `release|stable|beta|canary`
  (`stable` → `release`), SemVer `version_range` ≤256, `platforms` subset of
  `windows|linux|darwin`, non-empty `package_kinds` strings ≤32,
  `recommended_version_range` SemVer range ≤256. An empty targeting object
  matches everyone.
- `starts_at`/`ends_at` RFC 3339 date-time with explicit offset (or null);
  `ends_at > starts_at` when both are present.
- Unknown fields at any level are rejected with `400 validation_failed`.

The in-repo SemVer parser/evaluator (`src/semver.ts`) supports strict
`major.minor.patch[-prerelease][+build]`, precedence ignoring build metadata,
comparators `= > >= < <=`, whitespace AND, `||` OR, `*`, caret and tilde.

### Safe Markdown

`src/markdown.ts` renders: headings, paragraphs, line breaks, bold, italic,
inline code, fenced code blocks, blockquotes, ordered/unordered lists, links,
images and http/https autolinks (angle-bracket and bare URLs). All text and
attributes are HTML-escaped; raw HTML is never passed through. Link and image
URLs must be absolute http(s) URLs without credentials; `javascript:`, `data:`,
`ftp:`, credential-bearing URLs and malformed URLs are rendered as plain text
and excluded from `resolved.links`. Links are deduplicated by URL and include
`domain` (hostname) and an optional visible `label`.

## Data model and migrations

All objects live in schema `announcements` (SQL files are under
`src/migrations/*.sql`):

- `announcements.announcements`: `id uuid PRIMARY KEY DEFAULT gen_random_uuid()`,
  stored `status` (`draft|published|withdrawn`), `revision`, `notify_revision`,
  `placements jsonb`, `priority`, nullable legacy `type`, `default_lang`,
  `targeting jsonb`, `starts_at`, `ends_at`, `published_at`, `created_at`,
  `updated_at`, plus a window check constraint.
- `announcements.announcement_translations`: `(announcement_id, lang)` primary
  key, cascade delete, `title`, nullable `summary`/`action_label`/`action_url`,
  `content_markdown`.
- `announcements.announcement_audit`: `id bigserial`, nullable
  `announcement_id`, `action`, `actor`, `before`/`after jsonb`, `request_id`,
  `created_at`.
- `announcements.schema_migrations`: migration version tracking, created and
  managed by the runner.

`runMigrations(databaseUrl)` (and the CLI `src/migrate.ts`) reads sorted SQL
files, takes a transaction-scoped `pg_advisory_xact_lock`, creates the schema
and `schema_migrations` table when absent, records each applied filename and
commits atomically. It is idempotent and safe to run concurrently.

Repositories implement `AnnouncementRepository` (`src/repository.ts`):
`MemoryRepository` (tests/dev, clones records in/out) and `PostgresRepository`
(transactions with `SELECT ... FOR UPDATE` for atomic optimistic-concurrency
mutations and audit inserts).

## Updates resolver internal contract

For `targeting.recommended_version_range`, the service calls the updates
service internal endpoint through `HttpRecommendedVersionResolver`:

```http
POST {UPDATES_INTERNAL_URL}/internal/resolve
Authorization: Bearer <UPDATES_INTERNAL_TOKEN>   # only when configured
Content-Type: application/json

{
  "version": "1.9.4",
  "channel": "release",
  "platform": "windows",
  "package_kind": "installer",
  "install_id": "anonymous-id",
  "priority": false
}
```

Expected `200` response:

```json
{ "recommended": { "version": "1.10.0" } }
```

or `{ "recommended": null }` when no update is recommended. The client uses a
2 s timeout, validates that `recommended.version` is SemVer, and caches both
successful and failed resolutions for 30 s in memory keyed by the full request
context (bounded cache). Any HTTP error, timeout, malformed payload or thrown
resolver error is treated as "resolver unavailable" so announcements with a
`recommended_version_range` predicate are excluded while all other
announcements continue to be served. Tests inject a fake `RecommendedVersionResolver`.

## Scripts

Run from `apps/announcements`:

- `bun run dev` — start the service from `src/index.ts` (loads config, runs
  migrations when `DATABASE_URL` is set, starts on `0.0.0.0:$PORT` with graceful
  shutdown).
- `bun run build` — bundle `src/index.ts` to `dist/index.js` with Bun.
- `bun run lint` / `bun run typecheck` / `bun run test` / `bun run check`.
- `bun run db:migrate` — apply migrations standalone; requires `DATABASE_URL`.

Postgres integration tests run only when `TEST_DATABASE_URL` is set; otherwise
they are skipped while the rest of `bun test` remains fast and deterministic.
