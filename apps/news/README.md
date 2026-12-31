<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# News service (`apps/news`)

Go 1.27 + Echo v5 public read-only distribution service for machine-translated
Minecraft News (first language `zh-CN`). It owns the `news` PostgreSQL schema,
serves cached JSON to the official launcher and the community, and accepts
translations exclusively through its internal publish API from the
`news-pipeline` worker. It never fetches or translates upstream content itself.

Authoritative wire contract: `packages/contracts/spec/news.v1.yaml`.
The service exposes:

- `GET/HEAD /v1/news/feed` — cursor-paginated published news items.
- `GET/HEAD /v1/news/articles/{id}` — localized article, source attribution and
  license notice.
- `GET/HEAD /v1/news/changes` — incremental change feed for cache refresh.
- `POST /internal/articles/publish`, `POST /internal/articles/{id}/withdraw`,
  `POST /internal/articles/{id}/revisions/{revision}/restore`,
  `GET /internal/articles/{id}` — service-token protected write/debug API.
- `GET /healthz`, `GET /readyz` (store ping), `/metrics` on the internal
  listener — provided by `packages/go/servicekit`.
- `GET/HEAD /openapi` — serves the embedded `news.v1.yaml` spec.

## Running

```bash
cd apps/news
# In-memory store (data is not persisted):
go run ./cmd/news

# PostgreSQL (migrations run automatically at startup, or explicitly):
DATABASE_URL=postgres://axl:axl@127.0.0.1:5432/axl_news?sslmode=disable go run ./cmd/news migrate
DATABASE_URL=postgres://axl:axl@127.0.0.1:5432/axl_news?sslmode=disable INTERNAL_SERVICE_TOKEN=secret go run ./cmd/news
```

When working outside the root `go.work`, run Go commands with `GOWORK=off`
from `apps/news`.

### Environment variables

| Variable                 | Default                 | Notes                                                                                                                     |
| ------------------------ | ----------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| `SERVICE_NAME`           | `axl-news`              | servicekit service name (`[A-Za-z0-9._-]`).                                                                               |
| `SERVICE_VERSION`        | empty                   | Build version reported by `/healthz` and logs.                                                                            |
| `NEWS_HTTP_ADDR`         | `:8086`                 | Public listener; takes precedence over `HTTP_ADDR`.                                                                       |
| `HTTP_ADDR`              | `:8086`                 | Fallback when `NEWS_HTTP_ADDR` is unset or blank.                                                                         |
| `INTERNAL_ADDR`          | `:9096`                 | Internal listener serving `/metrics`. Must differ from the public address.                                                |
| `DATABASE_URL`           | empty                   | PostgreSQL DSN. Empty uses the in-memory store and logs a warning; data is not persisted.                                 |
| `INTERNAL_SERVICE_TOKEN` | empty                   | Bearer token for `/internal/*` (constant-time). Empty responds `503 service_auth_unconfigured`.                           |
| `NEWS_DEFAULT_LANG`      | `zh-CN`                 | Default language for publish/withdraw/restore/feed/article/changes. Validated and case-normalized BCP 47-ish tag.         |
| `NEWS_PUBLIC_BASE_URL`   | `https://api.axlmc.org` | Documentation-only public origin for canonical URLs; validated absolute `http(s)` URL, trailing slash trimmed.            |
| `LOG_LEVEL`              | `info`                  | `debug`, `info`, `warn` or `error`.                                                                                       |
| `MAX_BODY_BYTES`         | `8388608`               | servicekit request body limit. The default leaves headroom over the 2 MiB `body_html` cap for JSON escaping and metadata. |
| `REQUEST_TIMEOUT`        | `15s`                   | servicekit request timeout.                                                                                               |
| `TRUSTED_PROXY_CIDRS`    | `127.0.0.0/8,::1/128`   | servicekit trusted proxy ranges for client IP resolution.                                                                 |
| `TEST_DATABASE_URL`      | empty                   | Test-only: enables the PostgreSQL integration test (`go test ./...`).                                                     |

See `.env.example` for a ready-to-copy template. Never hardcode secrets.

## Data model and migrations

Embedded goose migration `internal/store/migrations/00001_init.sql` creates
schema `news` (safe to re-run; `store.Migrate` runs it on startup and via
`go run ./cmd/news migrate`):

- `news.articles` — current row per `(id, lang)`:
  `id`, `lang`, `source_url`, `source_title`, `author` (default `''`),
  `image_url` (nullable), `source_published_at`, `source_hash` (SHA-256 of
  normalized upstream content), `title`, `summary` (default `''`),
  `body_html` (validated translator output), `disclosure`,
  `translation` (`jsonb`: `{kind, provider?, model?, prompt_version?, translated_at}`),
  `revision` (default 1), `status` (`published`/`superseded`/`withdrawn`;
  `superseded` is reserved), `published_at`, `updated_at`, `withdrawn_at`,
  `withdraw_reason`. Primary key `(id, lang)`, id-format check
  `^[A-Za-z0-9][A-Za-z0-9._-]{0,190}$`, and index
  `(lang, status, published_at DESC, id DESC)`.
- `news.article_revisions` — immutable snapshot per `(id, lang, revision)`:
  `title`, `summary`, `body_html`, `source_hash`, `translation`, `status`,
  `created_at`. Every new revision is stored (create, update, withdraw,
  republish and restore), so history can be audited and rolled back.
- `news.news_changes` — append-only change feed:
  `seq bigserial`, `article_id`, `lang`, `revision`, `change_kind`
  (`published`/`updated`/`withdrawn`), `changed_at`; index
  `(lang, changed_at, seq)`.

`MemoryStore` (`internal/store/memory.go`) implements the same `Store`
interface and revision/idempotency rules as `PostgresStore`
(`internal/store/postgres.go`). The shared decision logic lives in
`internal/store/plan.go`. Postgres write transactions take a transaction-scoped
advisory lock keyed by `(id, lang)` and lock the row with `FOR UPDATE` when it
exists, so concurrent publishes of the same article are serialized even on
first insert.

### What `published_at` means

`articles.published_at` is the localized feed publication timestamp used for
`NewsItem.published_at` and feed ordering. On creation (or republishing a
withdrawn article) it is the request's `published_at` when supplied, otherwise
the server clock. Updates to an already-published article preserve the existing
`published_at` so ordering stays stable. The upstream article timestamp is
stored separately in `source_published_at` and returned as
`source.published_at` in `NewsArticle`.

## Internal write API

Mounted on the public HTTP listener under `/internal/*`; the gateway blocks
`/internal/*` from outside. Every internal response carries
`Cache-Control: no-store`. Authentication uses servicekit `ServiceAuth`:
`Authorization: Bearer <INTERNAL_SERVICE_TOKEN>` or
`X-Service-Token: <INTERNAL_SERVICE_TOKEN>`, compared in constant time. Errors
use the shared envelope `{"error":{"code","message","request_id"}}`.

### `POST /internal/articles/publish`

Request body:

```json
{
  "article": {
    "id": "minecraft-net-article-example",
    "lang": "zh-CN",
    "source_url": "https://www.minecraft.net/en-us/article/example",
    "source_title": "Example Source Title",
    "author": "Mojang Studios",
    "image_url": "https://www.minecraft.net/images/example.jpg",
    "source_published_at": "2026-12-30T08:00:00Z",
    "source_hash": "<64 lowercase hex characters>",
    "title": "示例标题",
    "summary": "示例摘要",
    "body_html": "<p>译文正文</p>",
    "disclosure": "optional; defaults to the fixed disclosure below",
    "translation": {
      "kind": "machine",
      "provider": "openai",
      "model": "gpt-5",
      "prompt_version": "prompt-v1",
      "translated_at": "2026-12-31T10:00:00Z"
    },
    "published_at": "2026-12-31T11:00:00Z"
  },
  "change_kind": "updated"
}
```

Validation (all failures return `400` with code `invalid_request`, except
unsafe HTML which returns `400` with code `unsafe_html`):

- `id`: matches `[A-Za-z0-9][A-Za-z0-9._-]{0,190}`.
- `lang`: optional, defaults to `NEWS_DEFAULT_LANG`; validated and normalized
  (for example `zh-cn` becomes `zh-CN`).
- `source_url`: required absolute `http`/`https` URL (max 2048 bytes).
- `source_title`: required non-empty, at most 500 characters.
- `author`: optional, at most 300 characters (default `""`).
- `image_url`: optional; omitted/`null` becomes SQL `NULL`, otherwise must be an
  absolute `http`/`https` URL.
- `source_published_at`: required RFC 3339 date-time.
- `source_hash`: required `^[0-9a-f]{64}$`.
- `title`: required non-empty, at most 300 characters (Unicode code points).
- `summary`: optional, at most 1000 characters (default `""`).
- `body_html`: required non-empty, at most 2 MiB (bytes). It must contain only
  normal article/upstream-extraction tags: `p`, `h1`-`h6`, `ul`, `ol`, `li`,
  `a`, `img`, `blockquote`, `pre`, `code`, `strong`, `em`, `b`, `i`, `u`, `s`,
  `sup`, `sub`, `br`, `hr`, `figure`, `figcaption`, `table`, `caption`,
  `thead`, `tbody`, `tfoot`, `tr`, `td`, `th`, `div`, `span`, `picture`,
  `source`, `iframe`. Rejected as `unsafe_html`: `<script>`, `<style>`, other
  non-allowlisted tags, `on*` event-handler attributes, `srcset`/`srcdoc`/form
  action attributes, any attribute value containing `javascript:`, `data:` or
  `vbscript:` after HTML entity decoding and whitespace/control stripping, and
  `href`/`src` values that are not absolute `http(s)` URLs (`iframe` requires
  `https`).
- `disclosure`: optional; blank/omitted uses the default disclosure; at most
  2000 characters.
- `translation`: required; `kind` must be `"machine"`, optional `provider`
  (≤64), `model` (≤128), `prompt_version` (≤64), required `translated_at`
  RFC 3339.
- `published_at`: optional RFC 3339; honored on create and on republishing a
  withdrawn article, ignored on updates to a published article.
- top-level `change_kind`: optional; only `published` or `updated` are accepted,
  but the server always derives the actual kind from the state transition.

Idempotency and revision rules (`(id, lang)` identity):

| Current state         | `source_hash` | Result                                                                                                                |
| --------------------- | ------------- | --------------------------------------------------------------------------------------------------------------------- |
| No row                | any           | Create revision 1, status `published`, change `published`, `published_at` = provided or now.                          |
| `published`           | same          | No-op: `changed:false`, no revision bump, no snapshot, no change row, no field update.                                |
| `published`           | different     | Revision+1, fields replaced, change `updated`, `published_at` preserved, old snapshot already in `article_revisions`. |
| `withdrawn`           | same          | No-op: `changed:false`, remains `withdrawn` with unchanged revision.                                                  |
| `withdrawn`           | different     | Revision+1, status `published`, change `published`, withdrawal fields cleared, `published_at` = provided or now.      |
| `superseded` reserved | different     | Treated like the published update path.                                                                               |

Success response `200`:

```json
{
  "id": "minecraft-net-article-example",
  "lang": "zh-CN",
  "revision": 2,
  "status": "published",
  "changed": true,
  "change_kind": "updated",
  "published_at": "2026-12-31T11:00:00Z",
  "updated_at": "2027-01-01T12:05:00Z"
}
```

`change_kind` is omitted when `changed` is `false`.

### `POST /internal/articles/{id}/withdraw`

Request body (optional; empty body is treated as `{}`):

```json
{ "lang": "zh-CN", "reason": "内容有误", "revision": 2 }
```

- `lang` optional, defaults to `NEWS_DEFAULT_LANG`.
- `reason` optional, trimmed, at most 1000 characters (blank becomes `NULL`).
- `revision` optional optimistic guard: mismatch with the current revision
  returns `409 revision_conflict` with the current revision in the message.

Behavior:

- Unknown `(id, lang)` → `404 not_found`.
- Already `withdrawn` → idempotent `200` with `changed:false` (no revision bump,
  no change row; the stored `withdrawn_at` is preserved).
- Otherwise status becomes `withdrawn`, `revision+1`, `withdrawn_at = now`,
  `updated_at = now`, `withdraw_reason` recorded, a `withdrawn` snapshot is
  inserted into `article_revisions`, and a `news_changes` row with kind
  `withdrawn` is appended.

Response `200`:

```json
{
  "id": "minecraft-net-article-example",
  "lang": "zh-CN",
  "status": "withdrawn",
  "revision": 3,
  "changed": true,
  "withdrawn_at": "2027-01-01T12:10:00Z",
  "updated_at": "2027-01-01T12:10:00Z"
}
```

Withdrawing bumps the revision (the current row is always the latest revision)
and records the withdrawn snapshot; the content itself remains stored and
auditable. Public feed/article endpoints hide withdrawn items; `/v1/news/changes`
still reports the `withdrawn` entry so consumers can drop cached items.

### `POST /internal/articles/{id}/revisions/{revision}/restore`

Optional rollback endpoint. `lang` can be supplied in an optional JSON body
`{"lang": "zh-CN"}` or as `?lang=zh-CN` (default `NEWS_DEFAULT_LANG`).

- Restores the snapshot content (`title`, `summary`, `body_html`,
  `source_hash`, `translation`) of the requested revision as a **new** revision
  (`current revision + 1`), status `published`, clearing withdrawal fields and
  recording the new snapshot and change row. Source metadata not present in the
  snapshot (`source_url`, `source_title`, `author`, `image_url`,
  `source_published_at`, `disclosure`) and `published_at` stay at the current
  value.
- `change_kind` is `published` when the article was withdrawn, otherwise
  `updated`.
- Restoring the snapshot of the current revision while the article is
  published is a no-op (`changed:false`). Restoring any older revision,
  including a withdrawn snapshot, publishes its content as a new revision.
- Unknown article → `404 not_found`; unknown revision → `404 revision_not_found`.
- Response has the same shape as the publish response, with `200`.

### `GET /internal/articles/{id}?lang=zh-CN`

Service-authenticated troubleshooting endpoint returning the current row
including `source_hash`, `status`, `revision`, `translation`, `withdrawn_at`,
`withdraw_reason` and all content fields. `404 not_found` when absent.

### Error codes

| HTTP | Code                        | Meaning                                               |
| ---- | --------------------------- | ----------------------------------------------------- |
| 400  | `invalid_request`           | Malformed JSON/query parameter or invalid field.      |
| 400  | `unsafe_html`               | `body_html` failed sanitization/allowlist validation. |
| 401  | `unauthorized`              | Missing or wrong service token on `/internal/*`.      |
| 404  | `not_found`                 | Article (or route) not found.                         |
| 404  | `revision_not_found`        | Requested revision snapshot does not exist.           |
| 409  | `revision_conflict`         | Withdraw `revision` did not match the current row.    |
| 413  | `payload_too_large`         | Request body exceeded the configured body limit.      |
| 500  | `internal_error`            | Unexpected store failure (logged server-side).        |
| 503  | `service_auth_unconfigured` | `INTERNAL_SERVICE_TOKEN` is empty.                    |

## Public read API

No authentication. Every public route supports `GET`, `HEAD` and CORS preflight
(`OPTIONS`), sends `Access-Control-Allow-Origin: *` and `X-Request-ID`, and
returns errors in the shared envelope. Only `published` items are visible on
feed and article endpoints.

### `GET /v1/news/feed`

Query parameters:

- `lang` — BCP 47-ish tag (length 2–35), default `NEWS_DEFAULT_LANG` (`zh-CN`),
  case-normalized. A valid but unknown language returns `200` with
  `{"items":[],"next_cursor":null}`. A malformed or empty value returns `400`.
- `limit` — integer `1..50`, default `24`.
- `cursor` — opaque raw-base64url cursor from a previous `next_cursor`
  (encodes `published_at` and `id`), max length 512. An empty `cursor=` is
  treated as absent; malformed cursors return `400`.

Items are ordered `published_at DESC, id DESC` and paginated with the composite
`(published_at, id)` cursor, so ties are stable. Response:

```json
{
  "items": [
    {
      "id": "minecraft-net-article-example",
      "lang": "zh-CN",
      "title": "示例标题",
      "summary": "示例摘要",
      "author": "Mojang Studios",
      "source_url": "https://www.minecraft.net/en-us/article/example",
      "image_url": "https://www.minecraft.net/images/example.jpg",
      "published_at": "2026-12-31T11:00:00Z",
      "updated_at": "2027-01-01T12:05:00Z",
      "revision": 2,
      "translation": {
        "kind": "machine",
        "provider": "openai",
        "model": "gpt-5",
        "prompt_version": "prompt-v1",
        "translated_at": "2026-12-31T10:00:00Z"
      },
      "disclosure": "本译文由机器翻译生成，仅供参考；原文版权归原作者及 Mojang Studios/Microsoft 所有。"
    }
  ],
  "next_cursor": null
}
```

`image_url` is omitted when absent; optional translation fields (`provider`,
`model`, `prompt_version`) are omitted when empty. `NewsItem` has no other
fields (`additionalProperties: false`).

### `GET /v1/news/articles/{id}`

Query: `lang` as above. Returns `200`:

- all `NewsItem` fields,
- `body_html` — the validated translated HTML,
- `source` — `{url, title, published_at}` from `source_url`, `source_title`
  and `source_published_at`,
- `license_notice` — fixed unofficial-translation/attribution notice plus the
  source URL (see below).

Unknown id, malformed id, unpublished language, or a `withdrawn` article returns
`404` envelope `not_found` with `Cache-Control: no-store`.

### `GET /v1/news/changes`

Query parameters:

- `lang` — default `NEWS_DEFAULT_LANG`.
- `since` — **required** RFC 3339 date-time (query is `changed_at > since`,
  strictly after; offsets are accepted).
- `limit` — integer `1..200`, default `50` (per `news.v1.yaml`).

Returns changes ordered by `changed_at ASC, seq ASC`, including `withdrawn`
entries:

```json
{
  "changes": [
    {
      "id": "minecraft-net-article-example",
      "lang": "zh-CN",
      "revision": 3,
      "change_kind": "withdrawn",
      "changed_at": "2027-01-01T12:10:00Z"
    }
  ],
  "next_since": "2027-01-01T12:10:00Z"
}
```

`next_since` is the last returned `changed_at` (UTC RFC 3339), or the echoed
`since` when there are no changes, and is meant to be passed as `since` on the
next poll. Missing/empty/malformed `since` returns `400`.

### Caching, ETag, HEAD and CORS

- Feed (`/v1/news/feed`) and article (`/v1/news/articles/{id}`):
  `Cache-Control: public, max-age=300, s-maxage=3600, stale-while-revalidate=86400`.
- Changes (`/v1/news/changes`):
  `Cache-Control: public, max-age=60, s-maxage=300`.
- `ETag` is a strong SHA-256 hash (quoted hex) over the exact JSON response
  body. `If-None-Match` (strong/weak/list/`*`) returns `304 Not Modified` with
  no body while keeping `ETag`, `Cache-Control` and CORS headers.
- `HEAD` returns the same status and headers (including `ETag` and
  `Content-Length`) with an empty body.
- Error responses on public routes use `Cache-Control: no-store` and no `ETag`.
- CORS: `Access-Control-Allow-Origin: *`, preflight `OPTIONS` answered with
  `204` and `GET, HEAD, OPTIONS`.

## Attribution, disclosure and license notice text

- Default disclosure (stored when `disclosure` is omitted):
  `本译文由机器翻译生成，仅供参考；原文版权归原作者及 Mojang Studios/Microsoft 所有。`
- `license_notice` in `NewsArticle` is the fixed prefix below, then the
  article's `source_url`, a `。`, and the article's `disclosure` text:
  `本文为非官方机器翻译，仅供参考，不代表 Mojang Studios 或 Microsoft 的立场；原文版权归原作者及 Mojang Studios/Microsoft 所有。转载或引用时须注明来源并保留原文链接：`
- Source link, author, original image URL and upstream publication time are
  preserved; original images are never re-hosted. The text is fixed Chinese for
  the first (`zh-CN`) localization.

## Tests and verification

```bash
cd apps/news
GOWORK=off go test -race -count=1 ./...
GOWORK=off go vet ./...
GOWORK=off go build ./...
GOWORK=off gofmt -l .
# Optional PostgreSQL integration test:
TEST_DATABASE_URL=postgres://... GOWORK=off go test -race -run Postgres -count=1 ./internal/store
```

The PostgreSQL integration test is skipped unless `TEST_DATABASE_URL` is set.
API tests use `httptest` + `MemoryStore` with an injectable clock and cover
publish/idempotency/revision/update/restore/withdraw/republish, unsafe HTML and
field validation, auth 401/503, concurrent publish race, feed pagination and
cursor stability, changes filtering/ordering/pagination, ETag/304, HEAD, CORS,
cache headers, error envelopes and `/openapi`.

## Limitations and follow-ups

- **Upstream-compat adapter**: the optional Project-Sundial upstream-shaped
  compatibility layer (search JSON feed + raw article HTML entry so the client
  only changes its parameters, see `docs/compat/legacy-contracts.md` §3) is not
  implemented in this service; only the canonical `/v1/news/*` contract is
  served.
- **Multi-language expansion**: only the pipeline's `zh-CN` translations are
  populated in practice; `lang` is fully generic BCP 47-ish and new languages
  need no schema change, but `license_notice`/`disclosure` defaults are fixed
  Chinese texts.
- **Change feed timestamp ties**: `since` is a timestamp per contract. If more
  changes share the exact same `changed_at` than fit into one `limit` page,
  the next poll starting at `next_since` could skip the remainder at that
  timestamp; a future contract revision with a `seq`-based cursor would make
  this lossless. Server-generated timestamps use full clock precision.
- **`superseded` status**: reserved in the schema/check constraint but not
  produced by the current APIs.
- **`/openapi`**: Go `servicekit` does not currently provide an `/openapi`
  endpoint (unlike the TS service kit), so this service embeds a static copy of
  `packages/contracts/spec/news.v1.yaml` at
  `internal/api/openapi/news.v1.yaml` and serves it at `/openapi`. Replace the
  copy with the servicekit helper once available to avoid contract drift.
- **Query validation code**: all malformed public query parameters use error
  code `invalid_request`.
- **Changes limit**: the wire contract caps `limit` at 200 (default 50); this
  service follows `news.v1.yaml`.
- **Analytics events**: the service does not emit analytics events.
