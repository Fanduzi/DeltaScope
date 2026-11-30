# PostgreSQL 17 CREATE TABLE PARTITION OF DEFAULT

## Decision

Check bare persistent DEFAULT declarations whose destination and single parent are both schema-qualified. Use the dedicated `create_default_partition` operation so ordinary CREATE TABLE policies do not interpret inherited columns, constraints or indexes as an empty explicit definition. A single PostgreSQL 17 catalog read binds both authored identities, the destination guard, the parent relation kind and strategy, and whether `pg_partitioned_table.partdefid` is free or identifies an attached child. Only an observed live inheritance edge confirms an occupied slot. The operation value is new for this formerly unsupported shape; catalog state, relation IDs and the prior default's name are private.

## Evidence and boundaries

PostgreSQL 17.7 accepts DEFAULT for RANGE and LIST parents. It rejects a second DEFAULT (`42P17`), a HASH parent (`42P16`), an ordinary persistent parent (`42P17`), and an absent parent (`42P01`). An occupied destination with `IF NOT EXISTS` skips the parent check (`42P07` notice). A free slot is not proof of the inherited definition; it leaves an evidence gap. Unknown or stale observations and other parent kinds remain gaps. Non-DEFAULT bounds, child options or subpartitioning, temporary/unqualified targets, wider bound comparison, execution privileges, and locking are not inferred. Revisit those only with the exact inherited members, normalized bounds or execution facts they require.

- [T36 controls](../../testdata/ddl-golden/T36.json)
- [PostgreSQL 17 CREATE TABLE](https://www.postgresql.org/docs/17/sql-createtable.html)
- [PostgreSQL 17 pg_partitioned_table](https://www.postgresql.org/docs/17/catalog-pg-partitioned-table.html)
