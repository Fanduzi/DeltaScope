-- Live metadata cluster and Distributed local table positive checks.

CREATE TABLE analytics.new_events ON CLUSTER prod_cluster (
    event_id UInt64 COMMENT 'id'
) ENGINE = MergeTree()
ORDER BY event_id
COMMENT 'known cluster';

CREATE TABLE analytics.events_dist_ok (
    event_id UInt64 COMMENT 'id'
) ENGINE = Distributed(prod_cluster, analytics, events, rand())
COMMENT 'valid distributed table';
