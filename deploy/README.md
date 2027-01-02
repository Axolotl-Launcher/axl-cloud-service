<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Deployment

Production stack for the Axolotl cloud ecosystem.

See the [Rainyun operations runbook](../docs/runbooks/rainyun-operations.md)
for the active production topology, release verification, and incident triage.

## Files

- `compose.yaml` — gateway, all services, Postgres 18, Caddy, volumes.
- `Dockerfile.go` — multi-stage build for any Go service (`--build-arg APP=<name>`).
- `Dockerfile.bun` — multi-stage build for Bun/Elysia services (bundles `src/index.ts`
  with Bun and copies migrations/glossary assets).
- `Dockerfile.node` — multi-stage Next.js standalone build for `apps/axoadmin`.
- `caddy/Caddyfile` — TLS + reverse proxy to `gateway:8080` with streaming-friendly
  settings (no compression, `flush_interval -1`). Mounted as a directory
  (`./caddy:/etc/caddy`) so it also works on Docker runtimes that reject
  single-file bind mounts.
- `routing/routing.example.json` — blue-green routing file template (copied to
  the gitignored `routing/routing.json` via `route.mjs init`).
- `scripts/route.mjs` — operator CLI for blue-green routing (`init`, `status`,
  `verify`, `set`, `set-slot`, `list`).
- `postgres/init/010-create-roles.sh` — creates one least-privilege role and
  schema per service on first database initialization.
- `.env.example` — required secrets and tunables; copy to `deploy/.env`.
- `observability/` — Prometheus + Loki + Grafana Alloy + Grafana overlay with
  provisioned data sources and the starter `Axolotl Cloud Overview` dashboard.

## Topology

```text
Cloudflare (orange cloud: update./dist./api./admin.axlmc.org)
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
                     ├── axoadmin      :3000 (Next.js standalone)
                     └── (news-pipeline :8088 runs independently)
      Postgres 18 (database axl_cloud, schema + role per service)
      Prometheus + Loki + Alloy + Grafana (optional overlay, internal only)
```

Go and Bun services expose `/metrics` only on their internal listener
(`:9090`–`:9097`); Prometheus scrapes those targets. AxoAdmin is a Next.js UI
with no metrics listener. Logs are JSON lines on stdout and are shipped to Loki
by Alloy; Grafana reads both data sources. The gateway also opens its internal
listener on loopback (`GATEWAY_INTERNAL_PORT`, default `9090`) for
`/internal/routing`, `/internal/probe` and `/metrics`.

**AxoAdmin** (`apps/axoadmin`, host class `admin.ui` on `admin.axlmc.org` and
`admin-new.axlmc.org`) is the in-cluster admin UI. Its server-side routes call
the in-cluster announcements, updates and analytics APIs with per-service bearer
tokens and store audit logs in `axoadmin.audit_logs`. GitHub OAuth and revocable
Postgres sessions protect admin pages and APIs. Sponsors and
telemetry proxies still point at external upstreams until those services are
absorbed into the cluster. There is no wiki/middle-platform service in this
stack.

## First run

```sh
cp deploy/.env.example deploy/.env
# edit secrets and public origins
docker compose -f deploy/compose.yaml --env-file deploy/.env up -d --build
```

Migrations: Go services run embedded migrations on startup; `announcements`
runs `src/migrate.ts` on startup; the `axoadmin` container runs
`node apps/axoadmin/scripts/migrate.mjs` before `server.js`. Each service uses
its own database role, so the init script must have created the schema and
granted database `CREATE`.

Generate the routing file before starting the gateway (it is gitignored):

```sh
node deploy/scripts/route.mjs init
node deploy/scripts/route.mjs status
node deploy/scripts/route.mjs verify all new
node deploy/scripts/route.mjs set updates.public new
```

`routing.json` maps each route class to a named profile per upstream
(`legacy`, `new`, reserved `blue`/`green`); the gateway hot-reloads valid
changes without restarting. Health checks probe through the gateway's internal
`/internal/probe` endpoint so compose service names resolve from the deploy
host. See `docs/runbooks/production-cutover.md` for the cutover and rollback
procedure.

## Rainyun deployments

Push to `production` to run the workspace CI. Changes outside the documentation
paths also publish ten application images to GHCR by commit SHA and deploy them
to Rainyun. The gate compares the pushed trees, including multi-commit pushes.
Keep the image prefix `ghcr.io/axolotl-launcher/axl-cloud-service` in the workflow
in sync with the installed deploy command across repository renames.

The release job SSHes into the host using the `production` GitHub environment.
Restrict that environment to the `production` branch and set:

| Kind     | Name                 | Value                                               |
| -------- | -------------------- | --------------------------------------------------- |
| Secret   | `DEPLOY_SSH_KEY`     | Private key for the dedicated deployment account.   |
| Variable | `DEPLOY_HOST`        | SSH host for Rainyun.                               |
| Variable | `DEPLOY_PORT`        | SSH port for Rainyun.                               |
| Variable | `DEPLOY_KNOWN_HOSTS` | Verified OpenSSH host key line, including the port. |

Install `scripts/rainyun-production.sh` as `/usr/local/sbin/axl-cloud-deploy`,
owned by `root` and mode `0755`. Give the dedicated `axl-cloud-deploy` user
only `NOPASSWD: /usr/local/sbin/axl-cloud-deploy ""` access and preserve
`SSH_ORIGINAL_COMMAND` for that command in sudoers. Its public key must use
the authorized-key options `restrict,command="/usr/bin/sudo -n /usr/local/sbin/axl-cloud-deploy"`.
The `check` SSH command verifies that the endpoint is installed.

The host uses its existing runtime environment file, OpenResty Compose overlay
and live routing directory. It deploys by image digest after checking the image
revision and the branch tip. A newer documentation-only descendant can coexist
with an in-flight deployment of the same application inputs. The inactive read
slot must pass readiness and request probes before OpenResty changes upstreams.
The active slot is kept running through the next deployment. Automated rollback
restores the prior gateway listener and rolls back any control-plane containers
already replaced. Database migrations must be compatible with both releases.
See the [operations runbook](../docs/runbooks/rainyun-operations.md#prepare-the-ingress-for-blue-green-deployments)
for the one-time ingress setup and listener-only rollback.

## Cloudflare and trusted proxies

- Put `update.axlmc.org`, `dist.axlmc.org` and `api.axlmc.org` behind the
  Cloudflare proxy (orange cloud), TLS mode Full (strict). Admin sign-in
  works over public HTTPS independently of Cloudflare Access. Preserve
  `Host` and set `X-Forwarded-Proto` at the trusted TLS terminator.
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

For new installations and migrations, follow the [GitHub OAuth setup](../apps/axoadmin/README.md#github-oauth-setup).
Set `AXOADMIN_ORIGIN`, `AXOADMIN_GITHUB_CLIENT_ID`, `AXOADMIN_GITHUB_CLIENT_SECRET`
and `AXOADMIN_GITHUB_ORG` in the runtime environment. The configured origin must
match the GitHub callback and browser host. Missing credentials disable sign-in.
Use a separate app and origin when testing a second hostname. Once OAuth works,
retire the old Access application for the admin host. Keep the old Access policy
available for rollback to a pre-OAuth build.

Each service receives its own admin token (`ANNOUNCEMENTS_ADMIN_TOKEN`,
`UPDATES_ADMIN_TOKEN`, `MIRRORS_ADMIN_TOKEN`, `SECURITY_ADMIN_TOKEN`,
`ANALYTICS_ADMIN_TOKEN`), passed as that service's `ADMIN_TOKEN`; a token for
one role cannot call another service's admin API. Raw analytics request
details require the separate `ANALYTICS_RAW_TOKEN`. Every admin mutation
records the actor (`X-Axl-Operator`) and before/after diff in the service's
audit log. Services also accept OIDC JWTs (e.g. a Cloudflare Access
assertion) mapped to roles via `OIDC_*` and per-service `*_OIDC_DEFAULT_ROLES`
when configured; static per-role tokens remain supported. AxoAdmin's
server-side proxies currently hold the per-role tokens and record admin UI
audit rows in the cluster `axoadmin.audit_logs` table.

## Database roles

`deploy/postgres/init/010-create-roles.sh` creates roles/schemas
`announcements`, `updates`, `assets`, `mirrors`, `security`, `analytics`,
`news`, `axoadmin`; all share the `AXL_DB_PASSWORD` secret. Each service
connects with its own role: `postgres://<service>:<AXL_DB_PASSWORD>@db:5432/axl_cloud`.
Cross-service data access is not granted; services talk over internal HTTP with
`INTERNAL_SERVICE_TOKEN`.

## Backups

- Schedule a nightly `pg_dump` of `axl_cloud` and verify the archived copies.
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
