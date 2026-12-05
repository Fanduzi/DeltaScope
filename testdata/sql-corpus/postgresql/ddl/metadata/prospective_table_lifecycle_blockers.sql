CREATE TABLE existing_table_ctrl (id BIGINT);
DROP TABLE dropped_orders;
ALTER TABLE dropped_orders ADD COLUMN x INT;
INSERT INTO dropped_orders VALUES (1);
