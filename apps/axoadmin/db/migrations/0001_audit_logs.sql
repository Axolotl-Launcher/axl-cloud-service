-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

CREATE SCHEMA IF NOT EXISTS axoadmin;

-- Matches the legacy Supabase public.audit_logs columns and types.
CREATE TABLE IF NOT EXISTS axoadmin.audit_logs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  actor_name text NOT NULL,
  actor_email text,
  action text NOT NULL,
  resource_type text NOT NULL,
  resource_id text,
  details jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS audit_logs_created_at_idx
  ON axoadmin.audit_logs (created_at DESC);
