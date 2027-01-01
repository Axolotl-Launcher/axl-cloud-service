<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Deployment

Production stack for the Axolotl cloud ecosystem. Nothing here has been run
against a live host yet; the compose file and images are the planned topology.

## Files

- `compose.yaml` — gateway, all services, Postgres 18, Caddy, volumes.
- `Dockerfile.go` — multi-stage build for any Go service (`--build-arg APP=<name>`).
- `Dockerfile.bun` — multi-stage build for Bun/Elysia services (bundles `src/index.ts`
  with Bun and copies migrations/glossary assets).
- `caddy/Caddyfile` — TLS + reverse proxy to `gateway:8080` with streaming-friendly
  settings (no compression, `flush_interval -1`). Mounted as a directory
  (`./caddy:/etc/caddy`) so it also works on Docker runtimes that reject
  single-file bind mounts.
- `postgres/init/010-create-roles.sh` — creates one least-privilege role and
  schema per service on first database initialization.
- `.env.example` — required secrets and tunables; copy to `deploy/.env`.
- `observability/` — Prometheus + Loki + Grafana Alloy + Grafana overlay with
  provisioned data sources and the starter `Axolotl Cloud Overview` dashboard.

## Topology

```text
Cloudflare (orange cloud: update./dist./api.axlmc.org)
        │  TLS (Full strict)
      Caddy :80/:443
        │
     gateway :8080 ──┬── announcements :8081 (Bun/Elysia)
                     ├── updates       :8082
                     ├── assets        :8083 (volume distdata -> /data/dist)
                     ├── mirrors       :8084
                     ├── security      :8085
                     ├── news          :8086
                     ├── analytics     :8087
                     └── (news-pipeline :8088 runs independently)
      Postgres 18 (database axl_cloud, schema + role per service)
      Prometheus + Loki + Alloy + Grafana (optional overlay, internal only)
```

All services expose `/metrics` only on their internal listener (`:9090`–`:9097`);
Prometheus scrapes those targets. Logs are JSON lines on stdout and are shipped
to Loki by Alloy; Grafana reads both data sources.

Announcement authoring lives in **AxoAdmin** (`admin.axlmc.org`, separate
repository): its server-side routes call this stack's announcements admin API
with a service bearer token, the operator's Access session identity and
`If-Match` revisions; its public legacy route proxies to the announcements
service. There is no wiki/middle-platform service in this stack.

## First run

```sh
cp deploy/.env.example deploy/.env
# edit secrets and public origins
docker compose -f deploy/compose.yaml --env-file deploy/.env up -d --build
```

Migrations: Go services run embedded migrations on startup; `announcements`
runs `src/migrate.ts` on startup. Each service uses its own database role, so
the init script must have created the schema and granted database `CREATE`.

## Cloudflare and trusted proxies

- Put `update.axlmc.org`, `dist.axlmc.org` and `api.axlmc.org` behind the
  Cloudflare proxy (orange cloud), TLS mode Full (strict).
- The origin firewall should only accept Cloudflare IP ranges (or use a
  Cloudflare Tunnel). `GATEWAY_CLOUDFLARE_ONLY=true` and
  `ASSETS_CLOUDFLARE_ONLY=true` enforce the gate in-process as defence in
  depth.
- `TRUSTED_PROXY_CIDRS` must include the Docker bridge subnet (`172.28.0.0/16`)
  and loopback so real client IP resolution walks `X-Forwarded-For` correctly
  from Cloudflare → Caddy → gateway → assets. Override it if you change the
  compose subnet or run behind another proxy.
- `AXL_SITE_ADDRESS` selects the Caddy listen address (e.g. `api.axlmc.org`
  for automatic ACME or `:80` behind a tunnel). Set `ACME_EMAIL`.

## Admin authorization

Each service receives its own admin token (`ANNOUNCEMENTS_ADMIN_TOKEN`,
`UPDATES_ADMIN_TOKEN`, `MIRRORS_ADMIN_TOKEN`, `SECURITY_ADMIN_TOKEN`,
`ANALYTICS_ADMIN_TOKEN`), passed as that service's `ADMIN_TOKEN`; a token for
one role cannot call another service's admin API. Raw analytics request
details require the separate `ANALYTICS_RAW_TOKEN`. Every admin mutation
records the actor (`X-Axl-Operator`) and before/after diff in the service's
audit log. Per-user OIDC / Cloudflare Access role mapping is a planned
follow-up; until then AxoAdmin server-side proxies hold the per-role tokens.

## Database roles

`deploy/postgres/init/010-create-roles.sh` creates roles/schemas
`announcements`, `updates`, `assets`, `mirrors`, `security`, `analytics`,
`news`; all share the `AXL_DB_PASSWORD` secret. Each service connects with its
own role: `postgres://<service>:<AXL_DB_PASSWORD>@db:5432/axl_cloud`. Cross-service data
access is not granted; services talk over internal HTTP with
`INTERNAL_SERVICE_TOKEN`.

## Backups

- Nightly `pg_dump` of `axl_cloud`.
- `distdata` can be re-staged from GitHub releases; keep the manifest rows
  (database) for 302 fallback behaviour.

## Observability overlay

```sh
docker compose -f deploy/compose.yaml -f deploy/observability/compose.yaml up -d
```

Prometheus scrapes the internal metrics listeners; Alloy tails container logs
into Loki. Grafana is provisioned with both data sources (`Prometheus`,
`Loki`) and the starter dashboard `Axolotl Cloud Overview` (gateway request
rate by route class, 5xx/429 ratios, duration p95, service scrape targets and
container logs).

- UI: `http://127.0.0.1:${GRAFANA_PORT:-3000}` (loopback-bound by default;
  reach it through an SSH tunnel or Cloudflare Access/Tunnel in production).
- Image: `grafana/grafana` (the maintained OSS repository; `grafana/grafana-oss`
  stopped receiving updates after Grafana 12.4.0).
- Login: `GRAFANA_ADMIN_USER` / `GRAFANA_ADMIN_PASSWORD` from `deploy/.env`
  (sign-up and anonymous access are disabled).
- Dashboards live in `observability/grafana/dashboards/` and are provisioned
  read-only from `observability/grafana/provisioning/`.
