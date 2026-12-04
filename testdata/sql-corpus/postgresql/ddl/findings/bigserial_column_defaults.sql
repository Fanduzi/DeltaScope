CREATE TABLE orders (
  id bigserial PRIMARY KEY,
  quantity integer DEFAULT NULL,
  doubled integer GENERATED ALWAYS AS (quantity * 2) STORED
);
