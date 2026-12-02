ALTER TABLE ONLY app.root SET (fillfactor=5);
ALTER TABLE app.root SET (autovacuum_enabled=false);
ALTER TABLE app.root RESET (fillfactor=80);
ALTER TABLE app.root RESET (autovacuum_enabled);
