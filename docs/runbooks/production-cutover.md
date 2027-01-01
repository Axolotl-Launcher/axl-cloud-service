<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Production cutover and rollback runbook

Status: planned procedure (not yet executed against production). Use it to
migrate traffic from the legacy services (`Axolotl-Update-Server` on
`update.axlmc.org` / `dist.axlmc.org`, Supabase-backed announcements behind
AxoAdmin on `admin.axlmc.org`) to `axl-cloud-service` without breaking v1
clients.

## 0. Prerequisites and inventory

- Deploy host with Docker + Compose, `deploy/.env` filled from
  `deploy/.env.example` (per-service admin tokens, `INTERNAL_SERVICE_TOKEN`,
  `GITHUB_WEBHOOK_SECRET`, signing keys, `ANALYTICS_IP_HASH_SECRET`,
  `GRAFANA_ADMIN_PASSWORD`).
- Cloudflare account access for `axlmc.org` DNS, proxy and WAF; origin only
  accepts Cloudflare IP ranges (or Cloudflare Tunnel). TLS mode Full (strict).
- AxoAdmin repository merged (announcements migrated to the announcements
  service) and Vercel env updated (`ANNOUNCEMENTS_ORIGIN`,
  `ANNOUNCEMENTS_ADMIN_TOKEN`; remove announcement Supabase keys after bake).
- Secrets/values from the legacy update server: `WEBHOOK_SECRET`,
  `DIST_ROOT`, GitHub release configuration; Supabase export or
  `SUPABASE_URL` + service role key for the one-time announcement export.
- Backup before any switch: `pg_dump` of the legacy update database,
  Supabase `announcements` table export (JSON/CSV), copy of the legacy
  `dist/` directory if needed, and the Cloudflare DNS record list.
- Lower DNS TTLs to 60–300s at least one TTL period before switching.
- Capture golden responses from legacy production for comparison:
  `/latest` (header and query variants, each platform), `/api/versions`,
  `/api/versions/{version}`, `/api/downloads/latest`, `/api/downloads/{version}`,
  `/dist/{version}/{filename}` (HEAD + Range), `/api/public/announcements`.

## 1. Deploy the new stack in parallel

1. `docker compose -f deploy/compose.yaml --env-file deploy/.env up -d db`
   and confirm `deploy/postgres/init/010-create-roles.sh` created the seven
   roles/schemas (`announcements`, `updates`, `assets`, `mirrors`, `security`,
   `analytics`, `news`).
2. Build and start services (CI images or `docker compose build`), then verify
   `/healthz` and `/readyz` for each service and that each schema has its own
   `goose_db_version` / `schema_migrations` table.
3. Start the observability overlay (`deploy/observability/compose.yaml`) and
   confirm Prometheus targets are up, Loki receives container logs, and
   Grafana shows the `Axolotl Cloud Overview` dashboard.
4. Point DNS for the new canonical host `api.axlmc.org` at the stack through
   Cloudflare (orange cloud) and verify through the gateway:
   - `/v1/announcements`, `/v1/updates/check` (with full client headers),
     `/v1/news/feed`, `/v1/security/feed`, `/v1/downloads/resolve`.
   - `/internal/*` must return 404 through the gateway.
5. Register a staging/real managed mirror only after the stack is healthy;
   test the mirror-agent manifest/heartbeat/purge-ack flow.

## 2. Put the gateway in front of the legacy services first

Deploy `gateway` with legacy upstreams still pointing at the old services
(strangler mode), e.g. `GATEWAY_UPSTREAM_UPDATES=http://legacy-update:8082`,
`GATEWAY_UPSTREAM_ASSETS=http://legacy-update:8082`,
`GATEWAY_UPSTREAM_ANNOUNCEMENTS=https://admin.axlmc.org`, and new upstreams
for the new services. Move `update.axlmc.org`, `dist.axlmc.org` and
`api.axlmc.org` DNS to the gateway (or Cloudflare Tunnel) and confirm with
the golden requests that every legacy response (status, headers, ETag/Vary,
Range/302 behaviour) is unchanged. Keep the legacy services running.

## 3. Switch route by route

Do one row at a time, verify, and pause before the next. Rollback for each row
is flipping the gateway upstream back.

| Step | Route / host                                                                | Switch to                                                                                                           | Verification                                                                                                                                                                                                                                                         |
| ---- | --------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 3.1  | `api.axlmc.org/v1/*` (new clients)                                          | new services                                                                                                        | Project-Sundial checks, announcements, news, security feed, mirror resolve, analytics events visible in Grafana/analytics reports                                                                                                                                    |
| 3.2  | `dist.axlmc.org/dist/*`                                                     | `assets`                                                                                                            | Golden HEAD/Range/ETag/304/302 comparisons; Cloudflare-only gate returns 403 for direct origin requests; revoked version returns 404 (note: legacy served revoked files; `ASSETS_ALLOW_REVOKED_DOWNLOADS=true` only if a temporary compatibility window is required) |
| 3.3  | `update.axlmc.org` public (`/latest`, `/api/versions*`, `/api/downloads/*`) | `updates`                                                                                                           | Golden `/latest` matrix (headers vs query, 204, ETag/304, Vary, Windows x86_64/ARM64 rules), download catalog ordering and `include_updater`/`include_revoked` auth rules                                                                                            |
| 3.4  | `update.axlmc.org` admin (`/api/admin/*`) via AxoAdmin                      | `updates`                                                                                                           | AxoAdmin version/revoke/force-update/delete/audit pages work; **note:** `/api/admin/stats*` returns 501 until the stats API is ported — update AxoAdmin analytics pages to the analytics service or keep that route on the legacy upstream until then                |
| 3.5  | GitHub release webhook                                                      | `updates` (`/api/webhooks/github` with `X-Hub-Signature-256`, or legacy `/api/webhook/release` with timestamp HMAC) | Trigger a real/approved prerelease: pending version created, `assets.stage` → `artifact.verify` → `assets.prune` tasks succeed, version auto-published, `/latest` and `/dist` serve it; repeated delivery is a duplicate; revoke keeps it offline                    |
| 3.6  | Announcements (`admin.axlmc.org` API + old client URL)                      | AxoAdmin proxy → `announcements`                                                                                    | Run `node scripts/migrate-supabase-announcements.mjs` preview, then `--execute`; compare counts; verify AxoAdmin list/edit/publish/withdraw/409 conflict and old `/api/public/announcements?version=&channel=stable` headers + response with the v1 parser           |

Ordering note: steps 3.5 and 3.6 can run after 3.3/3.4 are stable. Publish no
new versions to the new service before 3.3/3.4 cut over, or record them so a
rollback can recreate them in the legacy database.

## 4. Post-cutover checks

- Run the v1 contract checks from `docs/compat/legacy-contracts.md` against
  production through Cloudflare (public + admin).
- Confirm Prometheus/Grafana show traffic for all route classes, rate limiting
  works (429 only on the update-check route), and Loki shows JSON access logs.
- Confirm analytics reports: update checks, download requests, security feed
  requests and failures separated; raw detail access denied for admin token
  and allowed only with `ANALYTICS_RAW_TOKEN` (or OIDC `analytics.raw`), with
  audit rows in `analytics.raw_access_log`.
- Backups: enable nightly `pg_dump` of `axl_cloud`, verify restore into a
  scratch database, and keep `distdata` recoverable from GitHub releases.
- Rotate the legacy secrets and remove old deploy keys after decommission.

## 5. Decommission legacy services (after bake period, e.g. 1–2 weeks)

1. Confirm legacy access logs/metrics show no production traffic (except
   known admin pages still on old stats routes, which must be migrated first).
2. Stop the legacy update server and remove its reverse proxy/Caddy config.
3. Remove announcement reads/writes from Supabase; keep an export until the
   bake period ends, then delete the Supabase `announcements` table/policies.
4. Remove the temporary legacy gateway upstreams and `ASSETS_ALLOW_REVOKED_DOWNLOADS`
   override if enabled.
5. Update DNS/Cloudflare records, documentation, and AxoAdmin README to the
   final state.

## 6. Rollback

- **Route-level (preferred, seconds):** set the gateway upstream env for the
  affected class back to the legacy origin and restart gateway. Legacy
  services must stay running and their databases untouched until
  decommission.
- **Announcements:** AxoAdmin can be pointed back to Supabase by reverting
  its Vercel env/deployment; announcements written only to the new service
  after cutover must be exported (list via `/v1/admin/announcements`) and
  re-imported into Supabase or kept as the source of truth while only the
  public route is proxied.
- **Updates:** versions published only in the new service after cutover are
  not in the legacy DB; avoid publishing new versions during the rollback
  window or recreate them through the legacy release webhook.
- **Data safety:** never delete the legacy database, `dist/` files, or
  Supabase export until the bake period ends and backups are verified.
