CREATE DATABASE IF NOT EXISTS analytics ENGINE = Atomic;
CREATE DATABASE IF NOT EXISTS archive ENGINE = Atomic;

CREATE TABLE IF NOT EXISTS analytics.events (
    event_id UInt64 CODEC(Delta, ZSTD(3)) COMMENT 'event id',
    tenant LowCardinality(String) COMMENT 'tenant',
    created_at DateTime COMMENT 'created time',
    payload String COMMENT 'event payload'
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(created_at)
ORDER BY (tenant, created_at, event_id)
COMMENT 'Analytics events table';

INSERT INTO analytics.events (event_id, tenant, created_at, payload)
VALUES (1, 'acme', '2026-01-01 00:00:00', 'first'),
       (2, 'acme', '2026-01-02 00:00:00', 'second');

INSERT INTO analytics.events (event_id, tenant, created_at, payload)
VALUES (3, 'globex', '2026-02-01 00:00:00', 'third');

CREATE TABLE IF NOT EXISTS archive.audit_log (
    log_id UInt64 COMMENT 'log id',
    created_at DateTime COMMENT 'created time'
) ENGINE = MergeTree()
ORDER BY (created_at, log_id)
COMMENT 'Archive audit log';

-- Seeded last so healthcheck knows init.sql completed.
CREATE TABLE IF NOT EXISTS analytics.Events (
    EventID UInt64 COMMENT 'case-sensitive event id',
    TenantName LowCardinality(String) COMMENT 'case-sensitive tenant'
) ENGINE = MergeTree()
ORDER BY (TenantName, EventID)
COMMENT 'Case-sensitive events table';
