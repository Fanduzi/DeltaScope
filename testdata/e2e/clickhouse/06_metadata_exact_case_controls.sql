-- Exact case-sensitivity control on analytics.Events (live columns: EventID, TenantName):
-- 1. Adding exact-case EventID MUST be blocked as duplicate.
-- 2. Adding differently-cased eventid MUST NOT trigger duplicate-column blocker.

ALTER TABLE analytics.Events ADD COLUMN EventID UInt64 COMMENT 'duplicate exact case';

ALTER TABLE analytics.Events ADD COLUMN eventid UInt64 COMMENT 'distinct case column';
