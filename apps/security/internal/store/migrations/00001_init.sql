-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
CREATE SCHEMA IF NOT EXISTS security;

CREATE TABLE IF NOT EXISTS security.advisories (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    summary TEXT NOT NULL,
    severity TEXT NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    impact TEXT NOT NULL,
    remediation TEXT NOT NULL,
    reference_urls JSONB NOT NULL DEFAULT '[]'::jsonb,
    status TEXT NOT NULL CHECK (status IN ('active', 'revised', 'revoked')),
    published_at TIMESTAMPTZ NOT NULL,
    revised_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision >= 1),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS security.rules (
    id TEXT PRIMARY KEY,
    advisory_id TEXT NOT NULL REFERENCES security.advisories (id) ON DELETE CASCADE,
    action TEXT NOT NULL CHECK (action IN ('warn', 'block_install', 'block_launch')),
    "match" JSONB NOT NULL,
    remediation JSONB NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'revoked')),
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision >= 1),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS rules_advisory_id_idx ON security.rules (advisory_id);
CREATE INDEX IF NOT EXISTS rules_status_idx ON security.rules (status);

CREATE TABLE IF NOT EXISTS security.audit_logs (
    id BIGSERIAL PRIMARY KEY,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    before JSONB,
    after JSONB,
    request_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS audit_logs_entity_idx ON security.audit_logs (entity_type, entity_id);

CREATE TABLE IF NOT EXISTS security.feed_meta (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    rules_revision BIGINT NOT NULL DEFAULT 0 CHECK (rules_revision >= 0),
    updated_at TIMESTAMPTZ NOT NULL
);

INSERT INTO security.feed_meta (id, rules_revision, updated_at)
VALUES (1, 0, NOW())
ON CONFLICT (id) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS security.audit_logs;
DROP TABLE IF EXISTS security.rules;
DROP TABLE IF EXISTS security.advisories;
DROP TABLE IF EXISTS security.feed_meta;
DROP SCHEMA IF EXISTS security CASCADE;
