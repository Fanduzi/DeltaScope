DELETE FROM events WHERE (1=1);
INSERT INTO events VALUES (1, 'click');
WITH src AS (SELECT * FROM events FINAL) SELECT id FROM src WHERE tenant = 'acme';
SELECT id FROM s3('https://bucket.s3.amazonaws.com/events.parquet');
