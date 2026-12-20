-- Live metadata intentional case-sensitivity error fixture against seeded ClickHouse system.* tables:
--   database: analytics (not Analytics)
--   tables:   analytics.events, analytics.Events (not EVENTS)
--   columns:  analytics.Events.(EventID, TenantName) (not eventid, tenantname)
--   cluster:  prod_cluster (not Prod_Cluster)

ALTER TABLE analytics.Events DROP COLUMN eventid;

ALTER TABLE analytics.Events MODIFY COLUMN tenantname LowCardinality(String);

ALTER TABLE analytics.EVENTS ADD COLUMN extra String COMMENT 'extra';

ALTER TABLE Analytics.events ADD COLUMN extra String COMMENT 'extra';

CREATE TABLE analytics.new_events ON CLUSTER Prod_Cluster (
    event_id UInt64 COMMENT 'id'
) ENGINE = MergeTree()
ORDER BY event_id
COMMENT 'wrong cluster case';

CREATE TABLE analytics.events_dist_case (
    event_id UInt64 COMMENT 'id'
) ENGINE = Distributed(prod_cluster, analytics, EVENTS, rand())
COMMENT 'wrong distributed local table case';
