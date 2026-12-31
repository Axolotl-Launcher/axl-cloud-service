<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Legacy v1 compatibility contracts

Implementation reference for the v1 surfaces the new cloud services must keep
compatible with. Each rule cites the source that defines it. Reference copies
used while writing this document:

- `Axolotl-Update-Server/` — Go update server (Gin + GORM; PostgreSQL in
  production, SQLite for development). Docs under `docs/`, code under
  `internal/`.
- `AxoAdmin/` — Next.js admin console. Legacies relevant here:
  `lib/announcements/*`, `app/api/{public,admin}/announcements/**`,
  `lib/api/update-server.ts`.
- `Axolotl/` — v1 Tauri client. Relevant files:
  `apps/app-frontend/src/helpers/remote-announcements.ts`,
  `apps/app-frontend/src/components/ui/RemoteAnnouncements.vue`.
- `Project-Sundial/` — Rust desktop client. News files:
  `backend/owners/content/catalog/src/news.rs`,
  `backend/owners/content/catalog/src/news/body.rs`,
  `backend/owners/content/catalog/src/lib.rs`,
  `frontend/app/src/panel/home/news.rs`, `config/parameters.toml`.

The v1 services may change internals freely, but the wire shapes, ordering,
cache semantics and selection rules below are the compatibility surface.

---

## 1. Update server (`Axolotl-Update-Server`)

Sources: `docs/API.md`, `docs/DISTRIBUTION.md`, `docs/ANALYTICS.md`,
`docs/STATS_API.md`, `docs/VALIDATION.md`, `internal/httpapi/*.go`,
`internal/config/config.go`, `internal/domain/domain.go`,
`internal/model/model.go`, `internal/service/*.go`,
`internal/analytics/*.go`, `internal/store/migrations/postgres/*.sql`.

### 1.1 Transport conventions

- Every response carries `X-Request-ID`; if the request header is present and
  1–64 bytes it is echoed, otherwise a UUID is generated
  (`internal/httpapi/server.go:113-118`).
- Error envelope, every error path (`server.go:198-206`):
  ```json
  { "error": { "code": "snake_case_code", "message": "...", "request_id": "..." } }
  ```
  `Content-Type: application/json; charset=utf-8`. Unknown internal errors
  become `500 internal_error` with message `An internal error occurred.`.
- `GET` + `HEAD` are registered for every read route; HEAD returns the same
  status/headers and `Content-Length` but no body (`server.go:60-79,181-197`).
- Trailing-slash redirects and fixed-path redirects are disabled
  (`RedirectTrailingSlash=false`, `RedirectFixedPath=false`). Unknown route →
  `404 not_found`; wrong method → `405 method_not_allowed` (`server.go:56-58,80-83`).
- Request bodies are capped by `MAX_UPLOAD_SIZE` (`MaxBodyBytes`, default 512
  MiB); overflow → `413 payload_too_large` (`server.go:142,231-238`).
- Rate limit: per resolved client IP, fixed 1-minute sliding window, applies
  only to paths prefixed `/api/`; default 120/min; `0` disables; exceeded →
  `429 rate_limited` (`server.go:143-179`). `/latest` and `/dist/*` are not
  rate-limited.
- CORS: only `/api/downloads/*` and method GET/HEAD/OPTIONS get
  `Access-Control-Allow-Origin: *`,
  `Access-Control-Allow-Methods: GET, HEAD, OPTIONS`,
  `Access-Control-Allow-Headers: Content-Type`,
  `Access-Control-Expose-Headers: ETag, X-Request-ID`. No credentials. Admin,
  webhook and `/latest` do not set CORS (`server.go:120-125`).
- Admin auth: `Authorization: Bearer <ADMIN_TOKEN>`, constant-time compare.
  Token missing from config → `503 auth_not_configured`; missing/wrong header →
  `401 invalid_admin_token` (`server.go:218-230`).
- Strict SemVer: `semver.StrictNewVersion` (no leading `v`, three numeric
  components, no leading zeros; `v1.2.3`, `1.2`, `01.2.3`, `1.2.3-beta.01`,
  `1.2.3 `, `1.2.3.4` are rejected). Error: `invalid_version`,
  `"Version must be a normalized SemVer."` (`domain.go:27-33`).

### 1.2 Route surface

| Method           | Path                                                                    | Auth                                                      | Notes                                                                                                                                               |
| ---------------- | ----------------------------------------------------------------------- | --------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| GET/HEAD         | `/api/health`                                                           | public                                                    | `{"status":"ok","service":"axolotl-update-server"}`                                                                                                 |
| GET/HEAD         | `/latest`                                                               | public                                                    | Tauri updater manifest or 204                                                                                                                       |
| GET/HEAD         | `/api/versions`                                                         | public                                                    | `{"versions":[...]}` descending SemVer                                                                                                              |
| GET/HEAD         | `/api/versions/:version`                                                | public                                                    | single version or 404                                                                                                                               |
| GET/HEAD         | `/api/downloads/latest`                                                 | public (Bearer required only when `include_revoked=true`) | catalog or 204                                                                                                                                      |
| GET/HEAD/OPTIONS | `/api/downloads/:version`                                               | same                                                      | published (or revoked with admin + flag) catalog; OPTIONS → 200 empty (matches both `latest` and `:version` because it is registered as `:version`) |
| GET/HEAD         | `/dist/:version/*filename`                                              | distribution gate (§1.6)                                  | file, manifest, 302 GitHub, or 302 `DIST_SERVER`                                                                                                    |
| POST             | `/api/webhook/release`                                                  | webhook HMAC (§1.7)                                       | publish release                                                                                                                                     |
| POST             | `/api/admin/versions/:version/revoke`                                   | admin                                                     | revoke                                                                                                                                              |
| POST             | `/api/admin/versions/:version/restore`                                  | admin                                                     | restore                                                                                                                                             |
| PATCH            | `/api/admin/versions/:version/force-update`                             | admin                                                     | body must include boolean `force_update`                                                                                                            |
| DELETE           | `/api/admin/versions/:version`                                          | admin                                                     | delete + quarantine                                                                                                                                 |
| POST             | `/api/admin/versions/:version/cleanup`                                  | admin                                                     | clean quarantine                                                                                                                                    |
| GET/HEAD         | `/api/admin/audit-logs`                                                 | admin                                                     | `{"logs":[...]}` newest first                                                                                                                       |
| GET/HEAD         | `/api/admin/stats`                                                      | admin                                                     | dashboard (overview + timeseries + breakdowns)                                                                                                      |
| GET/HEAD         | `/api/admin/stats/{overview,timeseries,breakdown,requests,meta,status}` | admin                                                     | stats API v2                                                                                                                                        |
| —                | `PUT /api/artifacts/*`                                                  | —                                                         | removed; 404                                                                                                                                        |

Registered in `internal/httpapi/server.go:60-79`. `/api/versions` includes
versions of all statuses (`service/service.go:73-101`).

### 1.3 `/latest`

Source: `httpapi/read.go:19-58`, `service/service.go:112-197`,
`domain/domain.go:35-152`, `domain/domain_test.go`.

**Input precedence** — non-empty request header wins; empty header falls back
to query parameter; then default (`httpapi/server.go:244-249`):

| Header               | Query             | Default    | Validation                                                     |
| -------------------- | ----------------- | ---------- | -------------------------------------------------------------- |
| `X-Axolotl-Channel`  | `channel`         | `release`  | `release`/`beta` only, else `400 invalid_channel`              |
| `X-Axolotl-Platform` | `platform`        | `""` (all) | not rejected if unknown; simply matches no updater (→ 204)     |
| `X-Axolotl-Version`  | `current_version` | `""`       | if non-empty must be strict SemVer, else `400 invalid_version` |

- Selection: iterate versions in descending SemVer. Skip unless `Eligible(v,
  channel)` and (`v.PublishedAt != nil || v.ForceUpdate`). `Eligible` requires
  `status == "published"` and: `release` channel → `v.Channel=="release"` and no
  SemVer prerelease; `beta` channel → either a stable release (`channel
  release`, no prerelease) or a beta (`channel beta`, with prerelease).
  Revoked/draft versions never participate.
- `current_version`: only versions strictly greater than it.
- Platform filter (non-empty): candidate must have at least one _signed, valid_
  updater artifact whose computed `target_platforms` contains the requested
  platform; manifest is then built for that platform only. If a newer version
  only ships an ARM64 Windows updater, an x64 request continues to older
  versions that have `windows-x86_64`; if none exists → 204 (never falls back
  to ARM64). Unspecified platform returns the full multi-platform manifest.
  `minimum_version` is stored/exposed by version endpoints but has **no**
  effect on `/latest` selection in this implementation (`model.go:52`;
  grep shows no other use).
- Manifest artifact requirements: `Signed(a)` = `kind == "updater"`, `Signature
  != nil`, trimmed signature non-empty. `ArtifactValid` = safe single filename,
  `relative_path == "dist/"+version+"/"+filename`, `size >= 0`, 64-hex SHA-256
  (`domain.go:44-54,95-100`).
- Updater platforms: `windows-x86_64`, `windows-aarch64`, `linux-x86_64`,
  `linux-aarch64`, `darwin-x86_64`, `darwin-aarch64`. `UpdaterSupports(p, a)`
  requires `p` in that set and either `p` ends with `"-"+a` or `a=="universal"`
  and `p` starts with `darwin-` (`domain.go:35-41`). Package platform values
  (installers/portables) are `windows`, `macos`, `linux`
  (`domain.go:36`). Windows ARM64 updater → `platform:"windows-aarch64"`,
  `architecture:"aarch64"`; Windows ARM64 installer/portable →
  `platform:"windows"`, `architecture:"aarch64"`. The string `arm64` in
  filenames maps to protocol value `aarch64` (`docs/API.md:41-45`).
- `target_platforms` resolution (`domain.go:60-93`): explicit non-empty
  `target_platforms` wins. Otherwise legacy universal updater
  (`platform=="darwin-aarch64"`, `architecture=="universal"`, no explicit
  targets) maps to both `darwin-aarch64` + `darwin-x86_64`, unless another
  updater in the same version targets/declares `darwin-x86_64` (or is an
  earlier universal), in which case only `darwin-aarch64`. Otherwise
  `[platform]`.
- Manifest response (`domain.go:102-138`):
  ```json
  {
    "version": "1.9.4",
    "notes": "...",
    "pub_date": "2026-08-29T15:19:00Z",
    "published_at": "2026-08-29T15:19:00Z",
    "force_update": false,
    "platforms": {
      "linux-x86_64": {
        "signature": "tauri-signature",
        "url": "https://update.axlmc.org/dist/1.9.4/update.tar.gz"
      }
    }
  }
  ```
  `pub_date` and `published_at` are both `PublishedAt` (or `now` if nil),
  formatted `RFC3339Nano` UTC. `url` = `DistributionBaseURL() + "/" +
  artifact.RelativePath`. Two different entries for the same platform →
  `500 ambiguous_updater_platform`; identical duplicates collapse.
- Status/body/caching:
  - No eligible version (or no eligible platform match) → `204` empty body
    (still with headers below).
  - `200`: `ETag: "<sha256(json.Marshal(payload)) hex>"` (quoted). Request
    `If-None-Match` is split on `,`; match on `*` or exact quoted tag yields
    `304` empty body. If no match → 200 JSON.
  - `Vary: X-Axolotl-Channel, X-Axolotl-Platform, X-Axolotl-Version` is set on
    every `/latest` response (including errors, via deferred handler in
    middleware) (`server.go:133-135,250-267`).
  - Cache-Control matrix (only 200/204/304 without `Authorization`/`Cookie`
    get cacheable values; everything else, including errors and admin-token
    requests, gets `Cache-Control: no-store` +
    `Cloudflare-CDN-Cache-Control: no-store`):
    - Any of the three `X-Axolotl-*` headers present and
      `LATEST_CDN_HEADER_CACHE_KEY=false`:
      `Cache-Control: private, max-age=0, must-revalidate`,
      `Cloudflare-CDN-Cache-Control: no-store`.
    - Otherwise: `Cache-Control: public, max-age=0,
      s-maxage=<LATEST_CACHE_SECONDS>, must-revalidate`,
      `Cloudflare-CDN-Cache-Control: public, max-age=<LATEST_CACHE_SECONDS>`.
  - App cache (distinct from HTTP cache): keyed by
    `channel + "\x00" + platform + "\x00" + current`, TTL
    `LATEST_CACHE_SECONDS` (default 30s), max 256 entries, LRU eviction, caches
    204 (`nil`) results as well, invalidated on any successful publish,
    revoke, restore, delete or force-update commit. Disabled when TTL ≤ 0.
    `app_cache` value (`hit`/`miss`/`bypass`) is recorded in analytics.
    (`service/service.go:112-197`; `service/cache_observation.go`.)

### 1.4 Download catalogs

Sources: `httpapi/read.go:76-186`, `httpapi/read.go:182-186`,
`domain/domain.go:95-100`, `service/dist.go`.

- `GET /api/downloads/latest?channel=<release|beta>&include_updater=&include_revoked=`:
  - `channel` default `release`; invalid → `400 invalid_channel`.
  - `include_updater`: default false; case-insensitive, only literal `true`
    enables (`strings.EqualFold(DefaultQuery, "true")`).
  - `include_revoked`: default false; if true requires admin Bearer
    (`401`/`503` as in §1.1). Latest selection still only uses published
    versions (`Eligible`), so on `latest` this flag only adds the auth gate.
  - Iterates versions descending SemVer; first `Eligible` version with
    `PublishedAt != nil` that has at least one public, valid artifact of kind
    `installer` or `portable` (or `updater` when `include_updater=true`) is
    returned. No match → `204` empty body, no JSON envelope.
- `GET /api/downloads/:version?include_updater=&include_revoked=`:
  - Path `:version` must be strict SemVer else `400 invalid_version`.
  - `include_revoked=true` without admin → auth error (`401`/`503`) and stops.
  - Unknown version → `404 version_not_found`. Status must be `published`, or
    `revoked` only when `include_revoked=true` (with admin); otherwise
    `404 version_not_found` (`"Published version does not exist."`).
  - Does **not** require the version to have any artifacts; returns catalog
    with `"downloads": []` (200) if all are excluded.
- Artifact filter (`downloadPayload`): exclude if `!IsPublic`, `kind ==
  "signature"`, `kind == "updater"` when `include_updater` is false, or
  `!ArtifactValid(item, a)`.
- Sort is stable, comparing in order:
  1. `platform` rank: `windows`=0, `macos`=1, `linux`=2, other/missing=99.
  2. `kind` rank: `installer`=0, `portable`=1, `updater`=2, other/missing=99.
  3. Only when both platforms are `windows`: architecture rank `x86_64`=0,
     `aarch64`=1; missing/unknown also rank 0 (legacy x64 default), so legacy
     entries sort before ARM64. Stored `architecture` is not rewritten.
  4. `sort_order` ascending.
  5. `label` ascending, where `label = display_name` if non-empty else
     `filename`.
     This applies to both latest and version catalogs; it does not affect
     `/latest` target selection (`docs/API.md:74`, `download_order_test.go`).
- Response shape (no outer envelope):
  ```json
  {
    "version": "1.9.4",
    "channel": "release",
    "status": "published",
    "published_at": "2026-08-29T15:19:00Z",
    "force_update": false,
    "downloads": [
      {
        "id": 42,
        "kind": "installer",
        "platform": "windows",
        "target_platforms": ["windows"],
        "architecture": "x86_64",
        "variant": "modern",
        "label": "Windows installer",
        "display_name": "Windows installer",
        "sort_order": 0,
        "filename": "installer.exe",
        "url": "https://update.axlmc.org/dist/1.9.4/installer.exe",
        "size": 123,
        "sha256": "<64 hex>",
        "signature": null,
        "signature_filename": null
      }
    ]
  }
  ```
  `downloads` is always `[]`, never `null`. `url` uses
  `DistributionBaseURL() + "/" + relative_path`. Note `label` and
  `display_name` are both emitted with the same resolved value (`label`).
  Download catalogs omit `content_type`, `minimum_version`, `notes`,
  `release_tag`, `release_id`.
- Headers: `ETag` = bare 64-hex SHA-256 of the canonical JSON (not quoted, and
  no `If-None-Match` 304 handling is implemented for catalogs);
  `Cache-Control: no-cache, max-age=0, must-revalidate`. CORS headers as in
  §1.1.

### 1.5 Version endpoints

Sources: `internal/model/model.go:43-123`, `httpapi/read.go:59-74`,
`service/service.go:73-110`, `docs/API.md:25-27`.

- `GET /api/versions` → `{"versions":[...]}` sorted descending SemVer (invalid
  legacy strings sort last). All statuses included (`draft`, `published`,
  `revoked`).
- `GET /api/versions/:version` → version object directly (not wrapped), or
  `404 version_not_found`. No strict SemVer validation on path here; lookup is
  exact DB match.
- Version JSON fields: `version`, `channel`, `status`, `notes`, `release_tag`,
  `release_id`, `published_at` (nullable), `minimum_version` (nullable),
  `force_update` (bool), `artifacts` (array, ordered by artifact `id`).
  Hidden: `id`, `created_at`, `updated_at`, `revoked_at`, `revoke_reason`.
- Artifact JSON fields: `platform`, `target_platforms` (computed, see §1.3),
  `architecture`, `kind`, `variant`, `display_name`, `sort_order`, `is_public`,
  `filename`, `relative_path`, `size`, `sha256`, `signature` (nullable),
  `signature_filename` (nullable), `content_type`. Hidden: `id`,
  `version_id`, `uploaded_at`, `created_at`, `updated_at`.
- `minimum_version` has no functional effect anywhere in the Go server beyond
  storage/import/return.

### 1.6 Distribution `/dist/:version/*filename`

Sources: `httpapi/read.go:188-315`, `httpapi/ip.go`, `httpapi/server.go:49-53`,
`config/config.go:39-46`, `service/dist.go`, `domain/domain.go:44-57`,
`docs/DISTRIBUTION.md`.

Evaluation order for every `GET`/`HEAD /dist/*` (initial middleware sets
`Cache-Control: no-store` and `Cloudflare-CDN-Cache-Control: no-store` for any
`/dist/` path; handler re-sets them before any branch):

1. **Cloudflare-only gate** (when `DIST_CLOUDFLARE_ONLY=true`, default):
   `ViaCloudflare(RemoteAddr, X-Forwarded-For)`:
   - Parse TCP peer (strip port, `Unmap` IPv4-mapped IPv6). Peer in built-in
     Cloudflare CIDRs → allowed.
   - Otherwise peer must be in trusted proxy CIDRs (`TRUSTED_PROXY_CIDRS`,
     default `127.0.0.1/32,::1/128`, **plus** all built-in Cloudflare CIDRs
     appended when `DIST_CLOUDFLARE_ONLY=true`) and `X-Forwarded-For` must be
     non-empty.
   - Split XFF on `,`; more than 64 entries → false. Walk right-to-left (first
     non-local proxy hop): parse IP (invalid → false, `Unmap`); if it is a
     Cloudflare CIDR → true; else if it is not a trusted proxy CIDR → false;
     continue while trusted; exhaust → false.
   - `CF-Connecting-IP` and `CF-Ray` are **never** trusted as proof. Failure →
     `403 cloudflare_required`.
   - Built-in list: 15 IPv4 + 7 IPv6 CIDRs defined in
     `internal/config/config.go:39-46` (`CloudflareCIDRs`, verified 2026-11-10
     per docs). Must be copied/updated in the new service.
2. **Optional origin secret**: if `DIST_ORIGIN_SECRET` non-empty (validated
   ≥32 chars, no whitespace at config load), require constant-time equal
   `X-Axolotl-Origin-Secret`; mismatch → `403 invalid_origin_secret`.
3. **Path safety**: `version` and every `/`-separated component of `filename`
   must be non-empty, not `.`/`..`, contain no `\`, NUL, CR, LF, or any
   control char (<32 or 127). Failure → `400 invalid_dist_path`. (`filename`
   is taken from the wildcard param with one leading `/` trimmed.)
4. **`DIST_SERVER` external mode** (non-empty): build redirect to
   `<DIST_SERVER without trailing slash>/dist/<escaped version>/<escaped
   filename parts>`, preserving the incoming raw query string. Escaping is
   RFC 3986 unreserved (`EscapeSegment`, `+` → `%20`). Self-loop check
   (`SameEndpoint(base, request URL host + https)` and empty `DIST_SERVER`
   path) → `503 dist_server_loop`. Config validation also rejects
   `DIST_SERVER` equal to `PUBLIC_BASE_URL` or `DIST_PUBLIC_BASE_URL`
   (endpoint + path). Response: `302`, `Location`, both cache headers
   `no-store`. No local file lookup, no GitHub fallback, no pruning/sync in
   this mode (`docs/API.md:98-105`, `config.go:187-201`, `service/dist.go:266`).
5. **Local mode** (`DIST_SERVER` empty):
   - `version` must be strict SemVer, else `404 artifact_not_found`.
   - Load version; DB-missing → `404 version_not_found`; status not
     `published` or `revoked` → `404 artifact_not_found`.
   - `filename == "manifest.json"`: skip artifact lookup. Missing file path
     checks still apply (safe storage; symlink/non-regular → `409
     unsafe_storage_path`). If file absent → `404 artifact_not_found` (no
     GitHub fallback for manifests). Present: `Cache-Control: no-cache,
     max-age=0, must-revalidate`, `ETag: W/"<mtimeUnixNano hex>-<size hex>"`,
     Cloudflare cache header stays `no-store` (manifest mutates on
     force-update/restore). Served with `http.ServeContent` (GET/HEAD,
     Range, If-Range, If-Modified-Since, 304, 416).
   - Other filenames: exact match against an artifact in the version where:
     artifact is public, **or** `kind == "signature"` and some public artifact
     of the same version has `signature_filename == this filename`; and
     `ArtifactValid`. Nothing matched → `404 artifact_not_found` (covers
     unknown, nested paths, private files and their signature files).
   - `ArtifactPath` validates filename is a single safe component, not
     containing `:`, within `<DIST_ROOT>/<version>/`; existing path must be a
     regular file (symlink/non-regular → `409 unsafe_storage_path`).
   - File missing on disk:
     - 302 GitHub fallback **only if** the matched artifact is non-nil and
       `item.Status == "published"` and `item.ReleaseTag == "v"+version` and
       `item.ReleaseID != ""`. `Location:
       https://github.com/Axolotl-Launcher/Axolotl/releases/download/<EscapeSegment(tag)>/<EscapeSegment(filename)>`
       (no query parameters propagated; `Cache-Control: no-store`). Applies to
       HEAD too. Missing manifest, private/unknown files, missing revoked files,
       or versions lacking tag/release ID → `404 artifact_not_found`.
   - File exists: stat; non-regular or size ≠ artifact.Size → `503
     artifact_unavailable`. For artifacts:
     `ETag: "sha256-<lowercase hex>"`, `Content-Type` from artifact metadata,
     `X-Content-Type-Options: nosniff`,
     `Cache-Control: public, max-age=3600, s-maxage=31536000, immutable`,
     `Cloudflare-CDN-Cache-Control: public, max-age=31536000, immutable`.
     Served via `net/http.ServeContent`, so `HEAD`, `Range` (`206`),
     `If-Range`, `If-None-Match` (`304`), and `416` work; any status ≥ 400
     resets both cache headers to `no-store` (`distContentWriter`).

- **Retention / pruning** (`service/dist.go:21, 244-357`):
  - Retain 3 versions per channel: iterate versions descending SemVer; count
    only `status=="published"`, valid channel, and channel/prerelease match
    (`release` channel + no prerelease, or `beta` channel + prerelease).
    First 3 per channel are retained. Revoked versions are neither counted nor
    auto-pruned (same for draft); unknown files/dirs are never touched.
  - Prune deletes only registered, metadata-valid artifact files of
    published versions that are no longer retained (`ArtifactValid`;
    `manifest.json` skipped). Version metadata, manifests, audit, analytics and
    `.staging` are preserved. With `DIST_SERVER` non-empty pruning is a no-op.
  - Triggers: successful publish (after commit), revoke/restore completion,
    version delete completion, service startup (`cli.go:303-306`), plus CLI
    `dist prune`. Failures are logged as warnings and do not fail the HTTP
    operation; retry via `dist prune`. `dist sync` downloads missing artifacts
    for the retained 6 versions only; `manifests rebuild` regenerates
    `manifest.json` from DB.
  - Local publish staging: when `DIST_SERVER` empty, verified GitHub release
    artifacts are streamed to `<DIST_ROOT>/.staging/release-*`, size and
    SHA-256 checked before promotion to `<DIST_ROOT>/<version>/<filename>`;
    only missing files are promoted; existing files must already match
    metadata (mismatch is an error, never overwritten). Failure removes files
    added by that publish and staging dir; DB commit failure rolls back
    manifest and promoted files. `dist sync` backfills missing retained
    artifacts offline.

### 1.7 Release webhook

Source: `httpapi/write.go:13-29`, `service/release.go`,
`docs/API.md:109-157`.

- `POST /api/webhook/release` (no CORS).
- Auth headers:
  - `X-Webhook-Timestamp`: Unix seconds (integer). Missing/invalid →
    `400 invalid_webhook_timestamp`. Outside ±`WEBHOOK_MAX_AGE_SECONDS`
    (default 300) → `400 stale_webhook`.
  - `X-Webhook-Signature`: `sha256=<lowercase hex HMAC-SHA256>` where HMAC key
    is `WEBHOOK_SECRET` and message is `timestamp + "." + raw body bytes`.
    Must be computed over the exact raw bytes. Missing `WEBHOOK_SECRET` →
    `503 auth_not_configured`. Mismatch → `401 invalid_webhook_signature`.
- Body JSON (`ReleasePayload`): `event_id`, `version`, `tag`, `channel`,
  `force_update` (bool; explicit `null` → `400 invalid_force_update`),
  `release` (GitHub Release: `id`, `tag_name`, `body`, `published_at`,
  `draft`, `assets[{name,size,digest,browser_download_url}]`), `catalog`
  (`version`, `files[{filename,size,sha256,downloadUrl}]`,
  `artifacts[{filename, kind, platform, architecture, targetPlatforms |
  target_platforms, signatureFilename | signature_filename, variant,
  display_name, sort_order, is_public}]`).
- Validation rules:
  - `event_id` non-empty, ≤255 bytes.
  - `version` strict SemVer; `tag == "v"+version`; channel `release`/`beta`.
    `release` channel rejects prerelease (`400 prerelease_release`); `beta`
    channel requires prerelease (`400 stable_beta`).
  - `release` required, `draft` must be `false` (explicit boolean), `tag_name
    == tag`, numeric `id > 0`, `published_at` parses RFC3339Nano (stored UTC),
    asset names non-empty and unique.
  - `catalog.version == version`, `files` and `artifacts` present (non-nil),
    at least one artifact. Each file: safe single-component filename, not
    `manifest.json`, must match a unique GitHub asset; asset `digest` must be
    `sha256:<64 hex>`; size and lowercase SHA-256 must match both asset and
    catalog file; `downloadUrl` must equal the asset URL and match exact
    GitHub release URL `https://github.com/Axolotl-Launcher/Axolotl/releases/download/<escapedTag>/<escapedFilename>`
    with no query/fragment/userinfo.
  - Every artifact references a catalog file; artifact filenames unique. `kind`
    defaults to `updater`; allowed `updater|installer|portable` (else `400
    invalid_artifact_kind`). `architecture` defaults `x86_64`, or `aarch64` if
    platform contains `aarch64`; allowed `x86_64|aarch64|universal`. Platform
    must be one of updater platforms or package platforms.
  - `variant` ≤32 runes, `display_name` ≤160 runes (defaults to filename).
  - Updater artifacts: platform/architecture compatible per
    `UpdaterSupports`; `targetPlatforms` (or snake_case) must be non-empty,
    unique within the artifact, every target compatible with architecture,
    include the artifact's own `platform`, and no two updater artifacts may
    claim the same target platform (else `400 duplicate_artifact`). Missing
    `signatureFilename` or value ≠ `filename+".sig"` → `400 missing_signature`.
    Signature file must exist in catalog, size ≤65536 bytes (`400
    github_asset_too_large`). Signature content is downloaded during publish
    and must match size + SHA-256, be valid UTF-8, non-empty after trim
    (`github_asset_integrity_failed` / `invalid_signature`). Signature value is
    stored on the updater artifact's `signature`; a catalog file referenced as
    a signature attachment becomes an artifact row `kind:"signature"`,
    `is_public:false`, `display_name:filename`,
    `content_type:"application/octet-stream"`.
  - Any catalog file not used by an artifact or signature attachment →
    `400 invalid_catalog`. Non-updater artifacts may still reference a
    signature file (`signatureFilename`), which marks it as attachment.
  - `content_type` = `mime.TypeByExtension(ext)`, fallback
    `application/octet-stream`. `relative_path = dist/<version>/<filename>`.
- Idempotency / conflicts:
  - Same `event_id` + same raw-body SHA-256 while existing status is
    `processed` → `200 {"status":"processed","idempotent":true}`.
  - Same `event_id` + different body hash → `409 webhook_event_conflict`.
  - Same `event_id` previously failed: retry allowed (row reset to
    processed/failed on outcome).
  - Version already `published` → `409 version_immutable` (must delete first).
    Version with pending quarantine cleanup → `409 version_cleanup_pending`.
    Concurrent mutation of same version → `409 version_busy`.
  - Existing artifacts of the same filename with changed size/sha256 → `409
    artifact_exists`.
  - Success → `200 {"status":"published","version":"<version>"}` (no
    `Cache-Control` header explicitly set on webhook success).
  - Failure updates `webhook_event.status="failed"` + `error_message` (best
    effort).
- Side effects: upserts version (status published, notes = release body,
  release tag/id, published_at, force_update, clears revocation), replaces
  artifacts preserving IDs of unchanged filenames, computes channel pointers
  (`release` + `beta`: highest eligible published version with a signed valid
  updater and non-nil published_at), writes `manifest.json`, marks the webhook
  event processed (publish writes no admin audit row; `commit(tx, "publish")`
  only names the fault-injection seam), invalidates `/latest` cache,
  and triggers retention prune when local distribution is active.
- Downloads for updater artifacts rely on `signature` being non-empty; the
  updater `.sig` file itself is also served at `/dist/<version>/<file>.sig`
  because it is attached to a public updater (`read.go:252-258`).

### 1.8 Admin API and AxoAdmin proxy whitelist

Sources: `httpapi/write.go:31-143`, `service/admin.go`,
`service/service.go:54-71,199-227,362-398`, `docs/API.md:159-185`,
`AxoAdmin/lib/api/update-server.ts`.

**Common admin request rules**

- `Authorization: Bearer <ADMIN_TOKEN>` (§1.1).
- Version path param must be strict SemVer before anything else → `400
  invalid_version`.
- Body may be empty or JSON object with optional `operator` (default `admin`;
  must be string, trimmed non-empty, 1–128 runes) and `reason` (must be a
  string). `null` for either → `400 invalid_admin_metadata`; non-object or
  invalid JSON → `400 invalid_admin_metadata`. Other keys ignored unless
  relevant.
- Per-version mutation lock: concurrent same-version operations → `409
  version_busy`.
- Successful write responses (`revoke`, `restore`, `force-update`, `delete`,
  `cleanup`) set `Cache-Control: no-store`; webhook success does not.
- Audit log row fields: `operator`, `action`, `channel`, `version`, `reason`,
  `request_id`, `ip_address`, `created_at` (`model.AuditLog`; docs/API.md:180).

**Endpoints**

| Endpoint                                          | Behavior / response                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| ------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `POST /api/admin/versions/:version/revoke`        | Missing version → `404 version_not_found`. Sets `status=revoked`, `revoked_at=now`, `revoke_reason=reason`; recomputes channel pointers; audit `revoke`; invalidates cache; prunes dist; returns `{"status":"revoked","version":"..."}`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `POST /api/admin/versions/:version/restore`       | Validates every artifact is `ArtifactValid` and every updater is `Signed`; failure → `400 artifact_validation_failed`. Sets `status=published`, clears revocation; pointer recompute; audit `restore`; invalidates cache; prunes dist; returns `{"status":"published","version":"..."}`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `PATCH /api/admin/versions/:version/force-update` | Body must include non-null boolean `force_update` else `400 invalid_force_update`. Version must be `published` or `revoked` else `409 invalid_version_state`. Reads local `manifest.json`: missing → `409 manifest_unavailable`; invalid JSON or `version` mismatch → `409 invalid_manifest`. If value unchanged returns `{version,status,force_update,idempotent:true}` without audit or manifest write. Otherwise updates DB + manifest (`force_update`), audit `force_update_enabled` / `force_update_disabled`, commit; commit failure restores old manifest and returns `500 force_update_failed`. Returns `{version,status,force_update,idempotent:false}`. Does not change status of revoked versions.                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `DELETE /api/admin/versions/:version`             | If version missing and quarantine absent → `404 version_not_found`. If quarantine exists → `409 version_cleanup_pending`. Active quarantine path: `<Dir(DIST_ROOT)>/.<Base(DIST_ROOT)>-deletions/<sha256(version) hex>`. Deletes webhook events where `version = :version`, plus legacy `version IS NULL AND event_id = "github-<tag>-<id>"` when tag+id present; deletes version (cascades artifacts); recomputes pointers; audit `delete_version`; moves version dir to quarantine before commit (commit failure moves it back, else `500 version_delete_failed`); deletes quarantine after commit. Response: `{status:"deleted", version, idempotent:false, deleted_artifacts, deleted_webhook_events, channel_pointers, files_cleanup_pending}`. Cleanup failure still returns 200 with `files_cleanup_pending:true`. Idempotent retry with version absent + quarantine present: cleans it and returns `{status:"deleted",version,idempotent:true,files_cleanup_pending:false}` (cleanup error → `500 version_cleanup_failed`). Deleting an already absent version with no quarantine → 404. Audit and analytics rows are kept. |
| `POST /api/admin/versions/:version/cleanup`       | Refuses if version exists → `409 version_exists` (protects republished versions). Removes quarantine dir if present; returns `{status:"deleted",version,idempotent:true,files_cleanup_pending:false}` even if nothing to clean. Removal failure → `500 version_cleanup_failed`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `GET /api/admin/audit-logs`                       | `{"logs":[...]}` ordered `created_at DESC`; all audit rows (no pagination/filter).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `GET /api/admin/stats*`                           | §1.10.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |

**AxoAdmin update-server proxy whitelist** (`AxoAdmin/lib/api/update-server.ts`)

The admin console proxies through `/api/...` routes using this table; every
other path/method/query parameter is rejected (404 `not_found`, 400
`invalid_query`). Upstream = update server origin; the browser never receives
the upstream token. Query-parameter whitelist per route:

| Method | AxoAdmin path                    | Auth   | Upstream                                    | Allowed query params                                                                   |
| ------ | -------------------------------- | ------ | ------------------------------------------- | -------------------------------------------------------------------------------------- |
| GET    | `health`                         | public | `/api/health`                               | —                                                                                      |
| GET    | `versions`                       | public | `/api/versions`                             | —                                                                                      |
| GET    | `versions/:version`              | public | `/api/versions/:version`                    | —                                                                                      |
| GET    | `latest`                         | public | `/latest`                                   | `channel`, `platform`, `current_version`                                               |
| GET    | `downloads/latest`               | public | `/api/downloads/latest`                     | `channel`, `include_updater`, `include_revoked`                                        |
| GET    | `downloads/:version`             | public | `/api/downloads/:version`                   | `include_updater`, `include_revoked`                                                   |
| GET    | `audit-logs`                     | admin  | `/api/admin/audit-logs`                     | —                                                                                      |
| POST   | `versions/:version/revoke`       | admin  | `/api/admin/versions/:version/revoke`       | —                                                                                      |
| POST   | `versions/:version/restore`      | admin  | `/api/admin/versions/:version/restore`      | —                                                                                      |
| POST   | `versions/:version/cleanup`      | admin  | `/api/admin/versions/:version/cleanup`      | —                                                                                      |
| PATCH  | `versions/:version/force-update` | admin  | `/api/admin/versions/:version/force-update` | —                                                                                      |
| DELETE | `versions/:version`              | admin  | `/api/admin/versions/:version`              | —                                                                                      |
| GET    | `stats`                          | admin  | `/api/admin/stats`                          | `start`,`end`,`interval`,`limit`,`scheduled` + 33 stats filters (below) + `dimensions` |
| GET    | `stats/{overview,timeseries}`    | admin  | matching                                    | same minus `dimensions`                                                                |
| GET    | `stats/breakdown`                | admin  | matching                                    | same + `dimension` (required)                                                          |
| GET    | `stats/requests`                 | admin  | matching                                    | same + `cursor`                                                                        |
| GET    | `stats/meta`, `stats/status`     | admin  | matching                                    | —                                                                                      |

- The 33 stats filter names are:
  `route, method, host, scheme, http_version, tls_version, status_code,
  status_class, country, continent, region, city, asn, asn_org, client_ip,
  ip_version, user_agent, browser, browser_version, os, os_version,
  device_type, is_bot, referer_host, content_type, app_cache, error_code,
  channel, client_version, platform, target_version, include_updater,
  include_revoked`.
- Proxy-side validation: path `:version` must match its SemVer regex; channel
  in `release|beta`; platform in `{windows-x86_64, linux-x86_64, linux-aarch64,
  darwin-x86_64, darwin-aarch64}` (note: proxy list currently omits
  `windows-aarch64`); `include_updater`/`include_revoked` only literal
  `true`/`false`; non-GET requires same-origin `Origin`; `include_revoked=true`
  or admin routes force injecting
  `Authorization: Bearer <UPDATE_SERVER_ADMIN_TOKEN>`.
- Proxy error envelope is `{error:{code,message,request_id?}}` with
  `cache-control: no-store`. Admin audit action names emitted by proxy:
  `revoke`, `restore`, `cleanup_version`, `force_update`, `delete_version`.

### 1.9 Analytics collection and database views

Sources: `internal/analytics/observer.go`, `collector.go`, `storage.go`,
`requests.go`, `docs/ANALYTICS.md`, `docs/STATS_API.md`,
`internal/store/migrations/postgres/00002_analytics.sql`,
`00003_statistics.sql`, `00005_ua_classification.sql`, `00006_stats_snapshots.sql`.

**Capture whitelist** (`analytics.Extract`, `observer.go:21-132`)

- Captured paths: exactly `/latest`, or any path with prefix `/api/`. Includes
  HEAD, OPTIONS, unmatched `/api/*` routes (`route="unmatched"`), and error
  responses. `/dist/*` and `/api/...` trailing-slash variants are not
  captured. `/api/admin/stats` and `/api/admin/stats/*` are excluded by default
  unless `ANALYTICS_INCLUDE_STATS_REQUESTS=true`.
- Never persisted: full URL, query string, unknown parameters, request body
  fields, cookies, Authorization/token values, response bodies.
- Always captured base fields: `occurred_at` (request start UTC),
  `user_agent` (raw, `""` if missing), `route` (Gin route template or
  `unmatched`), `method`, `status_code`, `duration_us` (Gin handler duration
  including middleware measured around `c.Next`), `request_bytes` (bytes read
  from request body through `countedBody`), `response_bytes` (`max(0,
  c.Writer.Size())`; HEAD/204/304 normally 0), `host` (normalized: strip port,
  lowercase, trim spaces/brackets/dots; invalid or containing `/\`, NUL, CR/LF
  or space → null), `scheme` (`https` if Go TLS, else trusted peer's
  `X-Forwarded-Proto` when exactly `http`/`https`, else `http`),
  `http_version` (Go `Request.Proto`), `tls_version` (Go TLS version name if
  terminated in Go), `content_type` (parsed media type of response
  Content-Type), `referer_host` (only host from HTTP(S) Referer, normalized),
  `app_cache` (`hit`/`miss`/`bypass` for `/latest`), `error_code` (business
  error code if error envelope emitted), `client_ip` (resolved, canonical
  `Unmap` IP string; invalid → NULL), `ip_version` (4 or 6).
- Route-specific whitelist (`docs/ANALYTICS.md:31-41`):
  - `/latest`: `channel` (default `release` when absent/invalid? default
    `release` is taken when query/header absent, so stored as `release` if
    neither supplied; invalid value → NULL), `client_version` (default none;
    from `X-Axolotl-Version`/`current_version` when valid SemVer), `platform`
    (only one of the 6 known platforms, else NULL). Header value takes
    precedence over query when non-empty.
  - `/api/downloads/latest`: `channel` (query only, default `release`,
    invalid → NULL), `include_updater`, `include_revoked` (each defaults to
    `false` when omitted; literal true/false case-insensitive stored as bool;
    anything else → NULL).
  - `/api/downloads/:version`: `include_updater`, `include_revoked` same
    defaults; plus `target_version`.
  - Any route with a `:version` param whose value is strict SemVer:
    `target_version`.
  - All other captured routes: base fields only.
  - `channel`, `client_version`, `platform`, `target_version`,
    `include_updater`, `include_revoked` are NULL when not applicable/invalid
    (not defaulted) for other routes.
  - Fallback: if `client_version` is still NULL, parse app version from
    `Axolotl`-style User-Agent (`applicationVersion`).
- Processing pipeline: in-memory queue (default 10,000), dropped when full;
  flush every 1s or every 500 events; retries with backoff on DB failure;
  graceful shutdown flush up to `ANALYTICS_SHUTDOWN_SECONDS` (10s); events can
  be lost on crash. UA dictionary deduped by SHA-256; UA classification
  (browser/browser_version/os/os_version/device_type/is_bot) added in
  background. Geo fields populated from optional local DBs (QQWry → MaxMind →
  optional rate-limited ip-api fallback).

**Retention and views**

- Raw events retained 14 days; UTC-day partitions under
  `analytics.request_events` (PK `(occurred_at,id)`), maintained hourly;
  expired partitions dropped; views also enforce
  `occurred_at >= CURRENT_TIMESTAMP - INTERVAL '14 days'` strictly.
- Internal tables: `analytics.request_events`, `analytics.user_agents` (UA
  dictionary), `analytics.stats_snapshots` (SQLite equivalents
  `analytics_requests_v1`, `analytics_stats_snapshots`). External readers get
  only view SELECT.
- `analytics.requests_v1` columns (12): `occurred_at timestamptz`, `id bigint`,
  `client_ip text nullable`, `user_agent text`, `route text`, `channel text
  nullable`, `client_version text nullable`, `platform text nullable`,
  `target_version text nullable`, `include_updater boolean nullable`,
  `include_revoked boolean nullable`.
- `analytics.requests_v2` columns = v1 + `method`, `status_code`,
  `duration_us`, `request_bytes`, `response_bytes`, `host`, `scheme`,
  `http_version`, `tls_version`, `content_type`, `referer_host`, `app_cache`,
  `error_code`, `ip_version`, `country`, `continent`, `region`, `city`,
  `latitude`, `longitude`, `asn`, `asn_org`, `browser`, `browser_version`,
  `os`, `os_version`, `device_type`, `is_bot`. Both views expose 14-day
  horizon; `id` is not a gap-free cursor; external pagination uses
  `(occurred_at,id)`.
- Collector counters (`written`, `failed_batches`, `dropped`, `queue_length`)
  exposed via `/api/admin/stats/status`.

### 1.10 Stats API v2

Sources: `httpapi/stats.go`, `analytics/query.go`, `statistics.go`,
`snapshots.go`, `docs/STATS_API.md`.

- All endpoints: GET + HEAD, admin Bearer, `Cache-Control: no-store`, no CORS.
  Concurrency gate = 2 simultaneous queries (`429 stats_busy` beyond that);
  query timeout `STATS_QUERY_TIMEOUT_SECONDS` (default 15, 1–120) →
  `503 stats_timeout`. Error codes: `400 invalid_stats_query`,
  `401 invalid_admin_token`, `429 stats_busy`/`rate_limited`,
  `503 stats_timeout`.
- Query parameters (`ParseQuery`): `start`, `end` (RFC3339Nano with timezone,
  default last 24h, half-open `[start,end)`); `end` > now+1m → 400, small
  future skew clamped to now; start before 14-day retention boundary clamped
  and `window.retention_clamped=true`; entirely expired/inverted → 400;
  `interval` one of `auto,1m,5m,15m,1h,6h,1d` (default auto, targets ≤240
  points; explicit max 2000 buckets); `limit` 1–1000 (default 20; default 100
  for `requests`; dashboard uses same limit for each breakdown); `dimension`
  required for breakdown; `dimensions` CSV max 8 for dashboard (default
  `route,status_code,country,browser,os,device_type,channel,client_version`);
  `scheduled=true` requests the matching scheduled preset; any of 33 dimension
  names as exact-match filters; `cursor` (requests only, max 2048 chars,
  base64url JSON `{Start,End,At,ID,FilterHash}`, keeps original window and
  filters).
- Common envelope for overview/timeseries/breakdown/requests/dashboard:
  ```json
  {
    "schema_version": 2,
    "scope": "origin",
    "generated_at": "...",
    "window": {
      "start": "...",
      "end": "...",
      "interval": "15m",
      "interval_seconds": 900,
      "filters": {},
      "retention_clamped": false
    },
    "data": {}
  }
  ```
- Endpoints & `data`:
  - `/api/admin/stats` — `{overview, timeseries, breakdowns}`.
  - `/api/admin/stats/overview` — overview metrics: `requests`,
    `unique_ips`, `unique_user_agents`, `requests_per_second`,
    `status_1xx..status_5xx`, `status_samples`, `error_rate`,
    `rate_limited_requests`, `access_denied_requests`, `request_bytes`,
    `response_bytes`, `request_byte_samples`, `response_byte_samples`,
    `duration_samples`, `avg_duration_ms`, `max_duration_ms`,
    `latency.{p50_ms,p90_ms,p95_ms,p99_ms}`, `bot_requests`, `bot_samples`,
    `country_samples`, `app_cache_hits/misses/bypass`,
    `app_cache_hit_rate`. Timeseries/breakdown omit `latency`; empty buckets
    have 0 counts/bytes and null durations/ratios.
  - `/api/admin/stats/timeseries` — ascending time points (empty buckets
    filled).
  - `/api/admin/stats/breakdown?dimension=` — `{dimension, items:[{value,
    ...metrics}], total_requests, other_requests, limit}`, items sorted by
    requests desc; `other_requests` = count beyond top N.
  - `/api/admin/stats/requests` — `{items, next_cursor, has_more, limit}`,
    descending `(occurred_at,id)`. Items contain v1 fields + all v2 HTTP/geo/UA
    fields. `next_cursor` opaque; on next page omit start/end and keep filters;
    changing window/filter or full expiry → 400.
  - `/api/admin/stats/meta` — no window envelope; `{schema_version:2,
    scope:"origin", retention_days:14, dimensions, intervals, metrics,
    capabilities{traffic,performance,user_agents,geoip_city,geoip_asn,
    application_cache,edge_cache:false,edge_waf:false,dns:false,
    download_completion:false}, collection_paths:["/latest","/api/*"],
    includes_stats_requests, unique_ip_semantics, sampling, bytes_semantics,
    latency_semantics, unknown_metrics}`.
  - `/api/admin/stats/status` — `{schema_version:2, data:{retention_days:14,
    requests, requests_with_http_metrics, oldest_request, newest_request,
    generated_at, scheduled_snapshot:true, enabled, scope,
    collector_attached, collector:{written,failed_batches,dropped,
    queue_length}}}`. Uses the 14-day snapshot; returns 202 when unavailable.
- Dimension names (33): `route, method, host, scheme, http_version,
  tls_version, status_code, status_class, country, continent, region, city,
  asn, asn_org, client_ip, ip_version, user_agent, browser, browser_version,
  os, os_version, device_type, is_bot, referer_host, content_type, app_cache,
  error_code, channel, client_version, platform, target_version,
  include_updater, include_revoked`.
- Special display/filter values used only in stats API responses/filters:
  `browser=Axolotl`, `browser_version=@application`, `os=@not_provided`,
  `referer_host=@application|@direct`, `content_type=@empty`,
  `error_code=@none|@http_error`,
  `include_updater/include_revoked=@not_applicable` (non-catalog routes).
  Raw DB view keeps NULLs/raw values.
- Scheduled snapshots: presets for `1h, 6h, 24h, 3d, 7d, 14d` computed for
  overview + timeseries + all whitelist dimensions (top 100 each), stored in
  `analytics.stats_snapshots` (keyed by hours string), refreshed at startup
  and hourly by `serve` only (never triggered by HTTP), PostgreSQL advisory
  lock, atomic per preset, retry after 1 min on failure, max one background
  task, per-range timeout 10 min. Snapshot eligible only for unfiltered
  preset ranges (end within 2 min of now, or `scheduled=true`), `limit<=100`,
  interval omitted/auto, kind != requests. Snapshot responses add
  `cache:{scheduled:true, refresh_seconds:3600, stale:<age>1h>}` and their
  `window` is the actual snapshot window. If no snapshot / expired (>3h) →
  `202 {"status":"pending","code":"stats_warming","message":"..."}` with
  `Retry-After: 5` (not the standard error envelope) for `/stats` and
  `/stats/status`. Filtered/custom/exact queries fall back to live SQL.

### 1.11 Environment variables and defaults

Sources: `internal/config/config.go`, `.env.example`, `docs/*`.
No real secrets here; values in `<...>` are placeholders.

| Variable                                   | Default (`config.Default()`)         | Notes                                                                                                    |
| ------------------------------------------ | ------------------------------------ | -------------------------------------------------------------------------------------------------------- |
| `APP_ENV`                                  | `development`                        | one of `development`, `test`, `production`                                                               |
| `DATABASE_URL`                             | `sqlite://instance/update-server.db` | production requires `postgres://` or `postgresql://`; dev auto-migrates                                  |
| `DIST_ROOT`                                | `dist`                               | resolved to absolute path; also used for manifests/staging                                               |
| `PUBLIC_BASE_URL`                          | `https://update.axlmc.org`           | trailing slash stripped; valid http(s) URL, no userinfo/query/fragment                                   |
| `DIST_PUBLIC_BASE_URL`                     | empty                                | optional; advertised download base; falls back to `PUBLIC_BASE_URL`; must not collide with `DIST_SERVER` |
| `DIST_SERVER`                              | empty                                | external 302 mode; must not equal `PUBLIC_BASE_URL` or `DIST_PUBLIC_BASE_URL` endpoint+path              |
| `DIST_CLOUDFLARE_ONLY`                     | `true`                               | boolean                                                                                                  |
| `DIST_ORIGIN_SECRET`                       | empty                                | if set: ≥32 chars, no whitespace                                                                         |
| `UPDATE_SERVER_HOST`                       | `127.0.0.1`                          | listen host                                                                                              |
| `UPDATE_SERVER_PORT`                       | `8082`                               | 1–65535                                                                                                  |
| `ADMIN_TOKEN`                              | empty                                | production rejects empty/`change-*`/`dev-only-change-me`                                                 |
| `WEBHOOK_SECRET`                           | empty                                | same production rule                                                                                     |
| `MAX_UPLOAD_SIZE`                          | `536870912` (512 MiB)                | request body byte cap                                                                                    |
| `WEBHOOK_MAX_AGE_SECONDS`                  | `300`                                | ± timestamp window                                                                                       |
| `RATE_LIMIT_PER_MINUTE`                    | `120`                                | `/api/*` per IP; `0` disables                                                                            |
| `LATEST_CACHE_SECONDS`                     | `30`                                 | `/latest` app cache + HTTP s-maxage; `<0` invalid, `0` disables cache                                    |
| `LATEST_CDN_HEADER_CACHE_KEY`              | `false`                              | allow shared CDN caching for header-variant requests                                                     |
| `TRUSTED_PROXY_CIDRS`                      | `127.0.0.1/32,::1/128`               | CSV; invalid CIDR fails startup; env present-but-empty clears list                                       |
| `GITHUB_DOWNLOAD_CONNECT_TIMEOUT_SECONDS`  | `10`                                 |                                                                                                          |
| `GITHUB_DOWNLOAD_READ_TIMEOUT_SECONDS`     | `60`                                 |                                                                                                          |
| `GITHUB_DOWNLOAD_RETRIES`                  | `3`                                  | 0–10                                                                                                     |
| `GITHUB_ARTIFACT_DOWNLOAD_TIMEOUT_SECONDS` | `1800` (30m)                         | 1–86400                                                                                                  |
| `ANALYTICS_ENABLED`                        | `true`                               | false stops capture, retention queries still work                                                        |
| `ANALYTICS_QUEUE_SIZE`                     | `10000`                              | ≥1                                                                                                       |
| `ANALYTICS_BATCH_SIZE`                     | `500`                                | 1–1000                                                                                                   |
| `ANALYTICS_FLUSH_SECONDS`                  | `1`                                  | >0                                                                                                       |
| `ANALYTICS_SHUTDOWN_SECONDS`               | `10`                                 | >0                                                                                                       |
| `ANALYTICS_INCLUDE_STATS_REQUESTS`         | `false`                              | include `/api/admin/stats*` in analytics                                                                 |
| `ANALYTICS_GEOIP_CITY_DB`                  | empty                                | MaxMind-compatible city MMDB path                                                                        |
| `ANALYTICS_GEOIP_ASN_DB`                   | empty                                | ASN MMDB path                                                                                            |
| `ANALYTICS_QQWRY_DB`                       | empty                                | QQWry IPDB path (China priority)                                                                         |
| `ANALYTICS_GEOIP_API_URL`                  | empty                                | optional online fallback; shared 40 req/60s rolling quota                                                |
| `STATS_QUERY_TIMEOUT_SECONDS`              | `15`                                 | 1–120                                                                                                    |

Config validation also rejects invalid ports, invalid URLs (userinfo, query,
fragment, whitespace, `..`), bad limits/timeouts, and missing production
secrets (`config.go:143-232`). CLI surface (`internal/cli/cli.go`): `serve`,
`db migrate|status|import-legacy --source <db> [--dry-run]|verify`,
`manifests rebuild`, `dist sync|prune`, `analytics maintain [--dry-run]`,
`analytics reclassify [--batch-size 100 --after-id N --dry-run]`,
`analytics relocate [--start --end --batch-size 500 --pause-ms 100 --after
--after-id N --dry-run]`.

### 1.12 Reusable Go test cases

All paths under `Axolotl-Update-Server/internal/`. Port these as acceptance
tests (names are original Go tests):

| Test file :: test                                                                                                             | Behavior locked in                                                                                                                                                                                                                                                                                                                                              |
| ----------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `domain/domain_test.go :: TestStrictSemverAndSelection`                                                                       | Rejects non-strict SemVer forms; release/beta eligibility; `1.10.0 > 1.9.9` (not lexicographic).                                                                                                                                                                                                                                                                |
| `domain/domain_test.go :: TestLegacyUniversalAndAmbiguity`                                                                    | Universal macOS updater maps to two platforms when alone, one when explicit Intel updater exists; conflicting platform entries rejected.                                                                                                                                                                                                                        |
| `config/config_test.go :: TestProductionAndDistValidation`                                                                    | Production rejects SQLite and missing secrets; rejects invalid `DIST_SERVER` (self-host, credentials, query, ftp, `..`).                                                                                                                                                                                                                                        |
| `config/config_test.go :: TestDistConfig`                                                                                     | Default Cloudflare guard on; `DIST_ORIGIN_SECRET` length check; env parsing of booleans/timeouts and rejection of invalid values.                                                                                                                                                                                                                               |
| `config/config_test.go :: TestDistributionPublicBaseURL`                                                                      | `DIST_PUBLIC_BASE_URL` trailing-slash trim, fallback to `PUBLIC_BASE_URL`, redirect-loop rejection with `DIST_SERVER`, invalid URL rejection.                                                                                                                                                                                                                   |
| `httpapi/server_test.go :: TestReleaseLifecycle`                                                                              | Publish release + beta; `/latest` dual darwin platforms via one universal updater, cache header, ETag → 304, beta channel, current_version → 204, header-over-query precedence, download catalog excludes updater by default + CORS, HEAD content-length, idempotent replay, force-update cache invalidation/idempotency, revoke → 204, restore → files served. |
| `httpapi/server_test.go :: TestRollbackAndCleanupRetry`                                                                       | Commit failure rolls back force-update manifest/DB; delete commit failure restores files; delete with cleanup failure returns `files_cleanup_pending:true` and retry completes idempotently.                                                                                                                                                                    |
| `httpapi/server_test.go :: TestPublishRollbackPreservesExistingManifest`                                                      | Failed publish commit keeps previous manifest and allows later successful publish.                                                                                                                                                                                                                                                                              |
| `httpapi/server_test.go :: TestBadInputsAndRemovedEndpoints`                                                                  | 400s for bad channel/version/force_update type; 404 removed artifacts PUT; 401 admin endpoints; OPTIONS downloads 200; error responses `no-store`; 413 body limit.                                                                                                                                                                                              |
| `httpapi/server_test.go :: TestSameVersionLockAndCacheConcurrency`                                                            | Busy version lock → 409; concurrent `/latest` reads stay 200.                                                                                                                                                                                                                                                                                                   |
| `httpapi/server_test.go :: TestTrustedIP`                                                                                     | Client IP trust chain: untrusted peer ignores headers; trusted peer walks XFF/CF header rules; invalid XFF falls back to peer; IPv4-mapped IPv6 unmapped.                                                                                                                                                                                                       |
| `httpapi/server_test.go :: TestDistRedirectAndRateLimit`                                                                      | `DIST_SERVER` preserves encoded `+`/space and query; rate limit 429 still gets CORS header on downloads.                                                                                                                                                                                                                                                        |
| `httpapi/server_test.go :: TestWebhookAuthentication`                                                                         | Rejects bad timestamp, stale (±window) timestamp and bad signature with typed `domain.Error`.                                                                                                                                                                                                                                                                   |
| `httpapi/updater_architecture_test.go :: TestUpdaterPlatformArchitectures`                                                    | Matrix of valid/invalid updater platform+architecture+targets (x64/aarch64 pairs valid; universal only darwin with both darwin targets; cross-arch and non-darwin universal rejected).                                                                                                                                                                          |
| `httpapi/windows_arm64_release_test.go :: TestWindowsARM64Release`                                                            | Publishes x64+ARM64 Windows release; `/latest` returns per-platform single-entry manifests, x64 clients keep getting x64 updater including on ARM requests, full manifest has both, catalogs have 6 downloads with x64 before ARM64 within kind, artifacts served match bytes.                                                                                  |
| `httpapi/download_order_test.go :: TestLegacyWindowsDownloadOrder`                                                            | Windows ordering: missing/unknown arch ranks with x64; legacy entry (even with higher sort_order/name) precedes x64 then aarch64 for installer and portable; stored architecture unchanged.                                                                                                                                                                     |
| `httpapi/dist_test.go :: TestDistCloudflareAccess`                                                                            | Cloudflare-only gate matrix: direct/forged headers 403; CF IPv4/IPv6 direct and via nginx 200; direct through nginx and malformed XFF 403; origin secret mismatch 403, match 200; `/latest` unaffected.                                                                                                                                                         |
| `httpapi/dist_test.go :: TestDistCacheRangeFallbackAndVisibility`                                                             | Artifact ETag/cache headers; HEAD; If-None-Match 304; Range+If-Range 206/content; wrong If-Range 200; 416 no-store; manifest mutable ETag after force-update; missing published artifact → GitHub 302 without query, GET+HEAD; unknown → 404; private artifact + its sig → 404; revoked missing → 404.                                                          |
| `httpapi/dist_test.go :: TestDistThreePerChannelAndSync`                                                                      | Four release + four beta publishes keep DB rows all 8 but only 3 each on disk; pruned files return GitHub 302; manifests remain; `SyncDist` restores missing retained artifact and does not resurrect pruned version.                                                                                                                                           |
| `httpapi/dist_test.go :: TestDistPublicationFailureLeavesNoPackages`                                                          | Download failure, integrity failure and commit failure leave no package/manifest files and no `.staging` leaks.                                                                                                                                                                                                                                                 |
| `httpapi/dist_domain_test.go :: TestDedicatedDistributionDomain`                                                              | `DIST_PUBLIC_BASE_URL` rewrites URLs in `/latest`, version manifest files, download catalogs, and survives `Rebuild`/`VerifyManifests`.                                                                                                                                                                                                                         |
| `httpapi/cleanup_test.go :: TestCleanupCannotDeleteRepublishedVersion`                                                        | Cleanup returns 409 `version_exists` for live version and after republish; delete with cleanup failure leaves pending flag; cleanup retry is idempotent.                                                                                                                                                                                                        |
| `httpapi/capture_test.go :: TestExpandedRequestCapture`                                                                       | Captured `/latest` includes status/duration/response bytes/referer host/scheme (from untrusted header stays http), app cache miss→hit, request bytes for admin PATCH, unmatched route with error code, no secrets stored.                                                                                                                                       |
| `httpapi/stats_test.go :: TestStatisticsEndpoints`                                                                            | All stats endpoints 401 without Bearer, 200 + `no-store` with Bearer and JSON shape; overview counts; invalid dimension/filter/query → 400.                                                                                                                                                                                                                     |
| `httpapi/snapshots_test.go :: TestSnapshotReadDoesNotStartMaintenance`                                                        | Unwarmed stats/dashboard/status return 202 without creating snapshot rows; refresh then serves snapshot with `cache.scheduled`, dimensions, and requests remain live.                                                                                                                                                                                           |
| `service/dist_test.go :: TestArtifactStreamIntegrityAndHTTPFailures`                                                          | Stream download verifies exact size and SHA-256, rejects truncated/oversize/wrong digest/404/429, requests identity encoding.                                                                                                                                                                                                                                   |
| `service/dist_test.go :: TestArtifactRetryTruncatesStagingFile`                                                               | Truncated first response is retried with staging file truncated so final bytes match expected package.                                                                                                                                                                                                                                                          |
| `service/dist_test.go :: TestDistPathAndRedirectValidation`                                                                   | Unsafe path names rejected; redirect hosts outside github.com/release-assets/objects.githubusercontent.com or non-https/port/userinfo rejected; GitHub URL escapes `+`/space and has no query.                                                                                                                                                                  |
| `service/signature_test.go :: TestFetchSignatureIntegrityAndLimits`                                                           | Signature fetch accepts whitespace-padded UTF-8 when size/hash match; rejects invalid UTF-8, blank, wrong digest, wrong size, >64 KiB.                                                                                                                                                                                                                          |
| `service/signature_test.go :: TestAssetURLValidation`                                                                         | Accepts exact escaped GitHub release URL with `+` in tag/file; rejects http, foreign host, query.                                                                                                                                                                                                                                                               |
| `analytics/analytics_test.go :: TestStorageDedupRetentionAndView`                                                             | UA dedupe rows, IPv4-mapped canonicalization in view, 14-day strict horizon, maintenance dry-run non-mutation, partition cleanup.                                                                                                                                                                                                                               |
| `analytics/analytics_test.go :: TestExtractWhitelist`                                                                         | Parameter whitelist/header precedence/invalid→NULL/defaults, unmatched route, base-only for `/api/health`, `/dist` and `/latest/` excluded.                                                                                                                                                                                                                     |
| `analytics/analytics_test.go :: TestCollectorFlushAndShutdown`, `TestCollectorBackpressureAndFailure`, `TestCollectorRetries` | Queue drop-on-full counters, batch flush on close, retry on sink failure, shutdown bounded by context.                                                                                                                                                                                                                                                          |
| `analytics/dimension_semantics_test.go :: TestDimensionMeaningAndMatchingFilters` etc.                                        | Special dimension values (`@application`, `@not_provided`, `@direct`, `@empty`, `@none`, `@not_applicable`) match filters and display consistently; historical UA reclassify; app OS resolution.                                                                                                                                                                |
| `analytics/permissions_test.go :: TestPostgresReaderViewOnly`                                                                 | Read-only Postgres role can select `analytics.requests_v1`/v2 but cannot read base tables or mutate.                                                                                                                                                                                                                                                            |
| `analytics/snapshots_test.go :: TestScheduledSnapshotsExactAndPersistent`                                                     | Scheduled snapshot values match live SQL, persist across reload, and respect preset eligibility.                                                                                                                                                                                                                                                                |
| `analytics/geolocation_test.go`, `enrich_test.go`, `relocate_test.go`                                                         | QQWry priority/country codes, shared Geo API quota/429 retention, async collection, UA classification, relocate dry-run/resume/concurrency.                                                                                                                                                                                                                     |
| `store/legacy_integration_test.go`, `statistics_migration_test.go`, `store_test.go`                                           | Legacy SQLite import preserves IDs/sequences/audit; analytics migration keeps views; migration idempotency.                                                                                                                                                                                                                                                     |

---

## 2. Announcements (`AxoAdmin` + `Axolotl` v1 client)

Sources: `AxoAdmin/lib/announcements/{schema,server,markdown}.ts`,
`AxoAdmin/app/api/public/announcements/route.ts`,
`AxoAdmin/app/api/admin/announcements/route.ts`,
`AxoAdmin/app/api/admin/announcements/[id]/route.ts`,
`Axolotl/apps/app-frontend/src/helpers/remote-announcements.ts`,
`Axolotl/apps/app-frontend/src/components/ui/RemoteAnnouncements.vue`.

### 2.1 Input validation (Zod, `lib/announcements/schema.ts`)

`announcementInput` is `.strict()` (unknown keys rejected):

| Field            | Rule                                                                             |
| ---------------- | -------------------------------------------------------------------------------- |
| `title`          | string, trimmed, 1–120 chars                                                     |
| `summary`        | trimmed string ≤300 or `null`; default `null`                                    |
| `content`        | trimmed string, 1–20000 chars                                                    |
| `type`           | `"modal" \| "notification"`                                                      |
| `priority`       | `"low" \| "normal" \| "high" \| "critical"`                                      |
| `starts_at`      | ISO datetime with offset or `null`; default `null` (routes fill `now` when null) |
| `ends_at`        | ISO datetime with offset or `null`; default `null`                               |
| `target_version` | trimmed string ≤80 or `null`; default `null`                                     |
| `target_channel` | `"stable" \| "beta" \| null`; default `null`                                     |
| `action_label`   | trimmed string ≤80 or `null`; default `null`                                     |
| `action_url`     | valid URL ≤2048, protocol `http:`/`https:` only, or `null`; default `null`       |

Cross-field rules: if `ends_at` set, must be strictly later than `starts_at`
(or `now` when `starts_at` null) else issue on `ends_at`; `action_label` and
`action_url` must both be present or both absent (issue on `action_url`).
`Announcement` = input + `{id: uuid, status: "draft"|"published"|"archived",
created_at, updated_at, published_at: string|null}`.

### 2.2 Storage row and admin API

- Storage is Supabase REST (`/rest/v1/announcements`) using
  `SUPABASE_URL` or `NEXT_PUBLIC_SUPABASE_URL` plus
  `SUPABASE_SERVICE_ROLE_KEY`; 10s fetch timeout; request body >40000 chars →
  413; bad JSON → 400. Missing env → 503 `公告数据库尚未配置`; connection error
  → 503 `公告数据库连接失败`; non-2xx from DB → 502 `公告数据库操作失败`.
- Row fields (from schema + selects + writes): `id` (uuid),
  `title`, `summary`, `content`, `type`, `priority`, `starts_at`, `ends_at`,
  `target_version`, `target_channel`, `action_label`, `action_url`,
  `status` (`draft|published|archived`), `created_by`, `created_at`,
  `updated_at`, `published_at`.
- Admin auth: `getAdminSession(request.headers)`; non-GET requests that carry
  an `Origin` header must have same-origin `Origin` (else 403 `不允许跨站修改公告`).
- `GET /api/admin/announcements`: all rows (`select=*`), `order=created_at.desc`,
  `limit=500`, `Cache-Control: no-store`; returns bare JSON array.
- `POST /api/admin/announcements`: validate with `announcementInput`, insert
  `{...input, starts_at: input.starts_at ?? now, status:"draft", created_by:
  session.identity.email ?? session.identity.name}` with Supabase
  `Prefer: return=representation`; returns created row, HTTP 201; audit
  `recordAudit(request, "create", "announcement", created.id, {title})`.
- `PATCH /api/admin/announcements/:id`:
  - `:id` must be UUID (else Zod 400).
  - Missing row → 404 `公告不存在`.
  - If body contains `action`: strict `{action: "publish"|"archive"|"draft"}`.
    `publish` when current `ends_at` is in the past → 400 `公告已过期，请先修改结束时间`.
    Sets `status`; on transition to published from non-published sets
    `published_at = now`.
  - Otherwise validates body as full `announcementInput`, fills
    `starts_at ??= now`.
  - Always sets `updated_at = now`; returns updated row + audits
    `update` (metadata `{title}`).
- `DELETE /api/admin/announcements/:id`: deletes row; empty response → 404
  `公告不存在`; success → 204 empty; audits `delete` with resource id only.
- Audit storage (`lib/audit.ts`): inserts into Supabase `audit_logs` with
  `actor_name`, `actor_email`, `action`, `resource_type` (`"announcement"`),
  `resource_id`, `details`. No-op if Supabase env missing.
- Error mapping (`lib/announcements/server.ts`): `ZodError` → 400
  `{"message":"<path>: <msg>；..."}`; `AnnouncementError` → JSON
  `{message}` with its status (default 503); otherwise `authFailure(error)`.
  No `Cache-Control: no-store` on admin errors except GET success explicitly
  uses it.

### 2.3 Public endpoint

`GET /api/public/announcements` (no auth) — `AxoAdmin/app/api/public/announcements/route.ts`:

- Reads published rows from Supabase: `select` =
  `id,title,summary,content,type,priority,starts_at,ends_at,target_version,target_channel,action_label,action_url,published_at,updated_at`;
  filter `status=eq.published`, `starts_at=lte.<now ISO>`,
  `or=(ends_at.is.null,ends_at.gt.<now ISO>)`, `order=published_at.desc`,
  `limit=200`.
- Then applies in JS:
  `(!item.target_version || item.target_version === query.get("version"))` and
  `(!item.target_channel || item.target_channel === query.get("channel"))`.
  Note: exact string equality against raw query values (`stable`/`beta` for
  channel); if the caller omits `version`/`channel`, only untargeted items
  pass.
- Sorts by priority rank `critical=3 > high=2 > normal=1 > low=0` descending;
  JS stable sort preserves DB `published_at.desc` within equal priority.
- Response: `200 {"announcements":[...]}` with headers:
  - `Cache-Control: public, max-age=7200, s-maxage=7200, stale-while-revalidate=86400`
  - `Cloudflare-CDN-Cache-Control: public, max-age=7200`
  - `CDN-Cache-Control: public, max-age=7200`
  - `Access-Control-Allow-Origin: *`
- Errors: `failure(error)` plus `Cache-Control: no-store` and
  `Access-Control-Allow-Origin: *`.
- Limitation to be aware of when reimplementing: the public endpoint selects
  200 rows before client-side filtering by version/channel (inherited
  behavior).

### 2.4 v1 client contract (`Axolotl`)

`RemoteAnnouncement` type (`remote-announcements.ts:4-16`):
`id: string`, `title: string`, `summary: string|null`, `content: string`,
`type: "modal"|"notification"`,
`priority: "low"|"normal"|"high"|"critical"`, `starts_at: string`,
`ends_at: string|null`, `published_at: string`, `action_url: string|null`,
`action_label: string|null`. Fields the server also returns (`updated_at`,
`target_version`, `target_channel`) are ignored by the client.

`parseAnnouncements(value)`:

- Returns `null` (whole payload rejected) if `value` is not an array or
  `value.length > 200`.
- For each entry: non-object entries are skipped. An entry is skipped
  (`continue`, not fatal) unless all hold:
  - `id` is a string, length ≤100, and not seen before (duplicates skipped);
  - `title` is a string, non-blank after trim, length ≤120;
  - `content` is a string, length ≤20000;
  - `summary` is null/undefined or string length ≤300;
  - `type` is exactly `modal` or `notification`;
  - `priority` is exactly `low`, `normal`, `high`, `critical`;
  - `starts_at` and `published_at` are strings parseable by `Date.parse`;
  - `ends_at` is null/undefined or a parseable date string;
  - `action_label` is null/undefined or string length ≤80;
  - `action_url` is null/undefined or passes `safeAnnouncementUrl`:
    string, `new URL()` succeeds, protocol `http:`/`https:`, and neither
    username nor `url.hash` fragment is set; returns `url.href`.
- Nullish optionals normalized to `null`. Output is sorted by priority rank
  descending, then `Date.parse(published_at)` descending; stable for ties.
- `isAnnouncementActive(item, now=Date.now())`:
  `Date.parse(starts_at) <= now && (!ends_at || Date.parse(ends_at) > now)`.
- `announcementKey(item)` = `item.id + ":" + item.published_at` (used for read
  tracking and dedupe across updates).

Fetching/query/caching (`RemoteAnnouncements.vue`):

- Endpoint: `VITE_AXO_ANNOUNCEMENTS_URL` if set, otherwise
  `https://admin.axlmc.org/api/public/announcements`.
  Query params set once per component: `version=<getVersion()>` (Tauri app
  version) and `channel=<getUpdateChannel() === "release" ? "stable" : "beta">`
  (every non-`release` value maps to `beta`).
- Request: `fetch(endpoint, { signal, credentials: "omit" })`, 10s abort
  timeout, no custom headers (no `x-version`/`x-channel` headers — query params
  only). Non-2xx response → silently return. Response text >4,500,000 chars →
  ignore. `JSON.parse(text)` then `parseAnnouncements(result.announcements)`;
  falsy result → ignore, keeping prior items/cache.
- Cached items: localStorage key
  `axolotl-remote-announcements-v2:cache:<endpoint.href>` storing
  `{savedAt: number, items: RemoteAnnouncement[]}`. Loaded before network
  fetch; used only if `savedAt` is within 24h (86,400,000 ms) and re-validated
  through `parseAnnouncements`. Cache load calls `sync(parsed, false)` (does
  not queue modals). Fresh network data writes this cache (errors ignored).
- Read state: localStorage key `axolotl-remote-announcements-v2` storing
  `{read: string[]}` (announcement keys), persisted slice keeps last 1,000
  keys. Opening/selecting marks read. Malformed localStorage ignored.
- Lifecycle: start deferred via `requestIdleCallback(timeout 2000)` or 500ms
  fallback; first refresh then a 15s interval that re-runs `sync(items,false)`
  and advances display queue (it does **not** refetch the endpoint). Unmount
  aborts in-flight fetch and clears timers.
- Display rules: `sync` filters `isAnnouncementActive`; stale selected item
  cleared; fresh `modal` items are queued if unread, or always if priority
  `critical`; notifications show an 8s startup notice once per session key
  when unread/active. Window events:
  `axolotl:remote-announcements-updated` (`detail: {items, unreadKeys}`) and
  `axolotl:open-remote-announcement-center`. Content is Markdown rendered via
  `renderString`; links intercept clicks and open through `safeAnnouncementUrl`
  - Tauri `openUrl`. `previewOnly` disables fetching/persistence.

---

## 3. Minecraft News (`Project-Sundial`)

Sources: `backend/owners/content/catalog/src/news.rs`,
`backend/owners/content/catalog/src/news/body.rs`,
`backend/owners/content/catalog/src/lib.rs`,
`frontend/app/src/panel/home/news.rs`, `config/parameters.toml`,
`tests/backend/owners/content/catalog/src/news.rs`,
`tests/backend/owners/content/catalog/src/news/body.rs`,
`tests/support/news.rs`.

### 3.1 Upstream search feed

- Endpoint constant (`news.rs:10`; registered as parameter `ENDPOINT` with
  owner `backend/owners/content/catalog/src/news.rs` in
  `config/parameters.toml`):
  `https://net-secondary.web.minecraft-services.net/api/v1.0/en-us/search?pageSize=24&sortType=Recent&category=News&newsOnly=true&geography=USA`
- Request: `MetadataHttp::desktop("DesktopNews/1.0")`, GET, `Accept:
  application/json`, appends `page=<number>` query pair (1-based; caller starts
  at 1). Only `MetadataResponse::Body(bytes)` accepted; other variant →
  `Error::Unavailable`. `MetadataError::Transport` → `Error::Offline`; all
  other metadata errors → `Error::Unavailable`.
- Response JSON shape (`serde` structs):
  ```json
  {
    "result": {
      "page": 1,
      "numFound": 31,
      "results": [
        {
          "title": "...",
          "description": "...",
          "author": "...",
          "url": "https://www.minecraft.net/en-us/article/one",
          "image": "https://.../image.jpg",
          "time": 1735689600
        }
      ]
    }
  }
  ```
  All six entry fields are optional (`Option<T>`); `time` is `Option<u64>`
  Unix seconds. Only `result` is required at top level; missing `result`,
  `results`, `page`, or `numFound` → deserialization failure →
  `Error::InvalidResponse`.
- `parse(bytes, number)` validation:
  - `search.page == number`, `number != 0`, `search.results.len() <= 24`,
    else `Error::InvalidResponse` (test expects requesting page 2 against a
    payload with `page: 1` to fail).
  - `more = (number as u64) * 24 < numFound && !results.is_empty()`.
  - Each entry converted via `article()`; invalid entries are dropped
    individually: `url` missing or fails `article_url`, or `title` missing or
    blank → skip. `description`/`author` default `""`. `image` kept only if it
    parses as an official Minecraft URL, else `None`. `time` preserved as
    `Option<u64>`.
  - Result `articles` sorted by `time` descending (`Reverse(item.time)`; items
    with `Some` time precede `None`).
- `article_url(raw)`:
  - URL is official iff `minecraft_site(url)`: scheme `https`, host exactly
    `www.minecraft.net`, no explicit port, no username, no
    fragment (`url.fragment().is_none()`, `lib.rs:18-24`). Also used for images.
  - Path must start with `/en-us/article/` and the path trimmed of trailing `/`
    must not end with `/article` (rejects `/en-us/article/` and empty slug).
    URL normalization means `/en-us/article/../store` does not match.
  - Query and fragment are removed; returned canonical URL has no query/fragment
    (e.g. `https://www.minecraft.net/en-us/article/story?ref=feed#chapter` →
    `https://www.minecraft.net/en-us/article/story`).
- Entry text decoding (`decode`, `symbol`): decodes a fixed entity set `amp`,
  `apos`, `quot`, `lt`, `gt`, `nbsp` (→ space), `rsquo`, `lsquo`, `mdash`,
  `ndash`, `hellip`, plus numeric decimal (`&#39;`) and hex (`&#x21;`)
  references (control chars rejected); unknown `&` sequences are kept as-is,
  scanning up to 14 chars after `&` for `;`. Example test: `"It&#39;s A &amp;
  B &#x21;"` → `"It's A & B !"`.
- Public API: `page(number) -> Result<Page, Error>` where
  `Page { articles: Vec<Article>, more: bool }` and
  `Article { title: String, description: String, author: String, url: String,
  image: Option<String>, time: Option<u64> }`.

### 3.2 Article body fetch and HTML extraction

- `read(raw: &str) -> Result<Body, Error>`:
  - `base_url = article_url(raw)` (same official URL rule), else
    `Error::InvalidResponse`.
  - GET `base_url` with the same desktop HTTP client, `Accept: text/html`.
  - Bytes must be valid UTF-8, else `Error::InvalidResponse`.
  - `body::extract(source, &base_url)` → `Ok(Body { html, base_url })`;
    `base_url` is the canonical article URL with query/fragment stripped (used
    by clients to resolve relative links).
- `body::extract(source, base)` rules (`news/body.rs`):
  - Parse full HTML5 document. Walk nodes in document order; track
    `inside = inside || class(node, "article-section")`. Only when `inside`
    is true and node has class token `article-text` or `article-media`, take
    that node as one output block and do not descend into it further in the
    outer walk. Class match is exact token match in the `class` attribute.
  - Block serialization (`append`): clean tree recursively then serialize with
    default html5ever options, append `\n` after each block. Max accumulated
    output 2 MiB (checked after each block) → `Error::InvalidResponse`. If no
    blocks produced → `Error::InvalidResponse`.
  - Cleaning (`keep` / `clean_children`):
    - Text nodes always kept.
    - Allowed elements: `img`, `iframe`, `a`, `div`, `span`, `p`, `br`, `hr`,
      `b`, `strong`, `em`, `i`, `u`, `s`, `sup`, `sub`, `code`, `pre`,
      `blockquote`, `ul`, `ol`, `li`, `h1`–`h6`, `figure`, `figcaption`,
      `picture`, `table`, `thead`, `tbody`, `tr`, `td`, `th`. Any other
      element (including `script`, `style`, `button`, `header`, `footer`,
      `video`, `source`) returns false and is dropped with its subtree.
    - For allowed non-media elements all attributes are cleared.
    - For `img`/`iframe`/`a`: keep only `title`, `alt`, and `src`/`href`
      (`href` for `a`, `src` otherwise). URL resolved via `base.join(trim)`;
      reject empty, any username, any fragment. `img` must pass
      `minecraft_site` (official HTTPS www.minecraft.net, no port);
      `iframe` must be `https` (any host); `a` must be `http` or `https`.
      Failed URL clears attributes (for `a` the element itself remains, for
      media it is dropped since no visible content).
    - Recursion depth limit 64: at depth ≥64 children are cleared, subtree
      dropped.
    - Visibility: a block is kept only if it has non-whitespace text, a
      visible media element (`img`/`iframe` with allowed URL), or a restored
      linked thumbnail. An `<a>` whose only visual child is a filtered
      `img`/`picture` (e.g. YouTube thumbnail) is restored as a text link:
      children replaced with the href text, empty
      `data-axolotl-thumbnail=""` attribute added, keeping the `href`. This is
      the tested "video link" behavior: a link to a youtu.be video wrapping an
      untrusted thumbnail survives as
      `<a href="..." data-axolotl-thumbnail="">https://...</a>`.
    - Order of surviving blocks is document order (test asserts heading → text
      → caption → list order). Outside `article-section` content (header,
      footer) is dropped.
- Error variants (`news.rs:34-48`): `Offline` (transport failure),
  `InvalidResponse` (bad JSON, page mismatch, bad URL, non-UTF-8, empty or
  > 2 MiB body, invalid DOM/serialize/UTF-8), `Unavailable` (non-body metadata
  > response or non-transport metadata errors). No timeout/HTTP-status-specific
  > variants.

### 3.3 Configuration keys and client use

- `config/parameters.toml`:
  - `ENDPOINT` — `backend/owners/content/catalog/src/news.rs`, value = upstream
    search URL above; summary "Endpoint of the Minecraft news feed."
  - `SITE` — `frontend/app/src/panel/home/news.rs`, value =
    `https://www.minecraft.net/en-us/articles`; used by the UI "open site"
    action (`frontend/app/src/panel/home/news/cards.rs:23`).
- Frontend feed (`frontend/app/src/panel/home/news.rs`):
  - Starts pages at 1, accumulates `stories` and `releases`; dedupes by
    `article.url` (`seen`); `next` advances only when `page.more && seen.len()
    > before` (new unique articles arrived).
  - `release(article)` classification: only if `author.trim() == "Java Team"`
    or lowercased title contains `"changelog"`; label by lowercased title:
    contains `"bedrock"` → bedrock, `"release candidate"` → rc,
    `"pre-release"` → pre, else stable. Releases go to a separate expandable
    section; all other stories go to the main grid.
  - Errors surface `NewsError` (Offline/InvalidResponse/Unavailable) in the UI;
    retry clears error and retries the same page.

### 3.4 What an upstream-compatible adapter / canonical `/v1/news` must preserve

If the new cloud service exposes `/v1/news` (feed + article body) as a proxy or
mirror of this upstream:

- Fetch upstream with the same URL and query pairs (`pageSize=24`,
  `sortType=Recent`, `category=News`, `newsOnly=true`, `geography=USA`,
  `page=N`, 1-based) and `Accept: application/json`; treat non-JSON or
  mismatched `result.page`/`results.len() > 24`/page 0 as a bad response, not
  as an empty page.
- Keep `more = page*24 < numFound && !results.isEmpty()` and drop invalid
  entries individually (never fail the whole page for one bad URL/title).
- Preserve output fields and types: `title`, `description`, `author`
  (non-optional strings, empty when absent), `url` (canonical official URL
  without query/fragment), `image` (nullable, only official
  `https://www.minecraft.net` URLs), `time` (nullable Unix seconds), sorted
  descending by time.
- Enforce the official-host predicate on every article/body/image URL before
  fetching server-side (SSRF guard): HTTPS only, host exactly
  `www.minecraft.net`, no port, no userinfo; path under `/en-us/article/` with
  a non-empty slug.
- Keep `read` body contract: fetch canonical URL with `Accept: text/html`,
  decode as UTF-8, and return cleaned HTML plus canonical `base_url`. Cleaned
  HTML must retain only the `article-text`/`article-media` blocks inside an
  `article-section`, resolve relative URLs against `base_url`, restrict
  images to official Minecraft host, iframes to HTTPS, anchors to HTTP(S),
  strip scripts/styles/event handlers/unsupported tags, preserve block order,
  and cap output at 2 MiB. Preserve the linked-thumbnail fallback text link
  with `data-axolotl-thumbnail=""` if the Rust renderer expects it.
- Preserve error taxonomy so clients can distinguish offline/transport vs
  bad upstream data vs unavailable: `Offline`, `InvalidResponse`,
  `Unavailable` (map to stable HTTP/JSON codes in `/v1/news`, and document
  mapping).
- Keep the two tunables (`ENDPOINT`, `SITE`) configurable, defaulting to the
  exact URLs above.

---

## 4. Compatibility gotchas discovered

- `API.md` describes `minimum_version` as a version field, but the Go server
  never uses it for `/latest` selection; only `/api/versions*` expose it.
- `/latest` accepts an unknown `platform` value and returns 204 rather than
  400; only `channel` and `current_version` are validated there.
- Download catalog `ETag` is a bare (unquoted) hex digest and no
  `If-None-Match` 304 handling exists for catalogs; `/latest` uses a quoted
  ETag and supports `If-None-Match` lists and `*`.
- `include_revoked=true` on `/api/downloads/latest` only adds the admin auth
  check — latest still selects published versions only.
- A published version without `published_at` can still be returned by
  `/latest` when `force_update` is true, but `/api/downloads/latest` skips it
  (`PublishedAt != nil` required).
- Webhook authentication in the current Go code is **not** GitHub's
  `X-Hub-Signature-256`; it uses `X-Webhook-Timestamp` +
  `X-Webhook-Signature: sha256=HMAC(secret, timestamp + "." + rawBody)`
  (`service/release.go:79-98`, `httpapi/write.go:19`). Keep this for
  compatibility with existing release workflows; if adding GitHub-style
  signatures, support both explicitly.
- Missing revoked files never fall back to GitHub (fallback requires
  `status == "published"`); retained-set files that were pruned do fall back.
- Pruned package files still have `manifest.json` served locally, and their
  artifact URLs still return `302` to GitHub.
- AxoAdmin's proxy whitelist omits `windows-aarch64` from its allowed
  `platform` query values even though `/latest` supports it.
- The v1 announcements client sends `version`/`channel` only as query
  parameters (`version` = app version, `channel` = `stable`/`beta`), requests
  once per mount without custom fetch headers, and treats every failure
  silently (cached payload up to 24h is used).
- The v1 announcements client's `channel` mapping sends any non-`release`
  channel value (including `undefined`) to `beta`.
- Minecraft news `parse` requires the upstream response's `page` to equal the
  requested page number (requesting page 2 with a stale page-1 payload is an
  error, not an empty page), and `description`/`author` entities are decoded
  even though raw upstream text is HTML-escaped.
