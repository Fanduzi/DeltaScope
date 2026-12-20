-- Live system.parts active part count check against seeded analytics.events (2 active monthly partitions).

ALTER TABLE analytics.events
    ADD COLUMN region LowCardinality(String) COMMENT 'region';
