<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Oxynote middle platform (planned)

Oxynote (<https://github.com/oxynote/oxynote>, Apache-2.0) is deployed
internally as the content and operations middle platform. It is never on the
public request path.

## Deployment

- Upstream `docker/prod` compose or Helm chart, pinned image digests.
- Dedicated internal hostname protected by Cloudflare Access / OIDC; only
  operators and the sync workers can reach it.
- Separate Postgres database and S3-compatible object storage.
- Prometheus scrapes every service's internal `/metrics`; logs are shipped to
  Loki. Oxynote pages reference these data sources for live charts and logs.

## Content conventions

- Announcement pages live in a dedicated workspace/tag and follow the template:
  metadata block (placements, priority, type, targeting, schedule, action
  links, language) plus Markdown body with images.
- Release notes are plain Markdown pages linked from the version record.
- Translation glossary and pipeline runbooks are maintained as ordinary pages;
  they do not gate MC News publishing.
- Review and approval happen in Oxynote. A sync worker (M2) reads approved
  documents through Oxynote's MCP/HTTP API with a service-account OAuth bearer
  token, validates the template, and upserts records with `source=oxynote`,
  keyed by Oxynote document ID. Invalid documents are rejected with a logged
  reason surfaced in sync status.
- Native records (`source=native`) are edited only through the service admin
  API; the two sources never overwrite each other.
- Oxynote publish hooks are not assumed: sync is periodic plus an on-demand
  trigger. The service admin API is always the emergency path.
