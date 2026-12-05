UPDATE a
SET x = b.x
FROM b CROSS JOIN c
WHERE a.id = b.id;
