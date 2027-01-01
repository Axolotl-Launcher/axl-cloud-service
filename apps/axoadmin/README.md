# AxoAdmin

Axolotl unified admin console for Axolotl Launcher / Project-Sundial. Built
with Next.js, React, Tailwind CSS and shadcn/ui, protected by Cloudflare
Access, and deployed as a container in the cluster next to the other
`axl-cloud-service` services.

## Local development

Copy `.env.example` to `.env.local` and set `AXOADMIN_MOCK_AUTH=true` only for
local development (`NODE_ENV=development` is required for the mock identity to
take effect). Then run:

```sh
pnpm --filter @axl-cloud/axoadmin dev
```

Other scripts: `build`, `start`, `lint`, `typecheck`, `check` (`eslint .` and
`tsc --noEmit`), and `db:migrate`.

## Cluster deployment

The container image is built from the repository root with `deploy/Dockerfile.node`:

```sh
docker build -f deploy/Dockerfile.node -t axl/axoadmin:local .
```

The image runs `node apps/axoadmin/server.js` from the Next.js standalone
output on port `3000` as the non-root `node` user. `GET /api/health` is an
unauthenticated liveness endpoint returning
`{"status":"ok","service":"axoadmin"}`; the compose healthcheck uses it.

Environment variables (see `.env.example` and `deploy/compose.yaml`):

| Variable                                                                                                           | Notes                                                                                                                        |
| ------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------- |
| `CF_ACCESS_TEAM_DOMAIN`, `CF_ACCESS_AUDIENCE`                                                                      | Cloudflare Zero Trust team domain (without scheme or `.cloudflareaccess.com`) and Access application audience/tag.           |
| `AXOADMIN_MOCK_AUTH`                                                                                               | Development only; when `true` with `NODE_ENV=development`, admin APIs use a local mock identity.                             |
| `ADMIN_DATABASE_URL`                                                                                               | Cluster Postgres connection string for the `axoadmin` schema (audit logs). Required for audit reads/writes.                  |
| `ANNOUNCEMENTS_ORIGIN`, `ANNOUNCEMENTS_ADMIN_TOKEN`                                                                | Announcements service origin and server-side bearer token for `/v1/admin/announcements/*`.                                   |
| `ANALYTICS_ORIGIN`, `ANALYTICS_ADMIN_TOKEN`                                                                        | Analytics service origin and server-side bearer token for `/v1/admin/analytics/*` reports. Never exposed to the browser.     |
| `UPDATE_SERVER_ORIGIN`, `UPDATE_SERVER_ADMIN_TOKEN`, `UPDATE_SERVER_DIRECT_ORIGIN`                                 | Updates service origin, admin bearer token and optional direct origin for the legacy `/api/versions*` / `/api/admin/*` APIs. |
| `SPONSOR_GATEWAY_ORIGIN`, `SPONSOR_GATEWAY_ADMIN_TOKEN`, `SPONSOR_GATEWAY_DIRECT_ORIGIN`, `TELEMETRY_ADMIN_ORIGIN` | External sponsor gateway and telemetry upstreams kept until those features are absorbed into the cluster.                    |

Cloudflare Access must protect the admin pages and `/api/admin/*` with the
GitHub `axolotl-launcher` organization policy. Only `/api/public/announcements`
and `/api/health` allow anonymous access; do not open up the admin APIs. The
in-cluster gateway must preserve the `CF-Access-Jwt-Assertion` header; AxoAdmin
validates issuer, audience and RS256 signature server-side. Unauthenticated
requests return 401 and missing deployment configuration or unreachable
upstreams return 503. The in-app `/login` route is only a compatibility
redirect to Cloudflare Access.

## Audit logs (cluster Postgres)

Audit logs live in the `axoadmin` schema in the shared cluster Postgres
instance. Apply migrations with:

```sh
ADMIN_DATABASE_URL=postgres://axoadmin:<password>@127.0.0.1:5432/axl_cloud?sslmode=disable \
pnpm --filter @axl-cloud/axoadmin db:migrate
```

`scripts/migrate.mjs` applies `db/migrations/*.sql` in order under a
transaction-scoped advisory lock and records versions in
`axoadmin.schema_migrations`. `0001_audit_logs.sql` creates
`axoadmin.audit_logs` matching the legacy Supabase table columns and types
(`id uuid`, `actor_name`, `actor_email`, `action`, `resource_type`,
`resource_id`, `details jsonb`, `created_at timestamptz`).

`lib/db.ts` creates the `postgres` client lazily from `ADMIN_DATABASE_URL` and
is only imported by server-side code. `recordAudit()` is best-effort: when
`ADMIN_DATABASE_URL` is unset or the insert fails it logs a warning and returns
without throwing so the primary admin mutation still succeeds. The
`GET /api/admin/audit-logs` route returns the latest 500 rows ordered by
`created_at desc, id desc`; when `ADMIN_DATABASE_URL` is unset it returns 503
`{"message":"审计数据库尚未配置"}`.

## Analytics proxy and update analytics page

`app/api/admin/analytics/[...path]/route.ts` is a GET-only server-side proxy to
`${ANALYTICS_ORIGIN}/v1/admin/analytics/<path>`. It requires an Access session,
whitelists path segments `overview|breakdown|failures|active` and query
parameters `from,to,route_class,dimension`, injects
`Authorization: Bearer ${ANALYTICS_ADMIN_TOKEN}` server-side, returns
`Cache-Control: no-store`, times out after 10 seconds, and maps upstream
errors to the shared AxoAdmin `{"error":{"code","message"}}` shape. Missing
configuration returns 503 `analytics_unconfigured`.

The `/updates/analytics` page uses these routes for the overview table and
summary cards, client-dimension breakdowns (`client_version`, `channel`,
`platform`, `arch`, `package_kind`, `source`, `user_agent_class`), failure
counts and daily distinct egress IP / request activity. The old Update Server
`/stats*` endpoints are no longer proxied by `lib/api/update-server.ts`.

The dashboard uses the Analytics overview for request and traffic totals.
`GET /api/admin/cluster/targets` requires an Access session and reads only job
names and scrape health from the configured server-side `PROMETHEUS_ORIGIN`.
The observability Compose overlay sets it to the internal Prometheus listener.

## One-time Supabase migrations

Supabase is no longer used at runtime; the legacy `supabase/` folder and
Supabase client helpers were removed. Two one-time migration scripts remain;
they read legacy Supabase rows through REST (`SUPABASE_URL` or
`NEXT_PUBLIC_SUPABASE_URL` plus `SUPABASE_SERVICE_ROLE_KEY`) or a `--file`
JSON export, default to a read-only preview, and only write with `--execute`:

- `scripts/migrate-supabase-announcements.mjs` imports legacy announcements
  into the announcements service (`ANNOUNCEMENTS_ORIGIN` +
  `ANNOUNCEMENTS_ADMIN_TOKEN`; optional `--state`, `--only`, `--operator`).
- `scripts/migrate-supabase-audit-logs.mjs` imports legacy `audit_logs` rows
  into `axoadmin.audit_logs` using `ADMIN_DATABASE_URL`. It preserves `id` and
  `created_at`, inserts with `ON CONFLICT (id) DO NOTHING` so reruns are
  idempotent, prints a state/summary line, and exits non-zero on failures.

```sh
# preview
node apps/axoadmin/scripts/migrate-supabase-audit-logs.mjs --file audit-logs.json

# execute after preview and db:migrate
ADMIN_DATABASE_URL=postgres://axoadmin:<password>@db:5432/axl_cloud?sslmode=disable \
node apps/axoadmin/scripts/migrate-supabase-audit-logs.mjs --execute
```
