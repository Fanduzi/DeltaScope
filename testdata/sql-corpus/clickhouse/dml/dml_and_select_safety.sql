DELETE FROM events WHERE true;
INSERT INTO events VALUES (1, 'click');
SELECT * FROM events FINAL WHERE tenant = 'acme';
SELECT id FROM s3('https://bucket.s3.amazonaws.com/events.parquet');
