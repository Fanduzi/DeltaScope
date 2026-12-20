-- Multi-file ordered migration directory: step 2 (wrong-case column drop on analytics.Events).
ALTER TABLE analytics.Events
    DROP COLUMN eventid;
