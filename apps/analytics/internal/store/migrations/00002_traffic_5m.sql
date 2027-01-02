-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
-- The empty hash counts requests without identifying an egress IP.
CREATE TABLE analytics.traffic_5m (
    bucket_start TIMESTAMPTZ NOT NULL,
    ip_hash TEXT NOT NULL,
    requests BIGINT NOT NULL CHECK (requests > 0),
    PRIMARY KEY (bucket_start, ip_hash)
);

-- Seed existing intervals, including the open one, from retained events.
INSERT INTO analytics.traffic_5m (bucket_start, ip_hash, requests)
SELECT date_bin('5 minutes', occurred_at, TIMESTAMPTZ 'epoch'),
       COALESCE(ip_hash_daily, ''), COUNT(*)
FROM analytics.events
WHERE occurred_at >= date_bin('5 minutes', now(), TIMESTAMPTZ 'epoch') - INTERVAL '336 hours'
GROUP BY 1, 2;

-- +goose Down
DROP TABLE analytics.traffic_5m;
