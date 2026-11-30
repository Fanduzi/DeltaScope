# PostgreSQL TRUNCATE CASCADE dependent tables

Status Accepted

## Decision

`ddl.table.truncate.cascade.warn` is enabled by default at warning level on PostgreSQL 17. It applies to `TRUNCATE … CASCADE` when catalog evidence shows that foreign keys extend the scope beyond the selected tables and their included descendants. The finding publishes one metadata field, `dependents`, containing the number of additional relations. This rule has its own policy switch and level.

The count starts from exact, schema-qualified targets and respects their order and `ONLY` flags. A partition root first named with `ONLY` is ineligible. A root already selected through an earlier target can occur again with `ONLY`. The provider follows foreign keys, including unvalidated ones, and walks `pg_constraint.conparentid` to the top constraint when searching for references to a partition. Relations used only to look up references are excluded from the count. A relation reached along several paths counts once.

A verified zero clears this check. For an observed PG17 statement with no proven target refusal, an unavailable count produces `unproven_pg_truncate_cascade_dependents` requiring `target_table.pg_truncate_cascade_dependents`. The application uses its existing fresh prefix for catalog reads. In particular, an earlier foreign key addition can increase the scope and an earlier removal can decrease it. In either case the later statement reports the gap. Dependency names stay private.

## Rationale

On PostgreSQL 17.7, a parent referenced by a child and grandchild refused `TRUNCATE … RESTRICT` with `0A000`. With `CASCADE`, PostgreSQL emitted two notices and cleared all three tables while an unrelated row survived. With the general truncate ban disabled, the audit previously returned `pass / complete` for this statement. A table count lets a reviewer decide whether to list the intended targets explicitly. The general ban and the RESTRICT blocker remain independently configurable.

## Verification

T38 compares the audit with native execution and separately checks that the audit preserves rows and catalog state. Four PostgreSQL 17.7 fixtures cover recursive inheritance, a partition leaf, repeated partition selection and unvalidated references. A fifth fixture with both sides partitioned checks four additional relations when truncating one referenced leaf. The parent partition used for lookup retains its sibling's row. The zero-count leaf control enables the count rule. Two batches add or drop a foreign key before truncating. Both audits report the gap, while native execution clears the child only in the addition case. A policy-disabled control verifies native expansion without a warning. SDK, HTTP and MCP tests exercise the shared rule through their normal audit paths. [Canonical T38 cases](../../testdata/ddl-golden/T38.json)

PostgreSQL's `ExecuteTruncateGuts` repeatedly calls `heap_truncate_find_FKs`. The latter distinguishes constraint ancestry used to discover references from the relations added to the truncate set. [PostgreSQL 17.7 table commands](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/commands/tablecmds.c) · [PostgreSQL 17.7 foreign-key traversal](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/catalog/heap.c)

## Boundaries

The count describes persistent ordinary and partitioned relations. It is independent of how many rows each table contains. Foreign tables need FDW evidence. Session-local objects, permissions, locks, trigger effects and sequence behavior require separate facts. Catalog observations describe the state visible to the audit at read time.
