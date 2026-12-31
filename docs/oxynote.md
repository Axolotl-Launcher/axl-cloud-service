<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Oxynote middle platform

Oxynote (<https://github.com/oxynote/oxynote>, Apache-2.0) runs as the content
and operations middle platform. Public traffic never reaches Oxynote: the
announcements service syncs approved content into its own database and serves
it publicly.

## Deployment

- Upstream `docker/prod` single-container image (or Helm chart), pinned image
  digest.
- For MCP to be available, `OXYNOTE_PUBLIC_URL` must be HTTPS or a loopback
  origin (`http://localhost:8080` / `127.0.0.1`). Plain HTTP on a LAN hostname
  disables MCP inside Oxynote.
- Local dev container (verified): image `ghcr.io/oxynote/oxynote:latest`,
  volume `oxynote_data` mounted at `/oxynote/data`, port `8080:8080`,
  `OXYNOTE_PUBLIC_URL=http://localhost:8080`; default account
  `admin@example.com` with Oxynote's documented default password.
- Production: internal hostname behind Cloudflare Access / OIDC, separate
  Postgres database and S3-compatible storage, never routed through `gateway`.

## Verified MCP content API

MCP is served at `POST {OXYNOTE_PUBLIC_URL}/core/api/mcp` with an OAuth bearer
token (`documents:read` scope) and JSON-RPC 2.0 over streamable HTTP
(`Accept: application/json, text/event-stream`; responses are SSE `data:`
lines). Tools used by the sync worker:

- `tools/call list_documents` → flattened document tree with branches and tags.
- `tools/call get_document {document_id, branch_id}` → document name, tags,
  branches, and `content` as XML blocks (see Oxynote's `insert_blocks` schema).

### Obtaining a token (dev)

1. Dynamic client registration at `POST /api/auth/oauth2/register`
   (`application_type: "native"`, `token_endpoint_auth_method: "none"`,
   `grant_types: ["authorization_code","refresh_token"]`, scope
   `documents:read offline_access`, redirect
   `http://127.0.0.1:9999/callback`). Registration can be unauthenticated, but
   `client_credentials` registration requires an authenticated session.
2. Authorization code + PKCE against `/api/auth/oauth2/authorize` with the admin
   session cookie; approve on the consent page (`POST /api/auth/oauth2/consent`
   with `{accept: true, oauth_query: <consent page query string>}`).
3. Exchange the code at `/api/auth/oauth2/token`.
4. Configure `OXYNOTE_MCP_URL` and `OXYNOTE_MCP_TOKEN` on the announcements
   service. Refresh/rotation automation is a follow-up; until then replace the
   token when it expires.

## Announcement sync contract

- **Approval workflow**: only each document's default branch is synced. Drafts
  live on Oxynote branches, go through reviewers/approval, and merge into
  `main`; merging into the default branch is the publish signal. There is no
  separate outbound publish webhook; sync runs on `OXYNOTE_SYNC_INTERVAL`
  (default 60s), on startup, and on demand via
  `POST /internal/oxynote/sync` (admin bearer) with status at
  `GET /internal/oxynote/status`.
- **Selection**: documents on the default branch carrying the tag
  `OXYNOTE_ANNOUNCEMENT_TAG` (default `axl-announcement`). Untagged documents
  are ignored; removing the tag or deleting the document withdraws the synced
  announcement.
- **Metadata block**: the first top-level block must be
  `<pre language="axl-announcement">` containing JSON:

  ```json
  {
    "key": "2027-01-launch",
    "lang": "zh-CN",
    "default_lang": "zh-CN",
    "placements": ["banner", "list"],
    "priority": "high",
    "type": "notification",
    "targeting": { "channels": ["release"], "version_range": ">=1.0.0 <2.0.0" },
    "starts_at": null,
    "ends_at": null,
    "notify_on_edit": false,
    "summary": "Short summary",
    "action_label": "View",
    "action_url": "https://example.com"
  }
  ```

  `key` (shared, `[a-z0-9][a-z0-9-]{0,63}`), `lang`, `placements`, `priority`,
  `type`, `targeting`, `starts_at`, `ends_at`, `default_lang` must match across
  all language variants of one key. `title` is the document name; `summary`,
  `action_label`, `action_url` are per language. Every language variant is a
  separate document with the same `key` and a different `lang`.

- **Body**: all blocks after the metadata block are converted from Oxynote
  block XML to Markdown (`p`, `h1`–`h3`, bold/italic/strike/inline code,
  http(s) links and images, lists, tasks, tables, blockquote/callout, fenced
  `pre`, `mermaid`, `hr`). `grid`, `metrics`, `logs`, `split_doc`, and `figma`
  are rejected (`unsupported_block`); unsafe links/images are rejected.
- **Write semantics**: records are stored with `source=oxynote`,
  `source_ref=oxynote:<key>`, actor `oxynote-sync`, and published immediately.
  Unchanged content is skipped. Every change bumps `revision`;
  `notify_revision` is bumped only when `notify_on_edit` is true or material
  fields change (priority, type, placements, targeting, window, title/action
  fields, language add/remove). Invalid groups are rejected and reported
  without modifying an existing record or withdrawing it. Native records
  (`source=native`) are never touched.
- **CLI**: `pnpm --filter @axl-cloud/announcements run oxynote:sync` runs one
  sync (Postgres when `DATABASE_URL` is set, otherwise memory) and prints the
  JSON run summary.
- **Limitations**: the sync does not write to Oxynote; token refresh, per-user
  Oxynote accounts, and automatic retry/backoff for rejected documents are
  follow-ups. The admin API remains the fallback for announcements.

## Operations hub

Oxynote pages hold service runbooks, release checklists, incident reviews and
live charts/logs backed by Prometheus (`http://prometheus:9090`) and Loki
(`http://loki:3100`) from `deploy/observability/`.
