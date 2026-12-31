<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Oxynote overlay

Oxynote (<https://github.com/oxynote/oxynote>) runs as a separate compose
project on the same host; it is not exposed through `gateway` or the public
domain.

## Attaching to the stack

1. Clone the pinned Oxynote release and use its `docker/prod` compose (or the
   Helm chart on Kubernetes) with its own Postgres database and S3-compatible
   object storage (MinIO or Cloudflare R2).
2. Attach the Oxynote web/core containers to the `axl-cloud_edge` Docker
   network so they can reach `prometheus:9090` and `loki:3100` from the
   observability overlay.
3. Publish Oxynote only on an internal hostname (e.g. `ox.axlmc.org`) behind
   Cloudflare Access / OIDC. Operators and the sync worker are the only
   clients.
4. Configure its data sources: Prometheus `http://prometheus:9090`, Loki
   `http://loki:3100`.

## Content conventions

See `docs/oxynote.md` for the announcement/release-note templates, tags,
approval status and the sync worker contract. The sync worker reads approved
documents through Oxynote's MCP/HTTP API with a service-account OAuth bearer
token and upserts them into the service databases; public traffic never
touches Oxynote.

## Verification spike (M2 follow-up)

Before relying on the sync worker against a live Oxynote instance, verify:

- how "approved/published" is represented on a document branch/review,
- the MCP/HTTP read method that returns approved page content for a service
  account token,
- whether any publish webhook/event exists (the plan assumes polling plus an
  on-demand trigger; the service admin API remains the fallback).
