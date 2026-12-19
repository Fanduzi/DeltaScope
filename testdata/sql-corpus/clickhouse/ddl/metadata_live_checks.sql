RENAME TABLE events TO archived_events, missing_events TO new_events;
CREATE TABLE events (id UInt64 CODEC(Delta, ZSTD) COMMENT 'id') ENGINE = MergeTree() ORDER BY id COMMENT 'events';
ALTER TABLE events DROP COLUMN MissingCol;
ALTER TABLE events ADD COLUMN event_id UInt64 CODEC(Delta, ZSTD) COMMENT 'dup';
CREATE TABLE events_dist ON CLUSTER prod_cluster AS events ENGINE = Distributed('unknown_cluster', 'analytics', 'missing_local', rand()) COMMENT 'dist';
OPTIMIZE TABLE events PARTITION '202501';
