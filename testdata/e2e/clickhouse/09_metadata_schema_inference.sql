-- Unqualified table unique to archive database (archive.audit_log) for live schema inference.

ALTER TABLE audit_log
    ADD COLUMN tag LowCardinality(String) COMMENT 'audit tag';
