BEGIN;
SET lock_timeout = '2s';
SET statement_timeout = '5s';
CREATE TABLE app_events (
  id BIGINT PRIMARY KEY,
  payload TEXT NOT NULL DEFAULT ''
);
COMMIT;
