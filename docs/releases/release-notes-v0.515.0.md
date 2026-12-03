# DeltaScope v0.515.0 Release Notes

Release date: 2026-12-03

## Summary

v0.515.0 expands PostgreSQL 17 DDL audit coverage with version and catalog evidence. It also improves MySQL stored-object auditing and foreign-key protection for standalone index drops.

## PostgreSQL 17

- Table and partition checks cover bounded `CREATE TABLE` and `ALTER TABLE` declarations, including occupied DEFAULT partition slots, RANGE partition key coverage, column defaults and identity, constraints, and partition-root storage option refusals.
- Index checks cover qualified operator-class membership, supported input-type and parameter prerequisites, and selected B-tree null-test shapes in `ATTACH PARTITION`. General expression equivalence and unverified index clauses retain their evidence gaps.
- `DROP TABLE`, `DROP VIEW`, and `TRUNCATE` use exact targets and selected catalog dependencies. The explicit-target row limit applies per table. `TRUNCATE ... CASCADE` can warn when proven foreign-key dependencies extend the operation's scope.
- Added bounded checks for views and materialized views, schemas and collations, types and operators, policies, sequences, foreign objects, text search, logical replication declarations, object privileges, and explicit language handlers.

## MySQL and TiDB

- MySQL routine, trigger, and event audits check qualified targets and declaration facts. Tighter event-body and routine-parameter fixtures cover the supported version anchors.
- MySQL and TiDB audits detect repeated columns in supported `ALTER TABLE ... ADD` declarations and check whether a standalone `DROP INDEX` removes the only eligible index for a known foreign key. Metadata-aware MySQL audits can read the inbound foreign-key directory. A separate check covers the verified MySQL `INSTANT` add-column prerequisites.

## Compatibility and verification

New and extended default rules can change verdicts and fail-threshold results for matching statements. Check the configured rule levels before applying an existing migration policy to the new version. Catalog-backed decisions require their documented version, object identity, and freshness facts. DeltaScope performs static analysis. Execution, effective privileges, and broader expression semantics require separate evidence.

The mainline ledger records decisions and exact version bindings for 19 rule families, 63 inventory rows, and 379 version cells. The recorded full Golden run at `6ed821d1` passed 50 tasks, 5,275 cases, and 126,580 assertions. Those totals belong to that implementation commit. [Rule backlog ledger](../plans/2026-11-17-rule-backlog-ledger.md) · [Partition-root delivery and verification](../decisions/2026-11-18-postgresql-table-reloptions.md#partition-root-delivery-record)
