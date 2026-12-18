DELETE FROM events WHERE event_id = 42;
INSERT INTO events (event_id, tenant) VALUES (1, 'acme');
SELECT event_id, tenant FROM events WHERE tenant = 'acme';
