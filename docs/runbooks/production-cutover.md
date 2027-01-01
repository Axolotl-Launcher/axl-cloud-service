<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Production cutover and blue-green runbook

Status: planned procedure (not yet executed against production). Describes how
to replace the legacy scattered services (Axolotl-Update-Server, Vercel AxoAdmin,
Supabase announcements/audit logs) with the cluster and how to switch or roll
back traffic per route class.

## 0. Topology and moving parts

- Public hosts all reach Caddy → gateway (`:8080`):
  - `update.axlmc.org`, `dist.axlmc.org`, `api.axlmc.org` — API route classes.
  - `admin.axlmc.org` / `admin-new.axlmc.org` — host class `admin.ui` →
    `axoadmin:3000` (Cloudflare Access in front; JWT validated by AxoAdmin).
- Gateway route classes resolve through `/etc/axl-cloud/routing.json`
  (`deploy/routing/routing.json` on the host, mounted read-only):
  - `profiles[upstream][name] = URL` (`legacy`, `new`, reserved `blue`/`green`
    slots).
  - `classes[class] = profile` (omitted class defaults to `new`).
  - Valid changes are applied atomically without restarting the gateway;
    invalid writes are rejected by `route.mjs` before touching the file, and
    invalid manual edits keep the last good snapshot.
- Operator CLI: `node deploy/scripts/route.mjs` (from the repo checkout on the
  deploy host). Gateway internal listener must be published on loopback
  (`GATEWAY_INTERNAL_PORT`, default `9090`) for `/internal/routing`.

## 1. Prerequisites

- Deploy host with Docker + Compose and `deploy/.env` filled from
  `deploy/.env.example` (per-service admin tokens, `INTERNAL_SERVICE_TOKEN`,
  `GITHUB_WEBHOOK_SECRET`, signing keys, `ANALYTICS_IP_HASH_SECRET`,
  `GRAFANA_ADMIN_PASSWORD`, Cloudflare Access `CF_ACCESS_TEAM_DOMAIN` /
  `CF_ACCESS_AUDIENCE`, legacy upstream URLs below).
- Cloudflare: DNS + Access access; TLS Full (strict) or Cloudflare Tunnel;
  origin firewall only accepts Cloudflare ranges/tunnel. Access application
  for `admin.axlmc.org` and a temporary one for `admin-new.axlmc.org` with
  the same team/audience settings.
- **Legacy upstreams reachable by the gateway**: create internal/direct
  origins for the old services so gateway can reach them while the public
  DNS points at the gateway, e.g. `legacy-update.axlmc.org` (or private
  IP:port) for the old Update Server, and an origin for the old Vercel
  AxoAdmin if legacy announcements are routed through it. The old Update
  Server must accept gateway requests (Cloudflare-only gate disabled or
  gateway's source trusted).
- Backups/exports before any switch: legacy Update Server DB + `dist/` copy,
  Supabase `announcements` and `audit_logs` JSON exports (or service role
  key + URL), list of Cloudflare DNS records, Vercel project/env values.
  Lower DNS TTLs to 60–300s at least one TTL period ahead.
- Golden responses captured from production: `/latest` (header/query
  variants per platform), `/api/versions`, `/api/versions/{version}`,
  `/api/downloads/latest`, `/api/downloads/{version}`,
  `/dist/{version}/{filename}` (HEAD + Range), `/api/public/announcements`.

## 2. Deploy the cluster in parallel

1. `docker compose -f deploy/compose.yaml --env-file deploy/.env up -d db`
   and confirm roles/schemas exist (`announcements`, `updates`, `assets`,
   `mirrors`, `security`, `analytics`, `news`, `axoadmin`).
2. Build and start services, including `axoadmin` (Next standalone image):
   `docker compose -f deploy/compose.yaml --env-file deploy/.env up -d --build`.
   Run AxoAdmin's DB migration (`scripts/migrate.mjs`, table
   `axoadmin.audit_logs`) before serving admin traffic.
3. Start observability: `docker compose -f deploy/compose.yaml -f
   deploy/observability/compose.yaml --env-file deploy/.env up -d --no-build`.
   Verify Prometheus targets, Grafana dashboard and Alloy/Loki logs.
4. Verify each service directly (container network/health endpoints), then
   through the gateway with **routing disabled or all classes set to `new`**
   on a staging hostname (e.g. `api-staging.axlmc.org`) before moving
   production DNS.

## 3. Routing file and blue-green commands

Create `deploy/routing/routing.json` from the example, then fill the legacy
profiles with the real legacy origins:

```sh
node deploy/scripts/route.mjs init
node deploy/scripts/route.mjs set-slot updates legacy http://legacy-update:8082
node deploy/scripts/route.mjs set-slot assets legacy http://legacy-update:8082
node deploy/scripts/route.mjs set-slot announcements legacy https://admin-old.axlmc.org
node deploy/scripts/route.mjs status
```

- `route.mjs verify <class|all> <profile>` health-checks the resolved targets
  (`/api/health` for updates/legacy, `/healthz` for new services, `/api/health`
  for axoadmin, announcements fallbacks). Health checks run through the
  gateway's internal `GET /internal/probe` endpoint so compose-internal target
  names resolve from the deploy host; the CLI falls back to a direct fetch when
  the gateway is unreachable or does not expose `/internal/probe`.
- `route.mjs set <class|all> <profile>` verifies (unless `--no-verify`),
  atomically bumps `revision`, appends `routing-history.jsonl`, and waits for
  the gateway to report the new revision on `/internal/routing`.
- Roll back a single class with `set <class> legacy`.
- `--no-wait` skips waiting; `--no-verify` skips health checks (use only when
  the target is known good, e.g. announcements legacy HTML host).
- Slots: `set-slot <upstream> <blue|green> <url>` is reserved for per-release
  blue/green slots; current cutover uses `legacy` and `new`.

## 4. Migrate state into the cluster

Run all migrations with the stack up; every script supports preview-by-default
and an explicit execute flag, and is idempotent/resumable.

1. **Announcements**: from `apps/axoadmin`:
   - `node scripts/migrate-supabase-announcements.mjs --file <export>` preview,
     then `--execute` (state file `.announcements-migration-state.json`).
   - Verify counts, AxoAdmin list/edit/publish, legacy
     `/api/public/announcements?version=&channel=stable` response + cache
     headers, and the v1 launcher parser against it.
2. **Audit logs**: `node apps/axoadmin/scripts/migrate-supabase-audit-logs.mjs`
   preview then `--execute` with `ADMIN_DATABASE_URL` pointing at the cluster
   `axoadmin` role. Verify newest rows appear in AxoAdmin `/audit-logs`.
3. **Updates catalog/artifacts/files**:
   - Run `updates import-legacy --legacy-origin https://update.axlmc.org
     --legacy-dist-base https://dist.axlmc.org/dist
     --assets-internal-url http://assets:8083 --internal-service-token <token>`
     (first `--dry-run`, then real run). It imports published/revoked versions,
     artifacts (roles/install methods/signatures, associating detached `.sig`
     files with their parent artifacts), 100% Release/Beta plans per
     platform/kind, and re-stages public files through the assets internal API
     from the legacy `/dist` URLs.
   - The legacy server prunes local files for older versions (their `/dist`
     URLs 302 to GitHub), so split the import: first
     `--pruned-assets --only <pruned versions>` so metadata-only manifests are
     registered in assets for the GitHub 302 fallback (`ready=false`), then
     `--only <locally retained versions>` with assets
     enabled. `--legacy-fetch-base` may temporarily point at a loopback mirror
     of the old dist files while `--legacy-dist-base` keeps public `source_url`
     values.
   - Verify imported versions against `/api/versions` golden snapshots, check
     `distdata` volume file count/checksums, `/latest` and download catalog
     via the new service, and `/dist` HEAD/Range/302 behaviour.
4. **Legacy analytics history**: archived with the old database backup only;
   new analytics starts from cluster event ingestion.

## 5. Blue-green switch order (legacy → new)

Do one row at a time, verify, and pause before the next. Rollback for each row
is `route.mjs set <class> legacy` (or the previous profile).

| Step | Switch                                                                                                            | Verification                                                                                                                                                                                                                                                                                                                 |
| ---- | ----------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 5.1  | `api.axlmc.org` DNS → gateway; new clients use `/v1/*` directly to `new`                                          | Project-Sundial checks, announcements `/v1`, updates check/recheck, security feed, news, mirrors resolve                                                                                                                                                                                                                     |
| 5.2  | `announcements.public` → `new` (if serving it from gateway; old v1 URL via AxoAdmin proxy is covered by step 5.6) | Legacy `parseAnnouncements` golden test, cache/CORS headers                                                                                                                                                                                                                                                                  |
| 5.3  | `updates.public` → `new`                                                                                          | Golden `/latest` matrix (headers vs query, 204, ETag/304, Vary, Windows x86_64/ARM64 rules), `/api/versions*`, download catalogs (`include_updater`/`include_revoked`)                                                                                                                                                       |
| 5.4  | `assets.download` → `new`                                                                                         | Golden HEAD/Range/ETag/304/302; Cloudflare-only gate (direct origin 403); revoked version returns 404                                                                                                                                                                                                                        |
| 5.5  | `updates.admin` + `updates.webhook` → `new`                                                                       | AxoAdmin version/revoke/force-update/delete/audit pages through new updates (legacy `/api/admin/*`); GitHub release webhook (new `/api/webhooks/github` with `X-Hub-Signature-256`, or legacy `/api/webhook/release`) creates pending version, tasks succeed, auto-publish; duplicate delivery ignored; revoke stays offline |
| 5.6  | AxoAdmin DNS: `admin.axlmc.org` → cluster (test first at `admin-new.axlmc.org`)                                   | Cloudflare Access login, announcements create/edit/publish/withdraw + 409 conflict, updates pages, update analytics page against new analytics API, audit log written to cluster Postgres, sponsors/telemetry proxies still work; old Vercel deployment kept for rollback                                                    |

Notes:

- Switch `updates.admin` only after AxoAdmin (cluster build) analytics pages
  use the new analytics service; the legacy stats API (`/api/admin/stats*`)
  returns 501 on the new updates service.
- AxoAdmin DNS rollback is a Cloudflare DNS change back to the Vercel
  deployment; keep the Vercel project and env untouched until bake completes.
- Announcements old URL `admin.axlmc.org/api/public/announcements` is served
  by the new cluster AxoAdmin proxy after step 5.6 (and by Vercel before it).

## 6. Post-cutover checks

- Run v1 contract checks from `docs/compat/legacy-contracts.md` through
  Cloudflare for public and admin routes.
- Confirm gateway logs/metrics show the expected `route_class` traffic,
  `/internal/routing` revision matches `routing.json`, and Grafana shows
  requests/latency/errors plus container logs via Loki.
- Analytics reports separate update checks, downloads, security feed and
  failures; raw detail access requires `ANALYTICS_RAW_TOKEN` (or OIDC
  `analytics.raw`) and writes audit rows.
- Backups: nightly `pg_dump` of `axl_cloud`; restore drill into a scratch DB;
  `distdata` remains recoverable from GitHub releases.
- Rotate legacy secrets (old webhook secret, old admin token, Supabase keys)
  after decommission.

## 7. Decommission

1. **Vercel**: after bake (e.g. 1–2 weeks) with no rollback, delete the Vercel
   project, its env vars, and old `admin.axlmc.org` Vercel domain config; keep
   backups of env values.
2. **Supabase**: after announcements/audit exports verified and bake passed,
   drop the project; remove any remaining Supabase env/dependency references.
3. **Legacy Update Server**: when gateway routing history and access logs show
   no legacy hits, stop the service, remove `legacy` profile URLs from
   `routing.json`, archive its DB + `dist/`, delete old DNS records.
4. **Sponsors/Telemetry**: once their source is absorbed into the cluster,
   point AxoAdmin/gateway to the new services and retire external origins.

## 8. Rollback summary

- **Per route class (seconds)**: `node deploy/scripts/route.mjs set <class>
  legacy`; legacy services stay running and their databases untouched until
  decommission.
- **AxoAdmin**: revert Cloudflare DNS `admin.axlmc.org` to the Vercel
  deployment (kept alive during bake); data written to cluster Postgres after
  cutover remains in cluster backups.
- **State safety**: never delete legacy DB, legacy `dist/`, Supabase exports,
  or Vercel project before bake and verified backups. Versions/announcements
  written only to the cluster after cutover do not exist in legacy systems;
  avoid publishing during a planned rollback window or re-create via the
  legacy release webhook / import.
