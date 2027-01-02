<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# ADR 0003: AxoAdmin in the cluster, blue-green gateway routing, consolidated state

- Status: accepted
- Date: 2027-01-01
- Amends: ADR 0002 (AxoAdmin lives in this monorepo instead of a separate repo)

## Context

AxoAdmin was a Vercel-hosted Next.js app with Supabase audit logs and
server-side proxies to the legacy update server and the new announcements
service. The old Update Server still serves production traffic, and the
cluster's gateway upstreams are static environment variables. The goal is one
cluster that replaces the scattered state (Vercel, Supabase, legacy update
server, external admin dependencies) and allows reversible cutovers.

## Decisions

1. **AxoAdmin moves into this monorepo as `apps/axoadmin`** (Next.js
   standalone output, built by `deploy/Dockerfile.node`, run as the
   `axoadmin` compose service). It stays protected by the same Cloudflare
   Access application; `CF_ACCESS_TEAM_DOMAIN`/`CF_ACCESS_AUDIENCE` JWT
   validation is unchanged.
2. **Audit logs move to cluster Postgres** (`axoadmin.audit_logs`, role and
   schema created by `deploy/postgres/init/010-create-roles.sh`). Supabase is
   retired after the announcement and audit export scripts finish.
3. **Update admin APIs point to the in-cluster `updates` service** and the
   old stats-v2 dashboard is replaced by a server-side proxy to the new
   `analytics` service (`/v1/admin/analytics/{overview,breakdown,failures,active}`,
   dimensions limited to those the analytics schema supports). Sponsors and
   telemetry remain external upstreams until their source is absorbed into
   the cluster.
4. **Gateway becomes host-aware and hot-reloads routing**:
   - `admin.ui` route class: any path/method on `admin.axlmc.org` and
     `admin-new.axlmc.org` proxies to the `axoadmin` upstream (before path
     rules, so AxoAdmin's own `/api/admin/*` routes are not captured by API
     classes).
   - `GATEWAY_ROUTING_FILE` (default `/etc/axl-cloud/routing.json`, directory
     mount `deploy/routing`) maps every route class to a named profile per
     upstream (`legacy`, `new`, plus reserved slot names such as `blue`,
     `green`). The file is validated and polled; valid changes swap proxies
     atomically, invalid changes keep the previous snapshot and increment a
     failure metric. Absent/invalid-at-startup rules: missing file falls back
     to `GATEWAY_UPSTREAM_*` and keeps polling; invalid existing file fails
     startup.
   - `GET /internal/routing` on the internal listener reports the live
     revision and per-class resolution; `gateway_routing_revision` and
     `gateway_routing_reloads_total` expose routing state to Prometheus.
5. **`deploy/scripts/route.mjs`** is the operator CLI: `init`, `status`,
   `verify`, `set <class|all> <profile>`, `set-slot <upstream> <profile> <url>`,
   `list`. It health-checks targets, atomically rewrites `routing.json`
   (bumping `revision`), appends `routing-history.jsonl`, and waits for the
   gateway's `/internal/routing` to reach the new revision.
6. **State consolidation**: announcement rows (`scripts/migrate-supabase-announcements.mjs`),
   audit logs (`scripts/migrate-supabase-audit-logs.mjs`), and legacy update
   catalog/artifacts (`updates import-legacy`, re-staging files through the
   assets internal API) move into cluster Postgres and the `distdata` volume.
   Historical legacy analytics are archived only.
7. **Cutover is per route class** (`legacy` ↔ `new`), with AxoAdmin's public
   hostname switched at Cloudflare DNS from Vercel to the cluster (Vercel
   deployment kept until bake). Slot names are already understood by the
   gateway so per-release blue/green slots can reuse the same routing file
   later without gateway changes.
8. **Sponsors/Telemetry**: source lives elsewhere; their roles/schemas,
   container services, AxoAdmin proxy targets, and gateway routing profiles
   are added when the source paths are provided, following the same
   blue-green pattern.

## Consequences

- One repository, one compose stack, one Postgres instance, no Vercel or
  Supabase runtime dependency.
- Legacy Update Server and Vercel AxoAdmin are referenced only as named
  `legacy` routing targets during the migration window, then removed.
- Gateway holds routing state and must be restarted only for code upgrades,
  not for traffic switches.
- Update analytics UI loses geo/browser/device splits that the old stats API
  exposed; the new analytics dimensions are client version/channel/platform/
  arch/package kind/source/UA class plus daily egress IP activity.

## Production release slots

OpenResty switches between two warmed gateways after the inactive slot passes
readiness and contract probes. Slot gateways share the routing file and resolve
canonical `new` read-route targets locally. Explicit operator profiles and
control-plane routes keep their configured targets. The updates publisher and
assets writer remain singletons. The previous read slot stays live for draining
and rollback. Migrations must support both versions while the slots overlap.
