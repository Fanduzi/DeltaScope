# Bind Query Access requirements before admission

Date: 2026-12-11 · Status: Accepted · Milestone: v1.0.2 · [Issue #167](https://github.com/Fanduzi/DeltaScope/issues/167)

A query wrapper or alias is not evidence that the underlying query has no effects or physical dependencies. These corrections preserve the [proof orchestration contract](2026-08-16-query-access-proof-orchestration.md): write behavior and incomplete physical requirements are promotion barriers.

- **MySQL/TiDB EXPLAIN:** plain `EXPLAIN` inherits the classification and access facts of the statement being explained, including effect candidates. Reject `ANALYZE` even around a SELECT: the engine can execute the query. Do not admit a write, a digest without an inner statement, or a connection plan as a proven read. A format change is not an execution guarantee.
- **Nested PostgreSQL queries:** inspect the parse tree for locking clauses, `INTO`, and data-modifying CTEs regardless of their depth. Inspect stars in every branch, independently of the caller's default schema. Only a wildcard with an explicit physical table binding in its own SELECT can be expanded from table metadata. A default schema cannot supply that binding. Expansion alone neither proves effects nor establishes positional lineage for `projection_only`.
- **Lineage:** bind a projected column in its own SELECT, before pooling batch facts. Follow known CTE and derived-column lineage and retain physical schema, table, and column names. A fully qualified source must not be rebound through another statement's alias. If metadata resolution sees conflicting aliases without a physical binding, report ambiguity rather than picking the last table.
- **Identity:** PostgreSQL already folds unquoted identifiers. Preserve its parsed spelling instead of folding quoted identifiers a second time. Use distinct components for internal relation deduplication and metadata cache keys: `public."a.b"` and `"public.a".b` are different tuples.

## Compatibility and verification

No new public fields or SQL execution. The v1 dotted requirement strings do not gain an escaping syntax: callers needing identifier boundaries should use structured relation and column references. This does not introduce general expression lineage, search-path inference, or new Effect Proof.

[Parser regressions](../../internal/infrastructure/parser/postgresql/query_access_postgresql_tag_test.go) check CTEs, ranges, joins, scalar subqueries, set branches, and EXPLAIN. [Resolver regressions](../../internal/application/queryaccess/resolve_test.go) distinguish cache tuples and reject ambiguous aliases. The [MySQL-family](../../pkg/deltascope/query_access_test.go) and [PostgreSQL](../../pkg/deltascope/query_access_postgresql_tag_test.go) SDK tests check admission and physical requirements; [offline fixtures](../../testdata/query-access/postgresql/) pin reported wildcard and lineage facts.
