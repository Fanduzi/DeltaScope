-- Offline risky ClickHouse migration fixture covering core DDL/DML governance rules
-- and external table function credential redaction.

CREATE TABLE analytics.bad_order (
    id Nullable(UInt64) COMMENT 'nullable sorting key'
) ENGINE = MergeTree()
ORDER BY id
COMMENT 'bad order key';

CREATE TABLE analytics.bad_pk (
    tenant String COMMENT 'tenant',
    ts DateTime COMMENT 'ts'
) ENGINE = MergeTree()
PRIMARY KEY (ts)
ORDER BY (tenant, ts)
COMMENT 'bad primary key prefix';

CREATE TABLE analytics.bad_nest (
    id UInt64 COMMENT 'id',
    s Nullable(LowCardinality(String)) COMMENT 'invalid nesting'
) ENGINE = MergeTree()
ORDER BY id
COMMENT 'invalid nullable lowcardinality';

CREATE MATERIALIZED VIEW analytics.mv_bad
ENGINE = MergeTree()
ORDER BY id
POPULATE
AS SELECT * FROM analytics.events;

ALTER TABLE analytics.events DELETE WHERE tenant = 'acme';

OPTIMIZE TABLE analytics.events FINAL;

DROP TABLE analytics.events SYNC;

SELECT id FROM s3('https://bucket.s3.amazonaws.com/events.parquet', 'AKIA_TEST_KEY', 'ch-e2e-secret-token-987');
