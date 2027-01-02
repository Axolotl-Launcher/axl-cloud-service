-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

CREATE TABLE axoadmin.oauth_flows (
  browser_hash text PRIMARY KEY,
  state text NOT NULL,
  verifier text NOT NULL,
  return_to text NOT NULL,
  expires_at timestamptz NOT NULL DEFAULT now() + interval '10 minutes'
);

CREATE TABLE axoadmin.sessions (
  token_hash text PRIMARY KEY,
  github_id bigint NOT NULL,
  login text NOT NULL,
  organization text NOT NULL,
  expires_at timestamptz NOT NULL
);

CREATE INDEX oauth_flows_expires_at_idx ON axoadmin.oauth_flows (expires_at);
CREATE INDEX sessions_expires_at_idx ON axoadmin.sessions (expires_at);
