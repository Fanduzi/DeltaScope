SELECT e.id, u.name
FROM analytics.events AS e
INNER JOIN analytics.users AS u ON e.user_id = u.id;
