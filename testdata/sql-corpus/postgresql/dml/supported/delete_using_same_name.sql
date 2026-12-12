DELETE FROM dst.orders USING src.orders WHERE dst.orders.id = src.orders.id;
