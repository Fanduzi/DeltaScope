UPDATE audit_log l JOIN users u ON l.uid = u.id
SET l.reviewed = 1, last_seen = 1 WHERE u.id = 1;
