-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
ALTER TABLE updates.artifacts
    ADD COLUMN IF NOT EXISTS source_url TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS updates.release_tasks (
    id TEXT PRIMARY KEY,
    version TEXT NOT NULL REFERENCES updates.versions (version) ON DELETE CASCADE,
    plugin TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0,
    required BOOLEAN NOT NULL DEFAULT TRUE,
    state TEXT NOT NULL CHECK (state IN ('pending', 'running', 'succeeded', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    log TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    UNIQUE (version, plugin)
);

CREATE INDEX IF NOT EXISTS release_tasks_version_idx ON updates.release_tasks (version, position, id);
CREATE INDEX IF NOT EXISTS release_tasks_state_idx ON updates.release_tasks (state);

-- +goose Down
DROP TABLE IF EXISTS updates.release_tasks;
ALTER TABLE updates.artifacts DROP COLUMN IF EXISTS source_url;
