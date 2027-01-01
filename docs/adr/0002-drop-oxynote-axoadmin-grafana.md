<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# ADR 0002: Drop Oxynote; AxoAdmin for announcements, Grafana for dashboards

- Status: accepted
- Date: 2027-01-01
- Supersedes: ADR 0001 decision 6 (Oxynote middle platform)
- Amended by: ADR 0003 (AxoAdmin moved into `apps/axoadmin`; blue-green gateway routing)

## Context

ADR 0001 chose a self-hosted Oxynote instance as the content and operations
middle platform (document drafting/approval, runbooks, live metric/log pages,
MCP for agents). A live evaluation showed the single-container Oxynote stack
(PostgreSQL, auth, web, core, MCP, scheduler) is too heavy for what this
project actually needs. Most of its surface — MCP, AI assistant, variables,
data source queries, freshness hooks, Slack/GitHub apps, wiki runbooks — is
not required.

The user chose to keep only:

1. Content authoring/approval for announcements and release notes → the
   existing **AxoAdmin announcement page** (Next.js, `admin.axlmc.org`) stays
   the editing UI, with its backend moved from Supabase to the announcements
   service.
2. Metrics and log dashboards → **Grafana OSS** on top of the existing
   Prometheus + Loki + Alloy stack.

Everything else is dropped: no wiki, no runbook system, no MCP, no extra
database.

## Decisions

1. **Remove Oxynote completely** from this repository: the announcements sync
   worker, MCP client, Oxynote XML→Markdown converter, scheduler, CLI,
   `/internal/oxynote/*` endpoints, `OXYNOTE_*` configuration, the
   `announcements.source` / `source_ref` columns, `docs/oxynote.md`,
   `deploy/oxynote/`, and all related tests and docs. The Oxynote dev
   container, volume and image are deleted.
2. **AxoAdmin remains the announcement editor.** AxoAdmin's server-side
   announcement routes call the announcements admin API
   (`/v1/admin/announcements*`) with a service-side bearer token,
   `X-Axl-Operator` from the Access session and `If-Match` optimistic
   concurrency; the public legacy route keeps its URL and proxies to
   `/api/public/announcements`. The AxoAdmin form is extended to expose the
   newer model fields: `placements`, per-language translations (title, summary,
   body, action), `targeting` (channels, version range, platforms, package
   kinds, recommended version range), `priority`, `type`, schedule and
   `notify_on_edit`. Existing Supabase rows are migrated once through the
   admin API.
3. **Grafana** (`grafana/grafana`; the maintained OSS image — `grafana/grafana-oss`
   stopped updating after 12.4.0) joins `deploy/observability/`: provisioned Prometheus and
   Loki data sources, a starter `axl-cloud-overview` dashboard (gateway
   request rate/latency/status/rate limits, service metrics, container logs),
   loopback-bound port and deployment-provided admin credentials.
4. **No runbook replacement**: repository docs (`README.md`, `docs/adr/`,
   `docs/plans/`, `docs/compat/`) are the only operational documentation.

## Consequences

- Fewer moving parts: no Oxynote container, Postgres database, OAuth/MCP
  setup or token refresh to maintain.
- Announcements have a single writer path (AxoAdmin → admin API → Postgres);
  no polling sync or content-transformation layer.
- Announcement editing requires changes in the separate AxoAdmin repository
  and a one-time Supabase data migration.
- Observability is dashboard-first (Grafana); live metric/log blocks inside
  documents are gone and links to Grafana replace them.
- ADR 0001 decision 5 (JS control plane + Go data plane) and the rest of the
  architecture are unchanged.
