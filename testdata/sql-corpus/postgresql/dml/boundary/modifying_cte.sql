WITH changed AS (UPDATE app.tasks SET archived = true RETURNING id)
UPDATE app.jobs j SET archived = true FROM changed r WHERE j.id = r.id;
