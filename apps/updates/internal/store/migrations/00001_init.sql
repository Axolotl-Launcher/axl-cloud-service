-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
CREATE SCHEMA IF NOT EXISTS updates;

CREATE TABLE IF NOT EXISTS updates.channels (
    key TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    allows_prerelease BOOLEAN NOT NULL,
    sort_order INTEGER NOT NULL
);

INSERT INTO updates.channels (key, display_name, allows_prerelease, sort_order)
VALUES
    ('release', 'Release', FALSE, 0),
    ('beta', 'Beta', TRUE, 1),
    ('canary', 'Canary', TRUE, 2)
ON CONFLICT (key) DO NOTHING;

CREATE TABLE IF NOT EXISTS updates.versions (
    version TEXT PRIMARY KEY,
    version_core TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('draft', 'pending', 'published', 'revoked')),
    force_update BOOLEAN NOT NULL DEFAULT FALSE,
    minimum_version TEXT,
    release_tag TEXT,
    release_id BIGINT,
    published_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    revoke_reason TEXT,
    revocation_title TEXT,
    revocation_impact TEXT,
    revocation_remediation TEXT,
    revocation_advisory_url TEXT,
    revision INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS updates.version_channels (
    version TEXT NOT NULL REFERENCES updates.versions (version) ON DELETE CASCADE,
    channel TEXT NOT NULL REFERENCES updates.channels (key),
    PRIMARY KEY (version, channel)
);

CREATE TABLE IF NOT EXISTS updates.artifacts (
    id TEXT PRIMARY KEY,
    version TEXT NOT NULL REFERENCES updates.versions (version) ON DELETE CASCADE,
    position INTEGER NOT NULL DEFAULT 0,
    platform TEXT NOT NULL,
    target_platforms JSONB NOT NULL DEFAULT '[]'::jsonb,
    architecture TEXT NOT NULL,
    kind TEXT NOT NULL,
    variant TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    is_public BOOLEAN NOT NULL DEFAULT TRUE,
    filename TEXT NOT NULL,
    relative_path TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    sha256 TEXT NOT NULL,
    signature TEXT,
    signature_filename TEXT,
    content_type TEXT NOT NULL DEFAULT '',
    roles JSONB NOT NULL DEFAULT '[]'::jsonb,
    install_method TEXT NOT NULL DEFAULT 'in_app_updater',
    instructions_url TEXT,
    upgrade_hint TEXT,
    ready BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (version, filename)
);

CREATE INDEX IF NOT EXISTS artifacts_version_idx ON updates.artifacts (version, position, id);

CREATE TABLE IF NOT EXISTS updates.plans (
    version TEXT NOT NULL REFERENCES updates.versions (version) ON DELETE CASCADE,
    channel TEXT NOT NULL REFERENCES updates.channels (key),
    platform TEXT NOT NULL,
    package_kind TEXT NOT NULL,
    normal_rate_bp INTEGER NOT NULL CHECK (normal_rate_bp BETWEEN 0 AND 10000),
    priority_rate_bp INTEGER NOT NULL CHECK (priority_rate_bp BETWEEN 0 AND 10000),
    paused BOOLEAN NOT NULL DEFAULT FALSE,
    salt TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (version, channel, platform, package_kind),
    CHECK (priority_rate_bp >= normal_rate_bp)
);

CREATE TABLE IF NOT EXISTS updates.min_supported (
    channel TEXT NOT NULL REFERENCES updates.channels (key),
    platform TEXT NOT NULL,
    package_kind TEXT NOT NULL,
    min_version TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (channel, platform, package_kind)
);

CREATE TABLE IF NOT EXISTS updates.audit_logs (
    id BIGSERIAL PRIMARY KEY,
    operator TEXT NOT NULL,
    action TEXT NOT NULL,
    version TEXT NOT NULL DEFAULT '',
    channel TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    request_id TEXT NOT NULL DEFAULT '',
    ip_address TEXT NOT NULL DEFAULT '',
    before JSONB,
    after JSONB,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS audit_logs_created_idx ON updates.audit_logs (created_at DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS updates.audit_logs;
DROP TABLE IF EXISTS updates.min_supported;
DROP TABLE IF EXISTS updates.plans;
DROP TABLE IF EXISTS updates.artifacts;
DROP TABLE IF EXISTS updates.version_channels;
DROP TABLE IF EXISTS updates.versions;
DROP TABLE IF EXISTS updates.channels;
