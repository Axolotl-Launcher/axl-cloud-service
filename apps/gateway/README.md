<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# gateway

Public entry point for the Axolotl cloud ecosystem: request gatekeeper and
classifier that routes requests to the owning services. It contains routing,
gating and proxying logic only — no domain logic and no response caching.

See `docs/plans/2026-12-31-axl-cloud-service-plan.md` §6.1 and
`docs/compat/legacy-contracts.md` for legacy paths.

## Route classes

| Class                  | Paths                                                                           | Methods          | Gate                                          | Upstream      |
| ---------------------- | ------------------------------------------------------------------------------- | ---------------- | --------------------------------------------- | ------------- |
| `announcements.public` | `/api/public/announcements`, `/v1/announcements`                                | GET/HEAD/OPTIONS | none, CORS `*`                                | announcements |
| `announcements.admin`  | `/v1/admin/announcements*`                                                      | per contract     | admin                                         | announcements |
| `updates.public`       | `/latest`, `/api/versions*`, `/api/downloads/*`, `/api/health`, `/v1/updates/*` | per contract     | client context (service-validated)            | updates       |
| `updates.admin`        | `/api/admin/*`, `/v1/admin/versions*`, `/v1/admin/min-supported*`               | per contract     | admin                                         | updates       |
| `updates.webhook`      | `POST /api/webhook/release`, `POST /api/webhooks/github`                        | POST             | rate limit, HMAC in service                   | updates       |
| `assets.download`      | `/dist/*`                                                                       | GET/HEAD/OPTIONS | Cloudflare origin gate                        | assets        |
| `downloads.public`     | `/dl/*`, `/v1/downloads/resolve`                                                | GET/HEAD         | none                                          | mirrors       |
| `mirrors.agent`        | `/v1/mirror-agent/*`                                                            | per contract     | mirror agent token                            | mirrors       |
| `security.public`      | `/v1/security/feed`                                                             | GET/HEAD         | source + launcher version (service-validated) | security      |
| `news.public`          | `/v1/news/*`                                                                    | GET/HEAD/OPTIONS | none, CORS `*`                                | news          |
| default                | anything else                                                                   | —                | 404 envelope; 405 + `Allow`                   | —             |

## Configuration

Environment variables will be documented here when the proxy table and
listeners are implemented (`GATEWAY_UPSTREAMS_*`, `GATEWAY_ADMIN_TOKEN`,
`GATEWAY_CLOUDFLARE_ONLY`, ...).
