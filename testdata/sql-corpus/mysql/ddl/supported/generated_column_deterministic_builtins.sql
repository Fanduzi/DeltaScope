CREATE TABLE alerts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',
  status VARCHAR(16) NOT NULL DEFAULT 'firing' COMMENT 'status',
  suppression_kind VARCHAR(32) NOT NULL DEFAULT '' COMMENT 'suppression kind',
  suppressed_by_id BIGINT UNSIGNED NULL DEFAULT NULL COMMENT 'suppressed by id',
  fingerprint_sha256 BINARY(32) NOT NULL COMMENT 'fingerprint',
  active_key VARBINARY(32) AS (IF(status <> 'resolved', fingerprint_sha256, NULL)) STORED COMMENT 'active partial unique key',
  suppressed_key VARBINARY(41) AS (
    IF(
      status = 'suppressed' AND suppressed_by_id IS NOT NULL,
      CONCAT(
        IF(suppression_kind = 'maintenance_window', UNHEX('02'), UNHEX('01')),
        fingerprint_sha256,
        UNHEX(LPAD(HEX(suppressed_by_id), 16, '0'))
      ),
      NULL
    )
  ) STORED COMMENT 'suppressed partial unique key',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT 'created',
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT 'updated',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='alerts';
