# Round 2 direct catalog evidence boundaries

These historical probes were recorded in `fbaaa1f7d402c5140ddf94d011f1acb4168d3a4f`. Their observations apply to the engine versions named below. The [Round 2 archive](../plans/2026-11-23-rule-backlog-round-2.md#historical-archive) records the separate candidate verification runs.

## Decision

Record the existing MySQL functional key-part scope and the PostgreSQL ACL counterexamples without changing any default policy. A physical catalog row describes a direct fact, not an execution result.

<a name="mysql-functional-key-parts"></a>
## MySQL functional key parts

On MySQL 8.0.46 and 8.4.10, both native catalog probes returned:

```text
SEQ_IN_INDEX  COLUMN_NAME  SUB_PART  EXPRESSION
1             NULL         NULL      lower(`c`)
2             id           NULL      NULL
```

```sql
SELECT VERSION();
CREATE DATABASE ds_r2_expr;
CREATE TABLE ds_r2_expr.t(c varchar(30), id integer NOT NULL PRIMARY KEY) ENGINE=InnoDB;
CREATE INDEX i ON ds_r2_expr.t ((LOWER(c)), id);
SELECT SEQ_IN_INDEX, COLUMN_NAME, SUB_PART, EXPRESSION
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA='ds_r2_expr' AND TABLE_NAME='t' AND INDEX_NAME='i'
ORDER BY SEQ_IN_INDEX;
```

The MySQL 5.7.44 native T10 case reports `1064`; the MySQL 8.0.46 and 8.4.10 T10 controls create the functional index and reject a known missing expression column with `1054`. The successful T10 case proves the index was created; the separate probe above proves the exact catalog fields. The parser and provider already retain typed key parts, and `ddl.index.advanced.compatibility.require` checks the version and known missing references. Function legality beyond those checks, expression equivalence and evaluation are still outside the proof. Revisit only with a version-bound expression model and separate native controls.

- [T10 exact cases](../../testdata/ddl-golden/T10.json)
- [MySQL 8.0 STATISTICS](https://dev.mysql.com/doc/refman/8.0/en/information-schema-statistics-table.html)

<a name="postgresql-direct-grants"></a>
## PostgreSQL direct grants

PostgreSQL 17.7 / `server_version_num=170007`:

```sql
CREATE ROLE ds_delegate;
CREATE ROLE ds_second;
CREATE ROLE ds_reader;
CREATE SCHEMA ds_r2_acl;
CREATE TABLE ds_r2_acl.t(a int, b int);
GRANT USAGE ON SCHEMA ds_r2_acl TO ds_delegate, ds_second, ds_reader;
GRANT SELECT ON ds_r2_acl.t TO ds_delegate WITH GRANT OPTION;
SELECT c.relname, a.attname, a.attacl IS NULL,
       pg_catalog.has_column_privilege('ds_delegate', c.oid, a.attnum, 'SELECT WITH GRANT OPTION')
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid
WHERE c.oid='ds_r2_acl.t'::regclass AND a.attname='a';
SET ROLE ds_delegate;
GRANT SELECT(a) ON ds_r2_acl.t TO ds_reader;
RESET ROLE;
GRANT SELECT(a) ON ds_r2_acl.t TO ds_second WITH GRANT OPTION;
SET ROLE ds_second;
GRANT SELECT(a) ON ds_r2_acl.t TO ds_reader;
RESET ROLE;
SELECT pg_catalog.pg_get_userbyid(x.grantor), x.privilege_type, x.is_grantable
FROM pg_catalog.pg_attribute a CROSS JOIN LATERAL pg_catalog.aclexplode(a.attacl) x
WHERE a.attrelid='ds_r2_acl.t'::regclass AND a.attname='a' AND x.grantee='ds_reader'::regrole ORDER BY 1;
SET ROLE ds_delegate;
REVOKE SELECT(a) ON ds_r2_acl.t FROM ds_reader;
RESET ROLE;
SELECT pg_catalog.pg_get_userbyid(x.grantor), x.privilege_type, x.is_grantable
FROM pg_catalog.pg_attribute a CROSS JOIN LATERAL pg_catalog.aclexplode(a.attacl) x
WHERE a.attrelid='ds_r2_acl.t'::regclass AND a.attname='a' AND x.grantee='ds_reader'::regrole ORDER BY 1;
SELECT pg_catalog.has_column_privilege('ds_reader', 'ds_r2_acl.t', 'a', 'SELECT');
```

Observed: before the grants `t|a|t|t` (NULL direct column ACL but valid
grant option via the relation). Before revoke: `ds_delegate|SELECT|f`
and `ds_second|SELECT|f`; after revoke only `ds_second|SELECT|f`, and
effective column SELECT stays true. Existing F19 identity/column checks
stay intact; do not use direct ACL absence as a negative effective
privilege, infer execution actor from the audit connection, or infer a
cascade closure. Revisit with exact actor and role inheritance/`SET ROLE`
evidence plus full grant-option edge provenance. `aclexplode` exposes
explicit ACL tuples, not a proof of execution authorization.

- [PostgreSQL 17 REVOKE](https://www.postgresql.org/docs/17/sql-revoke.html)
- [Existing privilege declaration decision](2026-11-21-postgresql-object-privilege-declarations.md)
