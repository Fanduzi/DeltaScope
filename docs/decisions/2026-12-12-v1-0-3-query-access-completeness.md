# Preserve Query Access dependencies across nested queries

Date: 2026-12-12 · Status: Accepted · Milestone: v1.0.3 · [Issue #170](https://github.com/Fanduzi/DeltaScope/issues/170)

A nested SELECT can read a table or acquire a lock even when its enclosing expression returns a constant. Following the [foundation](2026-07-11-query-access-analysis-foundation.md) and [admission decision](2026-12-11-v1-0-2-query-access-admission.md), both modes require every physical table. Strict mode requires every referenced physical column. `projection_only` uses final output sources and fails closed when their lineage is incomplete. Literal outputs may have no sources.

- MySQL and TiDB propagate nested dependencies and effects through expression clauses and plain `EXPLAIN`. Locks and user-variable assignments yield `not_read_only`, `rejected`, and `write_operation`. Variable reads retain their prior classification.
- MySQL and TiDB bind `USING` keys with `join` usage on each side that identifies one physical source, including resolved CTE and derived columns. An ambiguous side leaves an unresolved requirement. PostgreSQL retains [the unsupported traversal boundary](2026-07-12-query-access-pure-read-admissibility.md) for `USING` because its implicit comparison has no effect proof. The unresolved `join_using` requirement blocks admission in both modes.
- PostgreSQL visits both join operands, `ON`, `VALUES`, and nested predicates. Subquery tests use the enclosing scope. Local aliases shadow inherited ranges. Unknown qualifiers and positional aliases on base tables stay unresolved. Structured lineage preserves quoted dots until the v1 display keys are formatted.
- PostgreSQL merges set branches and `VALUES` rows by position and follows one-column scalar outputs. Wildcards and unsupported expressions cannot establish positional lineage. Filter and join dependencies remain separate from final output sources.

The [public contract](../reference/query-access-analysis.md) keeps its existing fields. General expression lineage, ordinal lookup for base aliases, and new effect proofs remain outside this decision.

## Verification

[MySQL and TiDB parser tests](../../internal/infrastructure/parser/tidb/query_access_dependency_completeness_test.go) and [PostgreSQL parser tests](../../internal/infrastructure/parser/postgresql/query_access_dependency_completeness_postgresql_tag_test.go) check scoped dependencies and effects. The [MySQL-family](../../pkg/deltascope/query_access_test.go) and [PostgreSQL](../../pkg/deltascope/query_access_postgresql_tag_test.go) SDK suites check admission and both modes. The [UNION fixture](../../testdata/query-access/postgresql/select_union.expected.yaml) records both sources while retaining the unqualified-relation barrier.
