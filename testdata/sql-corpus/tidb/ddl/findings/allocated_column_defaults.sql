CREATE TABLE orders (
  id BIGINT PRIMARY KEY AUTO_RANDOM COMMENT 'identifier',
  quantity INT DEFAULT NULL COMMENT 'quantity',
  doubled INT GENERATED ALWAYS AS (quantity * 2) STORED COMMENT 'double quantity'
) COMMENT='orders';
