CREATE TABLE analytics.events (
    event_id UInt64 CODEC(Delta, ZSTD(3)) COMMENT 'event id',
    tenant LowCardinality(String) COMMENT 'tenant slug',
    created_at DateTime CODEC(DoubleDelta, ZSTD(3)) COMMENT 'event timestamp'
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(created_at)
PRIMARY KEY (tenant, created_at)
ORDER BY (`tenant`, created_at, event_id)
COMMENT 'application analytics events';
