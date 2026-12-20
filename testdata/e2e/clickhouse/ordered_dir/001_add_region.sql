-- Multi-file ordered migration directory: step 1 (valid add column).
ALTER TABLE analytics.events
    ADD COLUMN region LowCardinality(String) COMMENT 'region';
