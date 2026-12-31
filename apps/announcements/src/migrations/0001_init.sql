-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

CREATE SCHEMA IF NOT EXISTS announcements;

CREATE TABLE IF NOT EXISTS announcements.announcements (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  status text NOT NULL CHECK (status IN ('draft', 'published', 'withdrawn')),
  revision integer NOT NULL DEFAULT 1 CHECK (revision >= 1),
  notify_revision integer NOT NULL DEFAULT 1 CHECK (notify_revision >= 0),
  placements jsonb NOT NULL CHECK (
    jsonb_typeof(placements) = 'array' AND jsonb_array_length(placements) >= 1
  ),
  priority text NOT NULL CHECK (priority IN ('low', 'normal', 'high', 'critical')),
  type text NULL CHECK (type IS NULL OR type IN ('modal', 'notification')),
  default_lang text NOT NULL DEFAULT 'zh-CN',
  targeting jsonb NOT NULL CHECK (jsonb_typeof(targeting) = 'object'),
  starts_at timestamptz NULL,
  ends_at timestamptz NULL,
  published_at timestamptz NULL,
  source text NOT NULL DEFAULT 'native' CHECK (source IN ('native', 'oxynote')),
  source_ref text NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT announcements_window_check CHECK (
    starts_at IS NULL OR ends_at IS NULL OR ends_at > starts_at
  )
);

CREATE UNIQUE INDEX IF NOT EXISTS announcements_source_ref_uidx
  ON announcements.announcements (source_ref)
  WHERE source_ref IS NOT NULL;

CREATE INDEX IF NOT EXISTS announcements_created_at_id_idx
  ON announcements.announcements (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS announcements_status_window_idx
  ON announcements.announcements (status, starts_at, ends_at);

CREATE TABLE IF NOT EXISTS announcements.announcement_translations (
  announcement_id uuid NOT NULL REFERENCES announcements.announcements (id) ON DELETE CASCADE,
  lang text NOT NULL,
  title text NOT NULL,
  summary text NULL,
  content_markdown text NOT NULL,
  action_label text NULL,
  action_url text NULL,
  PRIMARY KEY (announcement_id, lang)
);

CREATE TABLE IF NOT EXISTS announcements.announcement_audit (
  id bigserial PRIMARY KEY,
  announcement_id uuid NULL,
  action text NOT NULL,
  actor text NOT NULL,
  before jsonb NULL,
  after jsonb NULL,
  request_id text NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS announcement_audit_announcement_idx
  ON announcements.announcement_audit (announcement_id, id DESC);
