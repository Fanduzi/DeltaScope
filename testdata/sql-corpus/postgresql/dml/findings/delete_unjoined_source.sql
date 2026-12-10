DELETE FROM accounts a USING flags f, tenants t WHERE a.id = f.account_id AND t.enabled;
