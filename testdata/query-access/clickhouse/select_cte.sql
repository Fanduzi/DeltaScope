WITH recent AS (SELECT id, tenant FROM analytics.events)
SELECT id FROM recent;
