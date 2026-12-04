-- deltascope:ignore ddl.pg.create_index.concurrently.require reason="empty staging table"
CREATE INDEX idx_users_email ON users (email);

-- deltascope:ignore ddl.table.drop.forbid reason="default policy refuses blocker suppression"
DROP TABLE legacy_tmp;
