-- Live metadata cluster and Distributed local table negative checks (truly absent, no case_mismatch).

CREATE TABLE analytics.events_dist_bad ON CLUSTER ghost_cluster (
    event_id UInt64 COMMENT 'id'
) ENGINE = Distributed(ghost_cluster, analytics, missing_local, rand())
COMMENT 'unknown cluster and missing local table';
