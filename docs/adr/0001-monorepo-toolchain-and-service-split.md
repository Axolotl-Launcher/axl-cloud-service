<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# ADR 0001: Monorepo, toolchain, license and service split

- Status: accepted (decision 6 on Oxynote is superseded by ADR 0002)
- Date: 2026-12-31

## Context

`axl-cloud-service` is the official cloud ecosystem around Project-Sundial and
must keep the existing Axolotl v1 clients working while the new launcher adopts
a richer contract (staged rollouts, mirrors, security advisories, rich
announcements, analytics). The previous backend landscape is fragmented:

- `Axolotl-Update-Server` (Go, Gin + GORM): update manifest, downloads, `/dist`
  distribution, release webhook, admin and analytics APIs.
- `AxoAdmin` (Next.js + Supabase): announcement backend and admin UI, proxies
  the update server admin API.
- Announcement fetching in the v1 launcher hits
  `https://admin.axlmc.org/api/public/announcements?version=&channel=stable|beta`.
- Project-Sundial fetches English Minecraft News directly from Mojang's search
  endpoint and article pages.

## Decisions

1. **Single public monorepo**, hosted at
   `github.com/Axolotl-Launcher/axl-cloud-service`, public, Git object format
   **SHA-256**, default branch `main`.
2. **License: AGPL-3.0-or-later** for the whole repository. Legacy update
   server code is organization-owned and can be relicensed here after checking
   contributor records; borrowed AGPL code from `hataraku` is compatible.
3. **Toolchain**: pnpm 12 workspace with catalog + `minimumReleaseAge: 2880`,
   Turbo 2 for task orchestration/caching (every Go/Bun app carries a minimal
   `package.json`), Go 1.27 workspace (`go.work`) across Go modules, Bun 1.5 for
   TypeScript runtime/tests. Root `pnpm check` is the CI gate.
4. **Two shared service kits**:
   - TS `@axl-cloud/service-kit` on Elysia + Bun (control plane).
   - Go `packages/go/servicekit` on Echo v5 (data plane).
     Both enforce the same conventions: `X-Request-ID`, unified error envelope
     `{"error":{"code","message","request_id"}}`, `/healthz` + `/readyz`,
     Prometheus `/metrics` on an internal listener, bearer/service-token auth,
     GitHub webhook HMAC verification, security headers and trusted-proxy aware
     client IP handling.
5. **JS control plane + Go data plane**:
   - Bun + Elysia: `announcements`, `news-pipeline`.
   - Go + Echo: `gateway`, `updates`, `assets`, `mirrors`, `security`,
     `analytics`, `news`.
6. **Oxynote as content + operations middle platform** (self-hosted,
   Apache-2.0). It hosts announcement/release-note drafting and approvals,
   runbooks, checklists and Prometheus/Loki dashboards. Public traffic never
   reaches Oxynote: approved content is synced into service-owned databases by
   a worker; per-service admin APIs remain the fallback and emergency path.
7. **Strangler migration**: the gateway front doors the old services first,
   then routes switch one by one to the new in-repo implementations; the old
   update server and Supabase announcement backend are retired only after a
   bake period. Legacy v1 APIs remain compatible; new capabilities live under
   `/v1/*`.
8. **Contracts are language-neutral**: OpenAPI 3.1 + JSON Schema in
   `packages/contracts/spec/`; TypeScript types via `openapi-typescript`, Go
   types via `oapi-codegen -generate types`. Generated files are committed and
   drift-checked (`generate.ts --check`).
9. **One Postgres instance, one schema and one least-privilege role per
   service**; cross-service calls use internal HTTP with service tokens.
   Blob files are owned exclusively by `assets`.
10. **Minecraft News**: machine-translated and auto-published with explicit
    machine-translation disclosure, source attribution and original links;
    revised by new revisions, never gated on human review.

## Consequences

- Go and TypeScript packages share one task graph while each language keeps
  its native tooling and tests.
- Every deployable has a single obvious owner; gateway stays business-logic
  free.
- Required additions on the Project-Sundial side: anonymous persistent
  `install_id`, client declaration headers, local security-rule evaluator and
  remediation flow, consumer of `/v1/announcements` and `/v1/updates/check`.
- Oxynote's approved-content read path must be validated by a spike in M2;
  polling + manual sync is the fallback.
