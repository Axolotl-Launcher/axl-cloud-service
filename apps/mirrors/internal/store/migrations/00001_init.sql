-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
CREATE SCHEMA IF NOT EXISTS mirrors;

CREATE TABLE IF NOT EXISTS mirrors.mirrors (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    public_base_url TEXT NOT NULL,
    regions JSONB NOT NULL DEFAULT '[]'::jsonb,
    asns JSONB NOT NULL DEFAULT '[]'::jsonb,
    isps JSONB NOT NULL DEFAULT '[]'::jsonb,
    weight INTEGER NOT NULL DEFAULT 100,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    token_hash TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'managed' CHECK (kind IN ('managed', 'static')),
    last_seen_at TIMESTAMPTZ,
    agent_version TEXT,
    capacity_bytes BIGINT,
    used_bytes BIGINT,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1
);

CREATE UNIQUE INDEX IF NOT EXISTS mirrors_token_hash_idx
    ON mirrors.mirrors (token_hash);

CREATE TABLE IF NOT EXISTS mirrors.mirror_artifacts (
    mirror_id TEXT NOT NULL REFERENCES mirrors.mirrors (id) ON DELETE CASCADE,
    artifact_id TEXT NOT NULL,
    version TEXT NOT NULL,
    filename TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('available', 'pending', 'failed', 'purged')),
    reported_at TIMESTAMPTZ NOT NULL,
    purge_requested_at TIMESTAMPTZ,
    purged_at TIMESTAMPTZ,
    PRIMARY KEY (mirror_id, artifact_id)
);

CREATE INDEX IF NOT EXISTS mirror_artifacts_artifact_idx
    ON mirrors.mirror_artifacts (artifact_id);

CREATE INDEX IF NOT EXISTS mirror_artifacts_available_idx
    ON mirrors.mirror_artifacts (artifact_id)
    WHERE state = 'available' AND purge_requested_at IS NULL AND purged_at IS NULL;

CREATE TABLE IF NOT EXISTS mirrors.mirror_audit (
    id BIGSERIAL PRIMARY KEY,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    mirror_id TEXT NOT NULL,
    before JSONB,
    after JSONB,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS mirror_audit_mirror_idx
    ON mirrors.mirror_audit (mirror_id, id DESC);

-- +goose Down
DROP SCHEMA IF EXISTS mirrors CASCADE;
