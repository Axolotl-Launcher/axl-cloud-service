<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Announcements service

Bun 1.5 + Elysia 1.4 service that owns announcement authoring, publication and
delivery for Axolotl Launcher v1 (legacy AxoAdmin contract) and Project-Sundial
(v1 contract). The authoritative wire shapes live in
`packages/contracts/spec/announcements.v1.yaml`.

The service exposes:

- `GET /api/public/announcements` — legacy compatibility surface for launcher
  v1 (`parseAnnouncements` constraints, AxoAdmin cache headers).
- `GET /v1/announcements` — context-targeted announcement delivery with server
  side translation fallback, sanitized Markdown rendering and ETag/304 support.
- `/v1/admin/announcements*` — bearer-protected authoring API with optimistic
  concurrency (`If-Match`), lifecycle transitions and audit records.
- `/healthz`, `/readyz`, `/metrics`, `/openapi` — provided by
  `@axl-cloud/service-kit`.

## Environment

Configuration is loaded and validated at startup (`src/config.ts`); errors name
the offending variable and never echo values.

| Variable                   | Required | Default            | Description                                                                                                       |
| -------------------------- | -------- | ------------------ | ----------------------------------------------------------------------------------------------------------------- |
| `PORT`                     | no       | `8081`             | TCP listen port (1–65535). The service always binds `0.0.0.0`.                                                    |
| `DATABASE_URL`             | no       | —                  | Postgres URL. When empty the service uses the in-memory repository and logs a warning.                            |
| `ADMIN_TOKEN`              | no       | —                  | Bearer token for `/v1/admin/*` and `/internal/oxynote/*`. When empty these routes return `503 auth_unconfigured`. |
| `UPDATES_INTERNAL_URL`     | no       | —                  | Base URL of the updates service internal resolver. Required for `recommended_version_range` targeting.            |
| `UPDATES_INTERNAL_TOKEN`   | no       | —                  | Optional bearer token sent to the updates resolver as `Authorization: Bearer <token>`.                            |
| `LOG_LEVEL`                | no       | `info`             | `debug`, `info`, `warn` or `error`.                                                                               |
| `SERVICE_VERSION`          | no       | `0.1.0`            | Version reported by `/healthz`, `/metrics` labels and OpenAPI.                                                    |
| `OXYNOTE_MCP_URL`          | no       | —                  | Oxynote MCP endpoint (for example `http://127.0.0.1:8080/core/api/mcp`). Sync is disabled when empty.             |
| `OXYNOTE_MCP_TOKEN`        | see note | —                  | Bearer token for the Oxynote MCP endpoint. Required (validated at startup) when `OXYNOTE_MCP_URL` is set.         |
| `OXYNOTE_ANNOUNCEMENT_TAG` | no       | `axl-announcement` | Exact tag name that marks a document for announcement sync.                                                       |
| `OXYNOTE_SYNC_INTERVAL`    | no       | `60s`              | Periodic sync interval: integer seconds, `Ns`, `Nm` or `Nh`; `0` disables periodic scheduling.                    |
| `OXYNOTE_SYNC_ON_START`    | no       | `true`             | When sync is configured, run one asynchronous sync right after startup.                                           |
| `OXYNOTE_SYNC_TIMEOUT`     | no       | `20s`              | Timeout for each MCP request: integer seconds, `Nms`, `Ns`, `Nm` or `Nh`.                                         |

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
contract `Translation` fields; `source`/`source_ref` are internal and not part
of the wire schema). Sorted by priority descending, then `published_at`
descending, capped at 200 entries.

Headers: `Cache-Control: public, max-age=60, s-maxage=300,
stale-while-revalidate=600`, `Access-Control-Allow-Origin: *`, strong `ETag`
over the response body and `If-None-Match` → `304`.

### Oxynote sync internal endpoints

Protected by `ADMIN_TOKEN` (same constant-time bearer guard as the admin API;
`503 auth_unconfigured` when the token is unset):

- `POST /internal/oxynote/sync` — runs one sync synchronously and returns the
  run summary (`200`), even when the run is fatal (`ok: false`). A concurrent
  trigger returns `409 sync_in_progress`; when Oxynote is not configured the
  endpoint returns `503 oxynote_sync_disabled`.
- `GET /internal/oxynote/status` — returns
  `{enabled, interval_seconds, tag, last_run, running}`. Credentials and the MCP
  URL are never exposed.

### Admin API (`/v1/admin/announcements`)

All routes require `Authorization: Bearer <ADMIN_TOKEN>` (constant-time check
via service-kit; `503 auth_unconfigured` when the token is unset, `401
unauthorized` otherwise). Successful admin responses include
`Cache-Control: no-store`; single-resource and mutation responses carry
`ETag: "<revision>"`.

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

Audit actor selection: `X-Axl-Operator` header, else the optional top-level
`operator` body helper (stripped before strict document validation), else
`admin`. Unknown body fields are always rejected with `400 validation_failed`.
Every mutating operation writes an `announcement_audit` row with `action`,
`actor`, `before`/`after` snapshots, `request_id` (`X-Request-ID`) and
`created_at`. There is no public audit-list route (not defined by the
contract); `AnnouncementRepository.listAudit()` is available for tests and
future admin tooling.

Shared error envelope: `{"error":{"code","message","request_id"}}`. Error codes
used here include `validation_failed`, `invalid_client_context`,
`if_match_required`, `revision_conflict`, `announcement_not_draft`,
`announcement_not_published`, `not_found`, `unauthorized` and
`auth_unconfigured`.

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
  `targeting jsonb`, `starts_at`, `ends_at`, `published_at`, `source`
  (`native|oxynote`), nullable `source_ref` (unique partial index when not
  null), `created_at`, `updated_at`, plus a window check constraint.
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
`MemoryRepository` (tests/dev, clones records in/out and enforces unique
`source_ref`) and `PostgresRepository` (transactions with `SELECT ... FOR
UPDATE` for atomic optimistic-concurrency mutations and audit inserts).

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

## Oxynote sync

Approved Oxynote documents are pulled into announcements with
`source = 'oxynote'` and `source_ref = 'oxynote:<key>'`. Native records
(`source = 'native'`, created through the admin API) are never modified or
withdrawn by the sync. The sync can run periodically, on startup, on demand via
`POST /internal/oxynote/sync`, or from the CLI (`bun run oxynote:sync`).

### MCP client

`src/oxynote-client.ts` is a small JSON-RPC 2.0 client for Oxynote's streamable
HTTP MCP endpoint:

- `POST {OXYNOTE_MCP_URL}` with `Authorization: Bearer <OXYNOTE_MCP_TOKEN>`,
  `Content-Type: application/json` and
  `Accept: application/json, text/event-stream`.
- Request body: `{"jsonrpc":"2.0","id":N,"method":"tools/call","params":{"name":...,"arguments":{...}}}`.
- Responses may be SSE (`event: message` / `data: ...`; multiple data lines and
  multiple events are supported) or plain JSON. The JSON-RPC object with the
  matching `id` is used; JSON-RPC errors and MCP tool `isError` results throw.
- Tool result payloads are read from `result.content[0].text` and parsed as
  JSON.
- `list_documents` is called with `{}` and recursively flattens `children`.
  `get_document` is called with `{document_id, branch_id}`.
- Non-2xx responses throw a clear error including the HTTP status (never the
  token). Each request uses `OXYNOTE_SYNC_TIMEOUT` (default 20 s).

### Approval workflow and document selection

The Oxynote approval flow is draft branches → review → merge into the default
branch. The worker only reads the branch whose `branches[].default === true`;
documents without a default branch are skipped. Only content from that default
branch is treated as approved and synced.

`list_documents` is used to discover documents and their default branch;
`get_document` is then fetched for each document that has a default branch. A
document is tagged when `get_document.tags` contains a tag whose `name` is
exactly `OXYNOTE_ANNOUNCEMENT_TAG` (default `axl-announcement`). Untagged
documents are counted as scanned but otherwise ignored.

### Metadata block convention

The first top-level block of the content XML must be
`<pre language="axl-announcement">` containing a JSON object. It is removed
from the Markdown body. `language="json"` and other languages are rejected
strictly.

Metadata fields:

| Field                         | Requirement                                                                                                         |
| ----------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| `key`                         | Required, shared identity: `^[a-z0-9][a-z0-9-]{0,63}$`; target `source_ref` is `oxynote:<key>`.                     |
| `lang`                        | Optional translation language, default `zh-CN` (BCP 47-like).                                                       |
| `default_lang`                | Optional shared fallback language; if omitted, the first document's `lang` (or `zh-CN`) is used; must exist.        |
| `placements`                  | Required shared non-empty unique subset of `banner`, `list`.                                                        |
| `priority`                    | Required shared enum `low`, `normal`, `high`, `critical`.                                                           |
| `type`                        | Optional shared enum `modal`, `notification`, or `null`.                                                            |
| `targeting`                   | Required shared targeting object (same validation as `AnnouncementWrite`).                                          |
| `starts_at` / `ends_at`       | Optional shared RFC 3339 date-times or `null`; `ends_at` must be after `starts_at`.                                 |
| `notify_on_edit`              | Optional boolean, default `false`; effective per group as the OR across variants.                                   |
| `summary`                     | Optional per-translation summary.                                                                                   |
| `action_label` / `action_url` | Optional per-translation action pair; must be both present or both absent; URL must be http(s) without credentials. |

Translation `title` is the Oxynote document name. Documents are grouped by
metadata `key`; each document in a group is one language variant. Shared fields
are compared after normalization; differing shared fields reject the group with
`metadata_mismatch`. Duplicate languages within a group reject with
`duplicate_lang`. Unknown metadata fields reject with `invalid_metadata`. The
assembled group is validated with the same `validateAnnouncementWrite` rules as
native records (title ≤ 120, summary ≤ 300, content ≤ 20000, etc.); failures
reject the group with `validation_failed` details. A rejected group leaves any
existing synced record unchanged and prevents its withdrawal.

### Content XML → Markdown

`src/oxynote-content.ts` implements a dependency-free XML parser and the
supported conversion subset:

- Inline marks: `<b>` → `**x**`, `<i>` → `*x*`, `<s>` → `~~x~~`, `<u>` →
  plain `x` (no underline in announcement Markdown), `<code>` → inline code,
  `<a href>` → `[text](href)` (absolute http/https only, else
  `unsupported_link`), `<img src alt>` → `![alt](src)` (absolute http/https
  only, else `unsupported_image`). Entities (`&amp;`, `&lt;`, `&gt;`,
  `&quot;`, numeric references) are decoded; text outside code blocks is
  escaped with `&amp;`, `&lt;`, `&gt;`.
- Blocks: `<p>`, `<h1>`–`<h3>`, `<ul>`/`<ol start>`/`<li>` (nested blocks are
  indented under the list item), `<blockquote>`/`<callout>` (`> ` prefixes;
  callout icon is ignored and content is kept), `<table>`/`<tr>`/`<td>` (first
  row is the header; GitHub Markdown table; `|` escaped), `<pre language>` and
  `<mermaid>` (fenced code blocks; raw text is preserved, dynamic fence size
  handles embedded backticks), `<hr/>`, top-level `<img>`.
- `<tasks>`/`<task>` are converted to plain `- ` list items (the announcement
  renderer has no task-list checkbox support; `checked` is ignored).
- `<grid>`, `<metrics>`, `<logs>`, `<split_doc>`, `<figma>` and any unknown
  element reject the whole document with `unsupported_block` naming the tag
  (including Oxynote's live `split_doc` layout). Malformed XML rejects with
  `invalid_content_xml`. Malformed metadata rejects with `invalid_metadata`.
- Code blocks (`<pre>`, `<mermaid>`) accept raw text between their tags, so
  angle brackets do not need extra XML escaping there; entities are still
  decoded.

### Change detection, notifications and withdrawal

For each valid group the sync compares normalized desired fields (`placements`,
`priority`, `type`, `targeting`, `starts_at`, `ends_at`, `default_lang`,
`translations` including title/summary/content_markdown/action fields) with the
existing record found by `source_ref`:

- **New** → stored as `published` with `revision = 1`, `notify_revision = 1`,
  `published_at = now`, and a `create` audit row.
- **Unchanged** (published and all fields equal) → action `unchanged`, no write
  and no audit row.
- **Changed** → `revision` increments and the record is saved as `published`
  (a previously withdrawn record is republished with the same id and preserved
  `published_at`). `notify_revision` increments when `notify_on_edit` is `true`
  for the group OR a material change occurred: priority, type, placements,
  targeting, schedule windows, translation titles, action label/url, or added /
  removed languages. Pure body or summary edits (and `default_lang`-only edits)
  with `notify_on_edit = false` bump `revision` only. Audit action is `update`.
- **Withdrawal** → existing `source = 'oxynote'` records (status not already
  `withdrawn`) whose key is absent from all tagged groups (document removed,
  untagged, or default branch gone) are withdrawn using the regular withdraw
  semantics (`ends_at = coalesce(ends_at, now)`, revision bump, `withdraw`
  audit). If a tagged document is too malformed to expose a metadata key, the
  run skips withdrawals rather than risk withdrawing the wrong record.
- Audit actor is `oxynote-sync`; `request_id` is
  `oxynote-sync:<started_at ISO timestamp>`.

Each run produces a summary:

```json
{
  "started_at": "…",
  "finished_at": "…",
  "ok": true,
  "documents_scanned": 3,
  "tagged_documents": 2,
  "groups": [
    { "key": "welcome", "action": "created", "announcement_id": "…", "revision": 1 },
    {
      "key": "bad",
      "action": "rejected",
      "errors": [{ "document_id": "…", "code": "validation_failed", "message": "…" }]
    }
  ],
  "counts": { "created": 1, "updated": 0, "unchanged": 0, "withdrawn": 0, "rejected": 1 }
}
```

Group actions are `created`, `updated`, `unchanged`, `withdrawn` and
`rejected`. Fatal errors (MCP unreachable/auth/timeout, malformed MCP protocol)
return `ok: false` with `error: {code, message}` and mutate nothing; list and
document fetch failures happen before any write/withdraw. Only one run can be
active at a time (`409 sync_in_progress` for concurrent triggers). The last run
summary and `running` flag live in memory per process.

### Scheduling, status and CLI

- In `src/index.ts`, when `OXYNOTE_MCP_URL` + `OXYNOTE_MCP_TOKEN` are
  configured the service constructs the MCP client and runner. With
  `OXYNOTE_SYNC_ON_START=true` (default) it starts one asynchronous run after
  listen; with `OXYNOTE_SYNC_INTERVAL` > 0 it schedules an unref'd interval
  timer that is cleared on graceful shutdown. Completed summaries are logged at
  `info` level (`oxynote_sync_run`) and fatal failures at `error` level
  (`oxynote_sync_failed`); thrown trigger errors are logged at `error`.
- `bun run oxynote:sync` (`src/oxynote-cli.ts`) loads config, requires the
  Oxynote URL/token, connects to Postgres (running migrations) when
  `DATABASE_URL` is set or an in-memory repository otherwise, runs one sync,
  prints the JSON summary to stdout and exits `0` for a completed run (even
  with rejected groups) or `1` for a fatal error / invalid config. The
  in-memory mode is intended for dry-run-style testing.
- There is no `--dry-run` flag in this iteration.

### Limitations and follow-ups

- OAuth token acquisition/refresh is out of scope; the worker only uses the
  configured bearer token. Expired tokens surface as fatal HTTP 401/403 runs.
- Only default-branch content is read; sync is periodic/on-demand, there are no
  Oxynote publish webhooks.
- Native records are only editable through the admin API and never pushed back
  to Oxynote; Oxynote records are keyed by metadata `key`, not document id.
- Task checkboxes are flattened to plain list items, code/table cells support
  inline content only, and unsupported block layouts reject the whole document.
- The run summary and `running` state are in-memory per service process; a
  multi-replica deployment needs per-record locking (the Postgres repository
  already serializes each `source_ref` save with an advisory lock and row lock)
  and would expose only the local process's last run.

## Scripts

Run from `apps/announcements`:

- `bun run dev` — start the service from `src/index.ts` (loads config, runs
  migrations when `DATABASE_URL` is set, starts on `0.0.0.0:$PORT` with graceful
  shutdown).
- `bun run build` — bundle `src/index.ts` to `dist/index.js` with Bun.
- `bun run lint` / `bun run typecheck` / `bun run test` / `bun run check`.
- `bun run db:migrate` — apply migrations standalone; requires `DATABASE_URL`.
- `bun run oxynote:sync` — run one Oxynote MCP sync and print its JSON summary;
  requires `OXYNOTE_MCP_URL` + `OXYNOTE_MCP_TOKEN` (uses Postgres when
  `DATABASE_URL` is set, otherwise an in-memory repository).

Postgres integration tests run only when `TEST_DATABASE_URL` is set; otherwise
they are skipped while the rest of `bun test` remains fast and deterministic.
