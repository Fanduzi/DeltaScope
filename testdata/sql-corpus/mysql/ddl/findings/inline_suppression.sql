-- deltascope:ignore ddl.table.comment.require reason="legacy migration table"
CREATE TABLE legacy_events (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',
  email VARCHAR(64) NOT NULL DEFAULT '' COMMENT 'email',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT 'created',
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT 'updated',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- deltascope:ignore ddl.table.drop.forbid reason="default policy refuses blocker suppression"
DROP TABLE legacy_tmp;
