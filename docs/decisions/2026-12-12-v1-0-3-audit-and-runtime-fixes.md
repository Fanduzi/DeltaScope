# Preserve mutation evidence and recover from launcher failures

2026-12-12 · Accepted · v1.0.3 · [Issue #169](https://github.com/Fanduzi/DeltaScope/issues/169)

## Decisions and contracts

- The [join check](https://github.com/Fanduzi/DeltaScope/commit/30a69fecc313748aa6d55b847441a95f7c7a3fbf) lost schema information when two PostgreSQL relations shared a name. The [PostgreSQL adapter](../../internal/infrastructure/parser/postgresql/README.md) now matches the alias alone when present. Otherwise it retains schema and catalog qualifiers and accepts a bare name only within one component.
- Explicit PostgreSQL `VALUES` lists supply the row count for `dml.insert.rows.max_count`. `INSERT … SELECT` and `DEFAULT VALUES` keep zero. An outer `INSERT`, `UPDATE` or `DELETE` cannot establish complete coverage for a write inside its `WITH` clause. Even nested `INSERT`, `UPDATE`, `DELETE` or `MERGE` CTEs yield `dml.with_modifying_cte` and incomplete coverage. Read-only CTEs retain ordinary checks.
- For joined MySQL and TiDB updates, an unqualified assignment gives no evidence about its owner. The [adapter](../../internal/infrastructure/parser/tidb/README.md) keeps qualified Mutation Targets in source order for denylist and metadata checks. All-unqualified assignments or any unresolved qualifier still yield no targets.
- The npm launcher observes `tar` errors immediately so a failed spawn rejects through both cleanup handlers. A retry can acquire the cache lock. PostgreSQL metadata and online sessions let Go encode the database path once so pgx selects the requested database over TCP and Unix sockets.

## Deferred scope

Auditing each CTE write separately and inferring column ownership from a catalog remain out of scope. Existing single-target existence checks, rule defaults, cache layout and connection defaults stay unchanged.

## Verification

The [PostgreSQL tests](../../internal/infrastructure/parser/postgresql/extractor_dml_postgresql_tag_test.go), [coverage assertions](../../internal/application/audit/service_unsupported_verdict_floor_postgresql_tag_test.go) and [T54 CLI cases](../../testdata/ddl-golden/T54.json) complement the [join](../../testdata/sql-corpus/postgresql/dml/supported/delete_using_same_name.expected.yaml), [row limit](../../testdata/sql-corpus/postgresql/dml/findings/insert_values_limit.expected.yaml) and [CTE](../../testdata/sql-corpus/postgresql/dml/boundary/modifying_cte.expected.yaml) fixtures. The [mixed update](../../testdata/sql-corpus/mysql/dml/findings/mixed_update_denylist.expected.yaml) also runs through [both dialects](../../internal/application/audit/dml_table_existence_test.go).

[Download](../../packages/deltascope-mcp/test/download.test.js) and [launcher](../../packages/deltascope-mcp/test/launcher.test.js) tests force a missing `tar`. [Metadata](../../internal/infrastructure/metadata/postgresql/open_test.go) and [online](../../internal/application/online/session_test.go) tests parse the generated DSNs with pgx.
