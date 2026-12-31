-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
CREATE SCHEMA IF NOT EXISTS assets;

CREATE TABLE IF NOT EXISTS assets.blobs (
    version TEXT NOT NULL,
    filename TEXT NOT NULL,
    size_bytes BIGINT NOT NULL CHECK (size_bytes >= 0),
    sha256 TEXT NOT NULL,
    relative_path TEXT NOT NULL,
    content_type TEXT NOT NULL,
    release_tag TEXT,
    release_id BIGINT,
    channels JSONB NOT NULL DEFAULT '[]'::jsonb,
    signature_of TEXT,
    is_signature BOOLEAN NOT NULL DEFAULT FALSE,
    state TEXT NOT NULL DEFAULT 'stored' CHECK (state IN ('stored', 'pruned')),
    revoked BOOLEAN NOT NULL DEFAULT FALSE,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (version, filename)
);

-- +goose Down
DROP TABLE IF EXISTS assets.blobs;
