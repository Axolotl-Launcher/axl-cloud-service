<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Working in axl-cloud-service

Official cloud ecosystem for Axolotl Launcher / Project-Sundial. Reply to the
user in their language (Simplified Chinese unless they switch). Keep
agent-facing documentation in English.

The archived plan lives at
`docs/plans/2026-12-31-axl-cloud-service-plan.md`. Read it before making
architectural decisions. Where this file and the plan disagree, this file wins.

## Ground rules

- License is AGPL-3.0-or-later. Every source file starts with the two SPDX
  header lines naming `2026 Axolotl Team` and `AGPL-3.0-or-later`.
- Never hardcode secrets. Configuration comes from environment variables;
  document them in `.env.example` and the owning package README.
- Legacy v1 contracts stay compatible: `/api/public/announcements`, `/latest`,
  `/api/versions*`, `/api/downloads/*`, `/dist/*`. New capabilities go under
  `/v1/*`. Port old test cases from Axolotl-Update-Server as acceptance tests
  when implementing the compatibility surface.
- Shared error envelope everywhere: `{"error":{"code","message","request_id"}}`.
  Request ID header is `X-Request-ID`.
- Go services use Go 1.27 + Echo v5 + `packages/go/servicekit`. TS services use
  Bun + Elysia + `@axl-cloud/service-kit`. Do not add another web framework.
- One Postgres instance, one schema and one least-privilege role per service.
  Cross-service calls go through internal HTTP with service tokens.
- Record architectural decisions that change the plan in `docs/adr/`.

## Repo layout

See `README.md`. Every Go or Bun application is a workspace package with a
`package.json` so Turbo can graph and cache its tasks. Go modules are tied
together by the root `go.work`. Turbo tasks: `build`, `test`, `lint`,
`typecheck`, `check`, `dev`, `db:migrate`. `check` is the gate CI runs.

## Commands

- `pnpm install` — install JS workspace dependencies (pnpm 12, catalog mode).
- `pnpm check` — contracts drift check + `turbo run check`.
- `pnpm build`, `pnpm test`, `pnpm lint`, `pnpm typecheck`, `pnpm fmt`.
- `pnpm run repo:spdx` — SPDX header check over tracked files.
- Go package: `go test ./...` from the module directory, or
  `pnpm turbo run check --filter=./packages/go/<name>`.
- TS package: `bun test` in the package directory.

## Commit and PR rules

- Commits are signed (`commit.gpgsign=true`); DCO `Signed-off-by` is required
  and must be the actual committer identity from git config. Never invent
  people, emails, links or issue numbers.
- Never add `Co-authored-by` for models or tools. Use `Assisted-by: <tool>` and
  end trailers with `Signed-off-by`.
- Do not hand-write `Change-Id`.
- PR titles: `<type>(<scope>): <imperative summary>` (<= 72 chars). Fill
  `.github/PULL_REQUEST_TEMPLATE.md` sections in order.

## Boundaries and changes

- Read the owning service/package before editing. Keep domain logic in its
  owning package; gateway does routing, gating and proxying only.
- Generated contract files are never edited by hand: change the OpenAPI/JSON
  Schema source under `packages/contracts` and regenerate.
- Prefer small, reversible changes. Run the narrowest relevant check while
  iterating, then the package `check` and root `pnpm check` before finishing.
- Do not commit local env files, build output, or downloaded artifacts.
