ALTER TABLE missing_events ADD COLUMN extra String COMMENT 'extra';
CREATE TABLE events (id UInt64 CODEC(Delta, ZSTD) COMMENT 'id') ENGINE = MergeTree() ORDER BY id COMMENT 'events';
ALTER TABLE events DROP COLUMN MissingCol;
ALTER TABLE events ADD COLUMN event_id UInt64 CODEC(Delta, ZSTD) COMMENT 'dup';
CREATE TABLE events_on_bad_cluster ON CLUSTER unknown_cluster (id UInt64 CODEC(Delta, ZSTD) COMMENT 'id') ENGINE = MergeTree() ORDER BY id COMMENT 'events';
CREATE TABLE events_dist AS events ENGINE = Distributed('prod_cluster', 'analytics', 'missing_local', rand()) COMMENT 'dist';
OPTIMIZE TABLE events PARTITION '202501';
