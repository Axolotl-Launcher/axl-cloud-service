<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Assets service (`apps/assets`)

Origin/blob service for Axolotl Launcher artifacts. It is the single writer of
launcher artifact files under `DIST_ROOT`, serves the legacy public
`/dist/{version}/{filename}` route (via the gateway) and exposes the internal
service-to-service staging, prune, revoke, restore and delete API used by
`apps/updates`.

Persistence is available as an in-memory store (tests and local development
when `DATABASE_URL` is unset) and as PostgreSQL (`schema assets`, pgxpool with
embedded goose migrations).

## Running

```powershell
cd apps/assets
$env:GOWORK='off'
$env:SERVICE_NAME='axl-assets'
$env:INTERNAL_SERVICE_TOKEN='change-me'
go run ./cmd/assets
```

Apply migrations only:

```powershell
$env:GOWORK='off'
$env:DATABASE_URL='postgres://...'
go run ./cmd/assets migrate
```

The public listener serves `/healthz`, `/readyz` (store ping and `DIST_ROOT`
writability), `/dist/*` and `/internal/*`. The internal listener serves
`/metrics`. The gateway is expected to block `/internal/*` from public
traffic.

### Environment variables

| Variable                            | Default                                    | Notes                                                                                                                                                                   |
| ----------------------------------- | ------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SERVICE_NAME`                      | `axl-assets`                               | servicekit service name                                                                                                                                                 |
| `ASSETS_HTTP_ADDR` / `HTTP_ADDR`    | `:8083`                                    | public HTTP listener; `ASSETS_HTTP_ADDR` takes precedence                                                                                                               |
| `INTERNAL_ADDR`                     | `:9093`                                    | internal metrics listener; an explicit empty value disables it                                                                                                          |
| `DIST_ROOT`                         | `./instance/dist`                          | artifact root; created on startup, staging directory is `<DIST_ROOT>/.staging`                                                                                          |
| `DATABASE_URL`                      | empty                                      | empty uses `MemoryStore` with a warning; otherwise migrations run on startup and `PostgresStore` is used                                                                |
| `INTERNAL_SERVICE_TOKEN`            | empty                                      | bearer token for `/internal/*` (`Authorization: Bearer ...` or `X-Service-Token`); empty responds `503 service_auth_unconfigured`                                       |
| `ASSETS_CLOUDFLARE_ONLY`            | `true`                                     | Cloudflare-only origin gate on `/dist/*` using embedded Cloudflare CIDRs and trusted-proxy-aware client IP resolution; non-Cloudflare clients get `403 cloudflare_only` |
| `ASSETS_ALLOW_REVOKED_DOWNLOADS`    | `false`                                    | legacy compatibility: when `true`, revoked versions are still served from local files (never via GitHub fallback)                                                       |
| `GITHUB_REPO`                       | `Axolotl-Launcher/Axolotl`                 | repository used for the 302 fallback when a local file is unavailable                                                                                                   |
| `DIST_SERVER`                       | empty                                      | external distribution base URL; when set, `/dist/{version}/{filename}` redirects to `<DIST_SERVER>/<version>/<filename>` before any local lookup                        |
| `ASSETS_MAX_ARTIFACT_BYTES`         | `4294967296` (4 GiB)                       | per-artifact download/inline size cap                                                                                                                                   |
| `ASSETS_DOWNLOAD_TIMEOUT`           | `30m`                                      | staging download timeout (Go duration)                                                                                                                                  |
| `LOG_LEVEL`                         | `info`                                     | `debug`, `info`, `warn`, `error`                                                                                                                                        |
| `SERVICE_VERSION`                   | empty                                      | reported by `/healthz` and logs                                                                                                                                         |
| `TRUSTED_PROXY_CIDRS`               | servicekit default (`127.0.0.0/8,::1/128`) | proxies whose forwarding headers are trusted when resolving the client IP                                                                                               |
| `REQUEST_TIMEOUT`, `MAX_BODY_BYTES` | servicekit defaults                        | global timeout middleware is disabled for assets because `/dist` streams large files; staging applies `ASSETS_DOWNLOAD_TIMEOUT` itself                                  |

`ASSETS_READ_ONLY=true` serves `/dist/*` from a read-only distribution mount.
Readiness checks the mount without writing to it. Internal publishing routes
are available on the writer instance.

## Persistence

Migrations live in `internal/store/migrations` and create `schema assets` with
table `assets.blobs`:

| Column                     | Type                             | Notes                                                                          |
| -------------------------- | -------------------------------- | ------------------------------------------------------------------------------ |
| `version`                  | `TEXT NOT NULL`                  | primary key part                                                               |
| `filename`                 | `TEXT NOT NULL`                  | primary key part                                                               |
| `size_bytes`               | `BIGINT NOT NULL`                | actual byte size                                                               |
| `sha256`                   | `TEXT NOT NULL`                  | lowercase hex SHA-256 of the stored bytes                                      |
| `relative_path`            | `TEXT NOT NULL`                  | `<version>/<filename>`                                                         |
| `content_type`             | `TEXT NOT NULL`                  | derived from extension or `application/octet-stream`                           |
| `release_tag`              | `TEXT NULL`                      | GitHub release tag, set by stage                                               |
| `release_id`               | `BIGINT NULL`                    | GitHub release ID, set by stage                                                |
| `channels`                 | `JSONB NOT NULL DEFAULT '[]'`    | union of channels this row was staged for                                      |
| `signature_of`             | `TEXT NULL`                      | base artifact filename for signature companions                                |
| `is_signature`             | `BOOLEAN NOT NULL DEFAULT FALSE` | true for signature files                                                       |
| `state`                    | `TEXT NOT NULL`                  | `stored` (file expected on disk) or `pruned` (metadata retained, file removed) |
| `revoked`                  | `BOOLEAN NOT NULL DEFAULT FALSE` | serving denied unless `ASSETS_ALLOW_REVOKED_DOWNLOADS=true`                    |
| `revoked_at`               | `TIMESTAMPTZ NULL`               | first revoke timestamp (preserved across idempotent revokes)                   |
| `created_at`, `updated_at` | `TIMESTAMPTZ NOT NULL`           | row timestamps                                                                 |

`PRIMARY KEY (version, filename)`.

## Internal API

All `/internal/*` routes require the service token (`Authorization: Bearer
<token>` or `X-Service-Token: <token>`). Missing/wrong credentials return
`401 unauthorized`; an unconfigured token returns `503
service_auth_unconfigured`. Every error uses the shared envelope:

```json
{ "error": { "code": "invalid_request", "message": "...", "request_id": "..." } }
```

Version validation: `[A-Za-z0-9][A-Za-z0-9._+-]*`, at most 64 characters, no
`..`. Filename validation: `[A-Za-z0-9][A-Za-z0-9._+-]*`, at most 255
characters, no `..` (both match the public `/dist` contract and can never
escape `DIST_ROOT`).

### `POST /internal/releases/{version}/stage`

Streams the requested artifacts into `<DIST_ROOT>/.staging`, verifies metadata,
atomically renames them to `<DIST_ROOT>/<version>/<filename>` and persists the
manifest rows in one batch. Mutations are serialized with a process mutex.

Request:

```json
{
  "release_tag": "v1.9.4",
  "release_id": 4242,
  "channels": ["release"],
  "artifacts": [
    {
      "filename": "Axolotl_1.9.4_x64-setup.exe",
      "url": "https://example.test/artifacts/setup.exe",
      "size_bytes": 123456,
      "sha256": "<64 hex chars>",
      "signature": {
        "filename": "Axolotl_1.9.4_x64-setup.exe.sig",
        "content": "untrusted comment: ..."
      }
    },
    {
      "filename": "tool.tar.gz",
      "url": "https://example.test/artifacts/tool.tar.gz",
      "signature": {
        "filename": "tool.tar.gz.sig",
        "url": "https://example.test/artifacts/tool.tar.gz.sig"
      }
    }
  ]
}
```

- `artifacts` must contain 1..100 entries; filenames must be unique across the
  request (including signature filenames).
- Normal artifacts require an `http`/`https` `url`. `size_bytes` and `sha256`
  are optional expectations; when given they are enforced.
- `signature` is optional per artifact and accepts exactly one of `content`
  (inline UTF-8 text, verified by `size_bytes`/`sha256` if supplied) or `url`
  (downloaded with the same checks). If neither `content` nor `url` is given
  the signature is skipped. Signature files are stored with
  `content_type=application/octet-stream`, `is_signature=true` and
  `signature_of=<artifact filename>`.
- Standalone signature entries are also accepted:
  `{"filename":"x.sig","is_signature":true,"signature_of":"x.exe","url":"..."}`
  or with inline `content`. `signature_of` must reference a non-signature
  artifact in the request or an existing manifest row of the same version.
- Legacy shorthand: `"signature_filename": "x.exe.sig"` plus `"signature":
  "<inline text>"` is accepted as an alias for the nested inline signature
  object (the signature filename defaults to `<filename>.sig` when omitted).
- `channels` values are trimmed non-empty strings (<=64 chars, no control
  characters), deduplicated; rows keep the union of existing and new channels.
- `release_tag` / `release_id` are validated when present; existing values are
  preserved when omitted on a later stage.

Behavior:

1. If a manifest row exists with a known SHA-256 different from the requested
   `sha256`, the request fails with `409 conflict` before downloading anything.
2. If a manifest row is `stored`, its file exists as a regular file with the
   manifest size, and the requested `sha256` is absent or matches, the existing
   file is reused without downloading (`409 conflict` if a supplied
   `size_bytes` contradicts the manifest). `release_tag`/`release_id`/`channels`
   are still updated and `state=stored`, `revoked=false`.
3. Otherwise the artifact is streamed to a random file in `.staging` while
   computing actual size and SHA-256 on the fly (expected size caps the read to
   detect oversize as `size_mismatch`; the global cap produces `too_large`).
   HTTP `200` is required; the transport never auto-decompresses responses.
4. If the destination already exists as a regular file, its SHA-256 is
   compared: identical content is kept (not marked as newly created), different
   content fails with `409 conflict`. Otherwise the staged file is renamed
   atomically into `<DIST_ROOT>/<version>/`.
5. On any failure every file newly created by this request is removed (temp
   files, installed files and an empty version directory created by the
   request), pre-existing identical files stay, and no manifest rows are
   written.

Success response `200`:

```json
{
  "version": "1.9.4",
  "stored": [
    {
      "filename": "Axolotl_1.9.4_x64-setup.exe",
      "size_bytes": 123456,
      "sha256": "<64 hex>",
      "relative_path": "1.9.4/Axolotl_1.9.4_x64-setup.exe",
      "content_type": "application/octet-stream",
      "is_signature": false
    },
    {
      "filename": "Axolotl_1.9.4_x64-setup.exe.sig",
      "size_bytes": 42,
      "sha256": "<64 hex>",
      "relative_path": "1.9.4/Axolotl_1.9.4_x64-setup.exe.sig",
      "content_type": "application/octet-stream",
      "is_signature": true,
      "signature_of": "Axolotl_1.9.4_x64-setup.exe"
    }
  ]
}
```

`signature_of` is omitted for non-signature rows. `stored` follows request
order (a nested signature immediately follows its artifact).

Stage errors:

| HTTP | `error.code`        | Cause                                                                                                                                       |
| ---- | ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| 400  | `invalid_request`   | malformed JSON, invalid version/filename/url/channel/sha256/size, duplicate filename, empty/too many artifacts, invalid signature reference |
| 413  | `too_large`         | declared size, inline content or downloaded stream exceeds `ASSETS_MAX_ARTIFACT_BYTES`                                                      |
| 422  | `checksum_mismatch` | downloaded/inline bytes do not match expected `sha256`                                                                                      |
| 422  | `size_mismatch`     | downloaded/inline bytes do not match expected `size_bytes`                                                                                  |
| 409  | `conflict`          | existing manifest/destination content or metadata differs                                                                                   |
| 502  | `download_failed`   | non-200 upstream status, network error, read failure or timeout                                                                             |
| 500  | `internal_error`    | storage/filesystem failure                                                                                                                  |

### `POST /internal/releases/{version}/manifest`

Registers metadata-only manifest rows in `state=pruned` without downloading or
writing local files. Used for legacy versions whose files were pruned from the
old server: `/dist` answers with the GitHub release 302 fallback while the
version remains in the catalog. Existing rows are never modified or downgraded
(re-registration is idempotent).

Request:

```json
{
  "release_tag": "v1.9.4",
  "release_id": 4242,
  "channels": ["release"],
  "revoked": false,
  "artifacts": [
    {
      "filename": "Axolotl_1.9.4_x64-setup.exe",
      "size_bytes": 123456,
      "sha256": "<64 hex>"
    },
    {
      "filename": "Axolotl_1.9.4_x64-setup.exe.sig",
      "size_bytes": 42,
      "sha256": "<64 hex>",
      "signature_of": "Axolotl_1.9.4_x64-setup.exe"
    }
  ]
}
```

- `artifacts` must contain 1..limit unique valid filenames, valid 64-hex
  `sha256`, non-negative sizes, and every non-empty `signature_of` must name
  another artifact in the same request.
- `revoked=true` registers rows that return `404 not_found` on `/dist` even
  when `ASSETS_ALLOW_REVOKED_DOWNLOADS` is false (matching revoked versions).
- Response `200`: `{ "version": "1.9.4", "registered": 2, "existing": 0 }`.

### `POST /internal/releases/{version}/revoke`

Optional body `{"reason":"..."}` (`reason` is accepted but not persisted).
Marks every manifest row of the version `revoked=true` and sets `revoked_at`
(kept unchanged if already set). Idempotent. Files stay on disk.

```json
{ "version": "1.9.4", "revoked": 2 }
```

`revoked` is the number of manifest rows belonging to the version (0 for an
unknown version).

### `POST /internal/releases/{version}/restore`

Clears `revoked=false` and `revoked_at=null` for every row of the version.
Idempotent.

```json
{ "version": "1.9.4", "restored": 2 }
```

### `DELETE /internal/releases/{version}`

Removes only manifest-registered files of the version from disk (missing files
are ignored; unknown files and directories and `.staging` content are never
touched) and deletes the manifest rows. Returns `200`:

```json
{ "version": "1.9.4", "deleted": 3 }
```

`deleted` is the number of manifest rows removed.

### `POST /internal/prune`

Request:

```json
{ "keep_versions": ["1.9.4", "1.9.3", "1.9.2", "2.0.0-beta.1"] }
```

For every manifest row with `state=stored` whose version is not in
`keep_versions`:

- revoked rows/files are skipped (revoked versions are never auto-pruned);
- the registered local file is removed if present (missing files are fine);
- the row is marked `state=pruned`, keeping all metadata (`sha256`,
  `size_bytes`, channels, release metadata).

Unknown files, unknown directories and `.staging` are never touched. An empty
or missing `keep_versions` list (or an invalid version entry) is rejected with
`400 invalid_request` to prevent accidental mass pruning.

Response `200` (`pruned` sorted by version, `[]` when nothing was pruned):

```json
{
  "pruned": [{ "version": "1.9.0", "files": 2, "bytes": 204800 }],
  "kept_versions": ["1.9.4", "1.9.3", "1.9.2", "2.0.0-beta.1"]
}
```

`files` counts manifest rows (including signature companions) transitioned to
`pruned`; `bytes` is the sum of their `size_bytes`.

### `GET /internal/releases/{version}` (debug manifest)

Returns `200` with `{"version":"...","blobs":[<blob rows>]}` (`blobs` sorted by
filename) or `404 not_found` when the version has no rows.

## Public `/dist/{version}/{filename}`

Methods: `GET`, `HEAD`, `OPTIONS`. Evaluation order:

1. **Cloudflare-only gate** (when `ASSETS_CLOUDFLARE_ONLY=true`): the resolved
   client IP (trusted-proxy aware, servicekit `ResolveClientIP`) must be inside
   the embedded Cloudflare CIDRs; otherwise `403 cloudflare_only`. The gate is
   scoped to `/dist/*`; `/internal/*` remains reachable by service callers.
2. **Path safety**: version and filename are validated as above. Invalid
   components (including decoded `/`, `\`, `..`, control characters) return
   `400 invalid_request`; unmatched nested paths return `404 not_found`.
3. **`DIST_SERVER` mode**: when `DIST_SERVER` is set, respond `302` with
   `Location: <DIST_SERVER>/<escaped version>/<escaped filename>` (incoming
   raw query string preserved), `Cache-Control: no-store`, without any local
   lookup or file access.
4. **Manifest lookup** `(version, filename)`:
   - missing row → `404 not_found`;
   - `revoked=true` and `ASSETS_ALLOW_REVOKED_DOWNLOADS=false` → `404 not_found`;
   - `state=pruned` or the local file is missing → `302` to
     `https://github.com/<GITHUB_REPO>/releases/download/<escaped release_tag>/<escaped filename>`
     when any row of the version carries both `release_tag` and `release_id`
     and the version is not revoked (query parameters are never forwarded);
     otherwise `404 not_found`;
   - non-regular storage path (symlink/directory) → `409 unsafe_storage_path`;
   - stored file whose size differs from the manifest, or storage I/O errors →
     `503 artifact_unavailable`.

Local file responses:

- Body streamed directly from `os.Open` in 32 KiB chunks for the requested
  length; no whole-file buffering. `HEAD` sends metadata headers only.
- `ETag: "<lowercase sha256 hex>"` (strong validator, stable across requests)
- `Accept-Ranges: bytes`
- `Cache-Control: public, max-age=31536000, immutable`
- `Content-Type` from the manifest row (defaults to
  `application/octet-stream`), `Content-Length`, and `X-Content-Type-Options:
  nosniff` (also applied by servicekit security headers).
- `If-None-Match` (exact, comma list, weak `W/` form or `*`) → `304 Not
  Modified` with `ETag` and `Cache-Control`, empty body.
- Single `Range` (`bytes=start-end`, `bytes=start-`, `bytes=-suffix`) →
  `206 Partial Content` with `Content-Range: bytes start-end/size` and range
  `Content-Length`; malformed or multi-range headers are ignored and the full
  file is served (`200`); unsatisfiable ranges → `416` with `Content-Range:
  bytes */size` and a JSON error envelope (`range_not_satisfiable`).
- `If-Range`: strong ETag match required (weak validators and mismatches cause
  the full `200` representation to be served); HTTP dates compare against the
  manifest `updated_at`.
- `OPTIONS` → `204 No Content` with `Allow: GET, HEAD, OPTIONS`,
  `Access-Control-Allow-Methods: GET, HEAD, OPTIONS`,
  `Access-Control-Allow-Headers: Range, If-None-Match, If-Range` and
  `Access-Control-Max-Age: 86400` (gated by Cloudflare-only when enabled).
- Error responses on `/dist` use the JSON envelope and `Cache-Control:
  no-store`. `HEAD` errors never include a body (including Cloudflare gate and
  router errors); a placeholder `Content-Length` of the equivalent JSON GET
  body is sent.

## Retention, revoke and legacy compatibility

- **Prune** is driven by updates (`keep_versions` = last published versions
  per channel plus pending versions). Pruned rows keep metadata so a later
  stage can restore the file or the public route can redirect to GitHub.
- **Revoked versions** keep their files but are denied publicly unless
  `ASSETS_ALLOW_REVOKED_DOWNLOADS=true` (legacy "revoked files still served"
  compatibility). Revoked versions are excluded from automatic pruning; an
  explicit `DELETE /internal/releases/{version}` still removes them. A revoked
  version whose local file is missing never redirects to GitHub.
- **`DIST_SERVER`** reproduces the legacy external distribution mode where
  the origin only issues redirects and performs no local lookups, downloads or
  cleanup.
- **GitHub fallback** applies to pruned/missing files when release metadata is
  present in the manifest; query strings are stripped and path segments are
  URL-escaped.

## Tests

```powershell
cd apps/assets
$env:GOWORK='off'
gofmt -l .
go vet ./...
go test -race -count=1 ./...
go build ./...
```

HTTP tests use `httptest` with a temporary `DIST_ROOT`, a fake artifact server
and `MemoryStore`. The PostgreSQL integration test is skipped unless
`TEST_DATABASE_URL` is set.
