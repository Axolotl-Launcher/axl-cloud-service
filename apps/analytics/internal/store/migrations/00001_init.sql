-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
CREATE SCHEMA IF NOT EXISTS analytics;

CREATE TABLE IF NOT EXISTS analytics.events (
    id BIGSERIAL PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL,
    service TEXT NOT NULL DEFAULT '',
    route_class TEXT NOT NULL,
    outcome TEXT NOT NULL,
    status INTEGER,
    latency_ms DOUBLE PRECISION,
    bytes BIGINT NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    source TEXT NOT NULL DEFAULT '',
    launcher_version TEXT NOT NULL DEFAULT '',
    channel TEXT NOT NULL DEFAULT '',
    platform TEXT NOT NULL DEFAULT '',
    arch TEXT NOT NULL DEFAULT '',
    package_kind TEXT NOT NULL DEFAULT '',
    priority BOOLEAN NOT NULL DEFAULT FALSE,
    user_agent TEXT NOT NULL DEFAULT '',
    client_ip TEXT NOT NULL DEFAULT '',
    user_agent_class TEXT NOT NULL DEFAULT '',
    ip_hash_daily TEXT,
    install_id_hash TEXT,
    inconsistent BOOLEAN NOT NULL DEFAULT FALSE,
    inconsistency_reasons JSONB NOT NULL DEFAULT '[]'::jsonb,
    request_id TEXT NOT NULL DEFAULT '',
    upstream TEXT NOT NULL DEFAULT '',
    error_code TEXT NOT NULL DEFAULT '',
    ingested_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS events_occurred_at_idx
    ON analytics.events (occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS events_route_class_idx
    ON analytics.events (route_class);
CREATE INDEX IF NOT EXISTS events_occurred_at_route_class_idx
    ON analytics.events (occurred_at, route_class);

CREATE TABLE IF NOT EXISTS analytics.daily_rollups (
    day DATE NOT NULL,
    service TEXT NOT NULL,
    route_class TEXT NOT NULL,
    outcome TEXT NOT NULL,
    source TEXT NOT NULL,
    launcher_version TEXT NOT NULL,
    channel TEXT NOT NULL,
    platform TEXT NOT NULL,
    arch TEXT NOT NULL,
    package_kind TEXT NOT NULL,
    user_agent_class TEXT NOT NULL,
    requests BIGINT NOT NULL DEFAULT 0 CHECK (requests >= 0),
    failures BIGINT NOT NULL DEFAULT 0 CHECK (failures >= 0),
    bytes BIGINT NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    inconsistent_requests BIGINT NOT NULL DEFAULT 0 CHECK (inconsistent_requests >= 0),
    latency_sum_ms BIGINT NOT NULL DEFAULT 0,
    latency_count BIGINT NOT NULL DEFAULT 0 CHECK (latency_count >= 0),
    PRIMARY KEY (
        day, service, route_class, outcome, source, launcher_version,
        channel, platform, arch, package_kind, user_agent_class
    )
);

CREATE TABLE IF NOT EXISTS analytics.daily_failure_rollups (
    day DATE NOT NULL,
    route_class TEXT NOT NULL,
    error_code TEXT NOT NULL,
    failures BIGINT NOT NULL DEFAULT 0 CHECK (failures >= 0),
    PRIMARY KEY (day, route_class, error_code)
);

CREATE TABLE IF NOT EXISTS analytics.daily_egress_ips (
    day DATE NOT NULL,
    route_class TEXT NOT NULL,
    ip_hash TEXT NOT NULL,
    PRIMARY KEY (day, route_class, ip_hash)
);

CREATE TABLE IF NOT EXISTS analytics.raw_access_log (
    id BIGSERIAL PRIMARY KEY,
    actor TEXT NOT NULL,
    request_id TEXT NOT NULL,
    query_params JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS raw_access_log_occurred_at_idx
    ON analytics.raw_access_log (occurred_at);

-- +goose Down
DROP SCHEMA IF EXISTS analytics CASCADE;
