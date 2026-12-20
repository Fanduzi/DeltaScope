-- Live metadata table lifecycle checks:
-- 1. Creating an already-existing table fails with ddl.ch.table.create.exists.forbid.
-- 2. Altering a truly nonexistent table fails with ddl.ch.table.exists.require (no case_mismatch).

CREATE TABLE analytics.events (
    event_id UInt64 COMMENT 'id'
) ENGINE = MergeTree()
ORDER BY event_id
COMMENT 'duplicate table';

ALTER TABLE analytics.no_such_table
    ADD COLUMN x String COMMENT 'x';
