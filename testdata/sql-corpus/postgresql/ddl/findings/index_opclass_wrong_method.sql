CREATE INDEX probe ON app.t USING gin(v pg_catalog.text_pattern_ops);
