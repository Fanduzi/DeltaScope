# DeltaScope v1.0.3 Release Notes

Release date: 2026-12-12

This patch corrects which tables a DML statement writes and which tables and columns a nested query reads. It also fixes PostgreSQL database selection and npm launcher retries. DeltaScope still analyzes SQL without executing it or granting access.

## DML audits and runtime fixes

- PostgreSQL join checks use table aliases when present and keep schema qualifiers for unaliased tables with the same name. The `dml.insert.rows.max_count` rule now counts rows in explicit `VALUES` lists. `INSERT ... SELECT` and `DEFAULT VALUES` still report a count of zero.
- When a PostgreSQL `INSERT`, `UPDATE`, or `DELETE` contains a data-modifying CTE, even a nested one, the audit reports `dml.with_modifying_cte` and marks coverage incomplete. It does not audit each CTE write separately.
- In MySQL and TiDB joined updates, an unqualified assignment no longer hides known write targets from denylist and metadata checks. If all assignments are unqualified or any qualifier cannot be resolved, the target list stays empty.
- PostgreSQL metadata connections and online sessions now encode the database name only once over TCP and Unix sockets. If `tar` fails to start, the npm launcher releases its cache lock so you can retry the download.

[#169](https://github.com/Fanduzi/DeltaScope/issues/169) · [Audit and runtime fixes](../decisions/2026-12-12-v1-0-3-audit-and-runtime-fixes.md)

## Query Access

- Both modes require every physical table a query reads, including those in nested expressions. Strict mode also requires all referenced columns. `projection_only` follows final output columns and blocks admission when their sources are unclear.
- MySQL and TiDB reject queries with nested locks or user-variable assignments as `not_read_only`, including under plain `EXPLAIN`. Strict mode checks both sides of `JOIN ... USING` when the keys resolve. PostgreSQL still treats `USING` as unresolved in both modes.
- PostgreSQL follows references in join conditions and nested filters, respects local aliases, and tracks output columns by position across set operations and `VALUES` rows. It also follows single-column scalar subqueries without adding filter-only columns to the output sources.

[#170](https://github.com/Fanduzi/DeltaScope/issues/170) · [Query Access completeness](../decisions/2026-12-12-v1-0-3-query-access-completeness.md)
