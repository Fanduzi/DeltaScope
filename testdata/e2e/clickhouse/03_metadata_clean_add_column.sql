-- Live metadata clean ALTER TABLE ADD COLUMN on seeded analytics.events.
ALTER TABLE analytics.events
    ADD COLUMN source LowCardinality(String) COMMENT 'event source';
