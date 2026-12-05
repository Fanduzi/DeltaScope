DROP TABLE existing_table;
CREATE TABLE existing_table (id BIGINT);
CREATE TABLE new_orders (id BIGINT);
ALTER TABLE new_orders ADD COLUMN note TEXT;
INSERT INTO new_orders VALUES (1, 'ok');
CREATE TABLE safe_tbl (id INT);
CREATE TABLE IF NOT EXISTS safe_tbl (id INT);
