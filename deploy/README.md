<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Deployment (planned)

This directory will hold the production compose stack, Dockerfiles, Caddyfile,
Oxynote overlay and observability configuration. Nothing here is live yet.

## Target topology

```text
Cloudflare (proxy, orange cloud for update./dist./api.axlmc.org)
        │
    Caddy (TLS) ──► gateway ──┬── updates
                             ├── assets   (volume: dist)
                             ├── mirrors
                             ├── security
                             ├── news
                             ├── announcements
                             └── analytics
    Postgres 18 (database axl_cloud, one schema + role per service)
    Oxynote stack (internal only, own compose project)
    Prometheus + Loki (internal only, scraped by Oxynote data sources)
```

## Domains

- `update.axlmc.org`, `dist.axlmc.org` — legacy v1 compatibility, fronted by
  the gateway.
- `api.axlmc.org` — canonical versioned API (`/v1/*`) for Project-Sundial.
- `admin.axlmc.org` — AxoAdmin UI (stays on Vercel for now); server-side calls
  forward the operator's Cloudflare Access JWT to admin APIs.

## Planned production files

- `deploy/compose.yaml` — services, Postgres, Caddy, volumes, healthchecks.
- `deploy/Dockerfile` — multi-stage build parameterized by app (Go apps and
  Bun apps).
- `deploy/Caddyfile` — reverse proxy to gateway.
- `deploy/oxynote/` — upstream compose/Helm values + internal access notes.
- `deploy/observability/` — Prometheus scrape config, Loki/Alloy config.
- `deploy/cloudflare/` — origin gate notes, DNS and cache rules.

Secrets are injected through environment files on the host and never committed.
