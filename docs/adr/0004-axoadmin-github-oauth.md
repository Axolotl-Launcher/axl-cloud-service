<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# ADR 0004: GitHub OAuth and server-side sessions for AxoAdmin

- Status: accepted
- Date: 2027-01-02
- Amends: ADR 0003, decision 1

## Context

The admin UI relied on an external Access policy. When that policy was absent,
unauthenticated browsers could load the dashboard shell while its API calls
failed. Administrators need to sign in through GitHub on the public admin host.

## Decision

AxoAdmin handles the GitHub OAuth authorization code flow with PKCE and requests
only `read:org`. A single-use browser-bound login attempt expires after ten
minutes. The authenticated user's membership in the configured organization
must be active. GitHub access tokens are discarded after this check.

The existing `axoadmin` Postgres schema stores pending login attempts and
revocable sessions. The browser receives a host-only HttpOnly session cookie.
AxoAdmin stores its hash, the GitHub ID, login, organization and expiry.
Middleware guards page navigation and admin API requests, including direct
requests to nested pages. The admin layout and each API handler also enforce
a server-side session check. Login, OAuth endpoints, static assets, liveness
and the legacy public announcements endpoint remain public.

## Consequences

GitHub sign-in needs OAuth App credentials, a canonical HTTPS origin and
database availability. Membership is rechecked at the next sign-in,
within one hour. Logout revokes the current session immediately. Other services
keep their existing OIDC and service-token policies. The distribution origin
and its Cloudflare gate are unaffected.
