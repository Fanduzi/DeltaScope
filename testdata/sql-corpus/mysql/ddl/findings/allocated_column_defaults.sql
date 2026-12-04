CREATE TABLE orders (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'identifier',
  quantity INT DEFAULT NULL COMMENT 'quantity',
  doubled INT GENERATED ALWAYS AS (quantity * 2) STORED COMMENT 'double quantity',
  tripled INT GENERATED ALWAYS AS (quantity * 3) VIRTUAL COMMENT 'triple quantity'
) COMMENT='orders' ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
