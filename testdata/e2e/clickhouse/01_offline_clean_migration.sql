-- Offline clean ClickHouse migration fixture.
-- Used to prove DeltaScope only analyzes SQL offline (mode=offline),
-- never opens a database connection, and never creates probe objects or rows.

CREATE TABLE analytics.offline_probe_never_created (
    event_id UInt64 CODEC(Delta, ZSTD(3)) COMMENT 'event id',
    tenant LowCardinality(String) COMMENT 'tenant slug',
    created_at DateTime CODEC(DoubleDelta, ZSTD(3)) COMMENT 'event timestamp'
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(created_at)
PRIMARY KEY (tenant, created_at)
ORDER BY (tenant, created_at, event_id)
COMMENT 'offline audit probe table';

ALTER TABLE analytics.events
    ADD COLUMN offline_col_never_added LowCardinality(String) COMMENT 'offline probe column';

INSERT INTO analytics.events (event_id, tenant, created_at, payload)
VALUES (999, 'offline_never_inserted', '2026-03-01 00:00:00', 'probe');

SELECT event_id, tenant
FROM analytics.events
WHERE tenant = 'acme';
