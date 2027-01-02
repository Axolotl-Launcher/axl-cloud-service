<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# News pipeline (`@axl-cloud/news-pipeline`)

Bun 1.5 + Elysia 1.4 internal worker and ops service that keeps Simplified
Chinese (`zh-CN`) Minecraft News available to the `news` service. It
periodically:

1. fetches the public Mojang Minecraft News search feed,
2. downloads and extracts the main article body (mirroring Project-Sundial
   `news/body.rs`),
3. machine-translates the title, summary and top-level body blocks with a
   versioned prompt and a curated zh-CN glossary,
4. validates the translation structure (block ids, links, images, code blocks,
   length ratio, leftover English),
5. publishes directly (no human review gate) to the `news` service internal
   API with machine-translation metadata and a Chinese disclosure,
6. persists per-article hashes, failures and cost metrics for incremental runs.

It also exposes an internal ops HTTP API (`/internal/*`) and a CLI
(`sync`, `dry-run`, `backfill --max N`, `retranslate <id>`). This service never
talks to the public `/v1/news/*` API and never touches Postgres: the `news`
service owns the article database, and publishing goes exclusively through its
internal API.

> **Attribution / disclosure.** Machine translation is auto-published with
> disclosure, not as official Minecraft content. Every published article
> carries: `"本文由机器翻译自动生成，仅供参考；原文版权归原作者及 Mojang Studios /
> Microsoft 所有，请以原文为准。"` plus `translation.{kind:"machine",
> provider, model, prompt_version, translated_at}`, the original `source_url`,
> `source_title`, `author` and an optional `image_url`.

## Pipeline stages

### 1. Feed fetch (`src/upstream.ts`)

- `GET NEWS_SOURCE_URL` with `Accept: application/json` and a descriptive
  `User-Agent`; page 1 is the recent feed. `page=<n>` is appended as a query
  parameter; at most `NEWS_MAX_PAGES_PER_RUN` (default 1) pages are fetched per
  run, stopping when upstream reports `more = page * 24 < numFound` is false.
- Response shape parsed per Project-Sundial `news.rs`:
  `{result:{results:[{title,description,author,url,image,time}], page, numFound}}`.
  `result`, `results`, `page` and `numFound` are required; `result.page` must
  equal the requested page (`feed_page_mismatch`); more than 24 results in one
  page is an invalid response.
- All entry fields are optional and decoded with the fixed entity set
  (`amp`, `apos`, `quot`, `lt`, `gt`, `nbsp`, `rsquo`, `lsquo`, `mdash`,
  `ndash`, `hellip`, decimal/hex numeric references). Non-string `image` and
  non-integer `time` are ignored. Entries with a missing/invalid URL or a
  blank title are dropped individually; `description`/`author` default to `""`.
- `url` is canonicalized to an allowed article URL without query or fragment.
  The official origin is strict (`https://www.minecraft.net`, no port, no
  credentials, path under `/en-us/article/<slug>` with a non-empty slug). The
  origins of a custom `NEWS_SITE_BASE` or `NEWS_SOURCE_URL` (local development,
  tests, mirrors) are also accepted and only require a non-root path. This is
  the SSRF guard before any article fetch.
- `image` is kept only when it is a string on one of the allowed HTTPS
  origins; otherwise it is dropped.
- `time` (Unix seconds) is converted to RFC 3339 `source_published_at`.
- Entries are sorted newest first (`time` descending, missing times last), and
  deduplicated by article id across pages.

**Article id rule (deterministic).** Take the decoded canonical URL path after
`/en-us/article/` (for non-official origins without that prefix, the last
non-empty path segment); strip trailing slashes, turn inner slashes into `-`,
percent-decode, lowercase, replace every character outside `[a-z0-9-]` with
`-`, collapse repeated hyphens, trim leading/trailing hyphens, and truncate the
slug to 136 characters. The id is `minecraft-news-<slug>`, at most 150
characters. If no slug characters remain, the slug is the first 16 hex
characters of `sha256(canonicalUrl)`.

### 2. Article fetch and extraction (`src/extract.ts`, `src/html.ts`)

- `GET <canonical article URL>` with `Accept: text/html`, timeout
  `NEWS_FETCH_TIMEOUT` (default 20s), size cap 5 MiB
  (`article_too_large`/`extraction_failed`).
- HTML parsing is dependency-free and tolerant (comments/doctypes stripped,
  void and raw-text elements handled, common implicit end tags). There is no
  `HTMLRewriter` dependency and no DOM library.
- Extraction mirrors Project-Sundial `news/body.rs`:
  - walk the document; inside an element with class token `article-section`,
    every node with class token `article-text` or `article-media` becomes a
    content block and is not descended into further;
  - if none exist, fall back to `<article>`, then `<main>`, then `<body>`;
  - sanitize to allowed tags: `p, h2, h3, h4, ul, ol, li, a, img, blockquote,
    pre, code, strong, em, br, figure, figcaption, table, thead, tbody, tfoot,
    tr, td, th` (`b`/`i` normalize to `strong`/`em`);
  - drop entire subtrees of `script, style, noscript, template, iframe, object,
    embed, svg, video, audio, form, nav, header, footer, aside, button,
    textarea, ...`; unwrap other wrappers (`div`, `span`, `section`, `h1`,
    `picture`, ...) so their allowed children/text survive;
  - remove all attributes except `a[href,title]` and `img[src,alt,title]`
    (event handlers, `style`, `class` are always stripped);
  - resolve relative links/images against the canonical article URL; allow only
    `http:`/`https:` with no embedded credentials and no fragment; unsafe URLs
    drop the attribute (for `a` the text survives; for `img` the element is
    dropped);
  - recursion depth limit 64, normalized output cap 2 MiB, top-level blocks
    grouped as `p, h2-h4, ul/ol/li, blockquote, pre, figure, table`;
  - if no content remains → `empty_content`; if visible decoded text is
    shorter than 100 characters → `insufficient_content`. Both are recorded as
    `extraction_failed` and nothing is published.
- Deviations from `body.rs`: images accept any `http(s)` URL rather than only
  `www.minecraft.net` (as required by the pipeline sanitizer contract);
  iframes are removed instead of kept for HTTPS; the linked-thumbnail
  `data-axolotl-thumbnail` fallback is not emitted.

### 3. Source hash, incremental sync and retry limits (`src/translate.ts`, `src/pipeline.ts`)

- `source_hash = sha256(JSON.stringify([body_html, title.trim(), summary.trim(), source_published_at ?? ""]))`
  (hex). `body_html` is the normalized extracted HTML; `source_published_at`
  is the RFC 3339 value from the feed (empty string when absent). Upstream
  edits to the body, title, summary or timestamp change the hash.
- Per run, feed articles are processed newest first:
  - `withdrawn` state entries are skipped (`withdrawn`, no fetch);
  - once `NEWS_MAX_ARTICLES_PER_RUN` articles have been processed or
    `NEWS_MAX_TOKENS_PER_RUN` tokens have been used, remaining feed items are
    skipped as `skipped_budget` (`max_articles_exceeded` / `budget_exceeded`)
    without fetching article pages;
  - article HTML is fetched and extracted to compute the hash; extraction
    failures are recorded as `extraction_failed` using a metadata-only hash
    (`body_html = ""`) so repeated failures follow the same 3-attempt limit;
  - if the state `published_hash` equals the hash → `unchanged` (no
    translation, no publish);
  - if the same failing hash has already failed 3 times → `skipped`
    (`retry_limit_exhausted`); a changed hash resets the counter;
  - otherwise translate (up to 3 attempts: 1 initial + 2 retries) and publish.
- `dry_run` fetches the feed and extracts article pages to classify candidates
  (`new`/`updated` preview counts, `unchanged`, extraction `failed`) but does
  not call the translator, does not publish and does not modify state or run
  history. Would-be publishes appear as `skipped` with `dry_run`.
- Failure codes stored in `error_code`: `extraction_failed`,
  `translation_error`, `translation_validation_failed`, `publish_rejected`
  (4xx, includes the remote error code in `last_error`), `publish_failed`
  (5xx/network after one retry). `attempts` counts consecutive failed
  processing runs for the same hash; it resets to 0 on success. There is no
  time-based backoff—retries happen on the next scheduled run up to 3 attempts.

### 4. Block translation (`src/translator.ts`, `src/translate.ts`)

- Request blocks: `title` (plain text), `summary` (plain text, omitted when
  the feed summary is empty), and body blocks `b0, b1, ...` (`{id, kind, html}`)
  where `kind` is `heading | paragraph | list | quote | figure | code | table`.
- The provider interface is:

  ```ts
  interface Translator {
    translate(request: {
      blocks: Block[];
      glossary: GlossaryTerm[];
      promptVersion: string;
      maxTokens?: number;
    }): Promise<{ blocks: Block[]; usage?: { inputTokens?; outputTokens? }; model: string }>;
  }
  ```

- `openai-compatible` adapter: `POST ${NEWS_TRANSLATOR_BASE_URL}/chat/completions`
  with optional `Authorization: Bearer <NEWS_TRANSLATOR_API_KEY>`, JSON body
  `{model, messages:[{role:"system", content: SYSTEM_PROMPT},
  {role:"user", content: JSON.stringify({target_lang, prompt_version, blocks})}],
  response_format:{type:"json_object"}}`. The adapter omits `temperature`
  so models that require their default value can accept the request.
  Non-2xx, malformed envelope JSON,
  missing `choices[0].message.content` or malformed content raise
  `translation_error`. Assistant content is parsed as
  `{"blocks":[{"id":"...","html":"..."}]}` (`text` is accepted as an alias for
  `html`; a surrounding Markdown code fence is tolerated). Token usage is read
  from `usage.prompt_tokens/completion_tokens` (or
  `input_tokens`/`output_tokens`) and estimated from character length when
  absent. `maxTokens` is passed to the provider request for adapters that
  honor it but is not sent as `max_tokens`.
- `mock` adapter (dev/tests, no keys): deterministic; prefixes translated
  blocks with `[zh] ` and replaces ASCII letter runs in visible text with `译`
  repeated to the same length, keeping tags, entities, URLs and
  `<pre>`/`<code>` content untouched. Token usage is estimated deterministically.
- Retries: up to 2 retries (3 total attempts) on any translation or validation
  failure. Tokens from failed attempts still count toward the run budget.
  After exhausting attempts the article is recorded `failed` with
  `translation_error` or `translation_validation_failed` and not published.

**System prompt and glossary.** `buildSystemPrompt(promptVersion, glossary)`
embeds `NEWS_TRANSLATOR_PROMPT_VERSION` (default `zh-CN-v1`) and every glossary
entry (`- source => target`), instructs the model to return only JSON with the
same block ids/order, preserve tags, links, images and code blocks, and
translate only visible prose. The bundled glossary lives at
`glossary/zh-CN.json` (41 entries, e.g. `Creeper => 苦力怕`,
`Enderman => 末影人`, `Nether => 下界`, `Redstone => 红石`,
`Ender Dragon => 末影龙`, `Bedrock Edition => 基岩版`,
`Java Edition => Java 版`, `Minecoin => 我的硬币`). Terminology follows
official Minecraft zh-CN localization conventions and the Chinese Minecraft
Wiki (curated 2026-12-31; source recorded in the JSON). Override with
`NEWS_GLOSSARY_PATH` (JSON object with `terms` array, or a bare term array).

### 5. Validation (`src/validate.ts`)

`validateTranslation` rejects a translation if any rule fails:

| Rule                                                                                                                                         | Error string                                                                                     |
| -------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| Every source block id present, no extra or duplicate ids                                                                                     | `missing_translated_ids:<id>`, `unexpected_translated_ids:<id>`, `duplicate_translated_ids:<id>` |
| Title non-empty, <= 300 chars                                                                                                                | `title_empty`, `title_too_long`                                                                  |
| Summary <= 1000 chars, non-empty when source summary is non-empty                                                                            | `summary_empty`, `summary_too_long`                                                              |
| Body visible text non-empty                                                                                                                  | `body_empty`                                                                                     |
| Anchor `href` multiset equals source                                                                                                         | `link_urls_changed`                                                                              |
| Image `src` multiset equals source                                                                                                           | `image_urls_changed`                                                                             |
| `<pre>`/`<code>` text multiset equals source                                                                                                 | `code_blocks_changed`                                                                            |
| Translated/source visible body length ratio in `0.3..2.5`                                                                                    | `length_ratio_out_of_bounds`                                                                     |
| Leftover Latin ratio <= `0.35` among Latin + Han characters (after removing allowed brand names and `[zh]`; `<pre>`/`<code>` prose excluded) | `leftover_english`                                                                               |
| Title has Latin letters but no Han characters (after removing brand names)                                                                   | `leftover_english_title`                                                                         |

Constants live in `DEFAULT_VALIDATION_LIMITS`; `validateTranslation` accepts
`limits` overrides, and allowed brand terms are in `ALLOWED_PRODUCT_NAMES`
(Minecraft, Mojang, Microsoft, Java, Bedrock, Realms, Minecoin, Xbox,
PlayStation, Nintendo, Switch, Windows, macOS, Linux, Android, iOS, Dungeons,
Legends, Marketplace, Axolotl, Project-Sundial, Launcher, Minecraft.net).
Translated body fragments are re-sanitized with the article sanitizer before
validation and publication.

### 6. Publishing (`src/publisher.ts`)

`POST {NEWS_INTERNAL_URL}/internal/articles/publish` with
`Authorization: Bearer ${INTERNAL_SERVICE_TOKEN}` and JSON:

```json
{
  "article": {
    "id": "minecraft-news-<slug>",
    "lang": "zh-CN",
    "source_url": "https://www.minecraft.net/en-us/article/<slug>",
    "source_title": "...",
    "author": "...",
    "image_url": "https://...",
    "source_published_at": "2026-01-01T00:00:00.000Z",
    "source_hash": "<sha256 hex>",
    "title": "...",
    "summary": "...",
    "body_html": "...",
    "disclosure": "本文由机器翻译自动生成，仅供参考；原文版权归原作者及 Mojang Studios / Microsoft 所有，请以原文为准。",
    "translation": {
      "kind": "machine",
      "provider": "openai-compatible",
      "model": "...",
      "prompt_version": "zh-CN-v1",
      "translated_at": "2026-..."
    },
    "published_at": "2026-..."
  },
  "change_kind": "published"
}
```

- `image_url` is omitted when the feed has no valid image.
- `source_published_at` falls back to `published_at` when the feed entry has
  no `time`.
- `change_kind` is `updated` when the state already holds a previous
  `published_hash` (including retranslation after failure/withdraw), otherwise
  `published`.
- 2xx expects `{id, lang, revision, status, changed}` and marks the state
  `published` with `source_hash`, `published_hash` and `revision`.
- 4xx → `publish_rejected` with the upstream `error.code` included in the
  message (no retry).
- 5xx/network → retried once (10 ms delay), then `publish_failed`.
- Missing `INTERNAL_SERVICE_TOKEN` → `publish_failed` without an HTTP call.
- Withdraw: `POST {NEWS_INTERNAL_URL}/internal/articles/{id}/withdraw` with
  `{lang}`; 404 maps to `article_not_found`, 5xx/network retried once then
  `withdraw_failed`.

### 7. State (`src/state.ts`)

`NEWS_STATE_PATH` selects a JSON file (default
`./instance/news-pipeline-state.json`, resolved relative to the process working
directory). An explicitly empty `NEWS_STATE_PATH` uses an in-memory store.
JSON writes go to a sibling temp file and are atomically renamed into place,
creating parent directories; loads fail loudly on corrupt JSON/schema instead
of overwriting history.

```json
{
  "version": 1,
  "articles": {
    "minecraft-news-example": {
      "id": "minecraft-news-example",
      "source_hash": "<hash of last attempted revision>",
      "published_hash": "<hash of last successfully published revision>",
      "status": "published | failed | skipped | withdrawn",
      "source_url": "https://www.minecraft.net/en-us/article/example",
      "source_title": "...",
      "source_summary": "...",
      "author": "...",
      "image_url": "...",
      "source_published_at": "2026-01-01T00:00:00.000Z",
      "revision": 1,
      "published_at": "2026-...",
      "translated_at": "2026-...",
      "last_error": "...",
      "error_code": "translation_validation_failed",
      "attempts": 1,
      "last_attempt_at": "2026-..."
    }
  },
  "runs": [
    {
      "run_at": "2026-...",
      "fetched": 24,
      "new": 1,
      "updated": 0,
      "unchanged": 23,
      "failed": 0,
      "skipped_budget": 0,
      "tokens_used": 1234
    }
  ]
}
```

`runs` keeps the last 50 run metric records (oldest first). `source_url` and
the source metadata in state let `retranslate <id>` work even after an article
leaves the recent feed.

## Environment

Loaded and validated at startup (`src/config.ts`); errors name the variable
and never echo values. See `.env.example` in this package.

| Variable                         | Default                                    | Description                                                                                                                                                                 |
| -------------------------------- | ------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PORT`                           | `8088`                                     | Ops API TCP port (1–65535); always binds `0.0.0.0`.                                                                                                                         |
| `LOG_LEVEL`                      | `info`                                     | `debug`, `info`, `warn` or `error`. JSON-lines logs.                                                                                                                        |
| `SERVICE_VERSION`                | `0.1.0`                                    | Version reported by health/OpenAPI/status.                                                                                                                                  |
| `NEWS_INTERNAL_URL`              | `http://127.0.0.1:8086`                    | Base URL of the `news` service internal API.                                                                                                                                |
| `INTERNAL_SERVICE_TOKEN`         | —                                          | Bearer token for the news internal API and for protecting this service's `/internal/*` routes. When unset those routes return `503 auth_unconfigured` and publishing fails. |
| `NEWS_SOURCE_URL`                | Mojang search feed URL                     | Upstream feed (`page=<n>` is appended).                                                                                                                                     |
| `NEWS_SITE_BASE`                 | `https://www.minecraft.net/en-us/articles` | Article site base; its origin is accepted for article/image URLs in addition to the official Minecraft host.                                                                |
| `NEWS_TARGET_LANG`               | `zh-CN`                                    | Target language tag sent in publish payloads and translator user payloads.                                                                                                  |
| `NEWS_SYNC_INTERVAL`             | `15m`                                      | Scheduler interval: integer seconds or `<n>s`/`<n>m`/`<n>h`. `0` disables the scheduler.                                                                                    |
| `NEWS_MAX_ARTICLES_PER_RUN`      | `10`                                       | Maximum articles processed (fetched+translated/published or failed) per run; remaining feed items are skipped as `skipped_budget`.                                          |
| `NEWS_MAX_TOKENS_PER_RUN`        | `60000`                                    | Per-run token budget guardrail; once reached, remaining feed items are skipped as `skipped_budget`. `0` disables the budget.                                                |
| `NEWS_MAX_PAGES_PER_RUN`         | `1`                                        | Maximum feed pages fetched per run (24 entries per page).                                                                                                                   |
| `NEWS_FETCH_TIMEOUT`             | `20s`                                      | Timeout for each Mojang feed/article HTTP request. Accepts `ms/s/m/h`.                                                                                                      |
| `NEWS_UPSTREAM_TIMEOUT`          | `20s`                                      | Timeout for translator provider calls and news internal API calls (`publish`/`withdraw`).                                                                                   |
| `NEWS_TRANSLATOR`                | `openai-compatible`                        | `openai-compatible` or `mock`.                                                                                                                                              |
| `NEWS_TRANSLATOR_BASE_URL`       | —                                          | Required for `openai-compatible` (e.g. `https://api.openai.com/v1`).                                                                                                        |
| `NEWS_TRANSLATOR_API_KEY`        | —                                          | Optional bearer key for the translator provider; when unset no `Authorization` header is sent.                                                                              |
| `NEWS_TRANSLATOR_MODEL`          | —                                          | Required for `openai-compatible`.                                                                                                                                           |
| `NEWS_TRANSLATOR_PROMPT_VERSION` | `zh-CN-v1`                                 | Embedded in the system prompt and publish metadata.                                                                                                                         |
| `NEWS_GLOSSARY_PATH`             | bundled `glossary/zh-CN.json`              | Alternative glossary JSON path.                                                                                                                                             |
| `NEWS_STATE_PATH`                | `./instance/news-pipeline-state.json`      | JSON state file. Set to an empty string to use in-memory state (no persistence across restarts).                                                                            |

Production Compose defaults `NEWS_UPSTREAM_TIMEOUT` to `300s` per request
to allow long articles to finish translating. Override it in `deploy/.env`.

`NEWS_TRANSLATOR=mock` needs no provider URL/model/key. `NEWS_TRANSLATOR=openai-compatible`
(including via the default when `NEWS_TRANSLATOR` is unset) fails fast with a
clear error if `NEWS_TRANSLATOR_BASE_URL` or `NEWS_TRANSLATOR_MODEL` is
missing.

## Ops HTTP API (`src/app.ts`)

Created with `createService({name:"axl-news-pipeline"})`, so `/healthz`,
`/readyz` (checks state store readability) and `/metrics` are provided by
`@axl-cloud/service-kit`, along with request IDs (`X-Request-ID`), access logs
and the shared error envelope `{"error":{"code","message","request_id"}}`.
All `/internal/*` routes require `Authorization: Bearer <INTERNAL_SERVICE_TOKEN>`
(constant-time comparison): missing/wrong → `401 unauthorized`, token not
configured → `503 auth_unconfigured`.

| Route                            | Request                                                             | Response                                                                                                                                                                                                                                                                                                                                               |
| -------------------------------- | ------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `POST /internal/sync`            | Optional JSON `{dry_run?: boolean, max_articles?: integer 1..1000}` | `200` run summary `{run_at, fetched, new, updated, unchanged, failed, skipped_budget, tokens_used, items:[{id, action, error_code?}]}`; `409 sync_in_progress` when a pipeline operation is running; `502 <upstream error code>` on feed failures.                                                                                                     |
| `GET /internal/status`           | —                                                                   | `200 {service:"axl-news-pipeline", version, now, running, config, counts:{total,published,failed,skipped,withdrawn}, runs, articles}`. `config` never includes tokens or API keys (only `*_configured` booleans).                                                                                                                                      |
| `POST /internal/retranslate/:id` | —                                                                   | Forces translation and publish of one article id: uses fresh feed metadata when the id is in the feed, otherwise stored state metadata (`source_url`, `source_title`, ...). Ignores unchanged hash, retry limit and budget (tokens still counted). Returns the run summary; `404 article_not_found`, `400 invalid_article_id`, `409 sync_in_progress`. |
| `POST /internal/withdraw/:id`    | Optional JSON `{lang?: string}` (default `NEWS_TARGET_LANG`)        | Proxies withdraw to the news internal API, marks state `withdrawn`, returns `{id, status:"withdrawn", lang, upstream}`; `404 article_not_found`, `502 withdraw_failed`, `409 sync_in_progress`. Withdrawn articles stay skipped on future syncs until forced with `retranslate`.                                                                       |

All mutating operations (sync, retranslate, withdraw) share one concurrency
lock; a second operation while one is in flight returns `409 sync_in_progress`.
`action` in run items is one of `published`, `updated`, `unchanged`, `failed`,
`skipped`.

## CLI (`src/cli.ts`)

```sh
bun run src/cli.ts sync [--dry-run]
bun run src/cli.ts dry-run
bun run src/cli.ts backfill --max 50
bun run src/cli.ts retranslate minecraft-news-example
```

- Loads configuration from the environment exactly like the service.
- Prints exactly one JSON run summary to stdout; structured logs go to stderr.
- Exit code `0` when the run completes with `failed == 0`, `1` when any article
  failed or the command/configuration/upstream failed (error JSON printed to
  stderr).
- `backfill --max N` processes up to `N` articles, fetching
  `max(NEWS_MAX_PAGES_PER_RUN, ceil(N/24))` feed pages (capped at 100).
- `dry-run` / `sync --dry-run` preview without translating, publishing or
  persisting state.

## Scheduler and runtime (`src/index.ts`, `src/scheduler.ts`, `src/runtime.ts`)

`main()` starts the ops API and, when `NEWS_SYNC_INTERVAL > 0`, an `unref()`'d
`setInterval` scheduler. Ticks are guarded against overlap (`scheduler_tick_skipped`
when busy) and run `pipeline.runSync()`; failures are logged as
`scheduled_sync_failed` and summaries as `sync_completed` JSON log lines. The
HTTP server is shut down gracefully via `installShutdown`; SIGINT/SIGTERM also
clear the scheduler timer. `createRuntime` wires config, logger, glossary,
state store, translator, news client and pipeline for both the service and the
CLI.

## Limitations and follow-ups

- **No human review gate**: machine translations are auto-published with
  disclosure. Quality depends on the provider/model/prompt/glossary; operators
  must monitor failures (state, logs, `/internal/status`) and can
  `retranslate` or `withdraw` an article. There is no external alerting
  integration yet.
- Machine translation is unofficial and must not be presented as official
  Minecraft content; attribution and source links are preserved, images are
  referenced by original URL only and never re-hosted.
- Respect Mojang/Minecraft upstream terms, robots guidance and reasonable
  request rates. Every sync fetches the article page for each recent feed item
  to compute its hash; HTTP conditional requests/ETag caching and unchanged
  block-level translation caching are planned but not implemented.
- Only `openai-compatible` and `mock` translation providers are implemented;
  an Anthropic adapter can be added behind the same `Translator` interface.
- State is process-local (in-memory or one JSON file) with an in-process
  concurrency lock. Run a single replica per state file; the `news` service
  remains the source of truth for published revisions.
- Validation is heuristic (length ratio, leftover-Latin ratio, URL/code
  multisets); brand-name allowances may need tuning per glossary/prompt
  version. `source_published_at` falls back to publish time when the feed entry
  has no `time`.

## Scripts

| Script      | Command                                                         |
| ----------- | --------------------------------------------------------------- |
| `dev`       | `bun run src/index.ts`                                          |
| `build`     | `bun build ./src/index.ts --target bun --outfile dist/index.js` |
| `lint`      | `oxlint src test`                                               |
| `typecheck` | `tsc -p tsconfig.json`                                          |
| `test`      | `bun test`                                                      |
| `check`     | `tsc -p tsconfig.json && bun test`                              |
| `sync`      | `bun run src/cli.ts sync`                                       |

## Source layout

- `src/index.ts` — service entrypoint (`main`).
- `src/runtime.ts` — dependency wiring from environment.
- `src/config.ts` — environment parsing/validation and non-secret config summary.
- `src/app.ts` — internal ops HTTP API (`createApp`).
- `src/scheduler.ts` — interval scheduler (`startScheduler`).
- `src/cli.ts` — CLI (`parseCliArgs`, `runCli`).
- `src/upstream.ts` — feed/article fetch, URL canonicalization, id derivation, feed parsing.
- `src/html.ts` — tolerant HTML tokenizer/tree serializer and entity decoding.
- `src/extract.ts` — article extraction and sanitization (`extractArticle`, `sanitizeHtmlFragment`).
- `src/glossary.ts` — glossary loader (`loadGlossary`).
- `src/validate.ts` — translation validation (`validateTranslation`).
- `src/translator.ts` — prompt builder, OpenAI-compatible and mock adapters.
- `src/translate.ts` — block translation orchestration, source hash, disclosure.
- `src/publisher.ts` — news internal API client (`NewsInternalClient`).
- `src/state.ts` — `StateStore`, `MemoryStateStore`, `JsonFileStateStore`.
- `src/pipeline.ts` — incremental sync, retranslate and withdraw orchestration (`NewsPipeline`).
- `src/types.ts` — shared TypeScript types.
- `glossary/zh-CN.json` — bundled zh-CN Minecraft glossary.

Tests under `test/` are deterministic and require no network or API keys; the
OpenAI-compatible adapter is exercised against a local `Bun.serve` fake
endpoint and the news internal API is tested with both an injected fake fetch
and a local fake HTTP server.
