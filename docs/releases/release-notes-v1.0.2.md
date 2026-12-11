# DeltaScope v1.0.2 Release Notes

Release date: 2026-12-11

This patch corrects which queries DeltaScope can classify as reads, how it estimates DML impact, and what SQL appears in audit reports. It adds no public fields or rules. DeltaScope still analyzes SQL without executing it or granting access.

## Request failures and installation

- Incomplete quoted MySQL/TiDB DDL returns a parser error instead of partial facts. Failed metadata probes close their clients before returning or trying another protocol.
- HTTP audit returns `400` for parser diagnostics and `500 internal_error` for a recovered worker panic. Recovery does not log panic values or request headers. Metrics group unknown paths under `unmatched` and unknown methods under `OTHER`; disabling metrics stops collection. The server bounds header reads, reads, writes, and idle connections at 10, 30, 60, and 120 seconds respectively.
- The interactive installer writes its menu to stderr so only selected binaries are extracted. Its isolated test environment now includes `gzip` ([#165](https://github.com/Fanduzi/DeltaScope/issues/165)).

[#166](https://github.com/Fanduzi/DeltaScope/issues/166) · [Request failure boundaries](../decisions/2026-12-11-v1-0-2-request-failure-boundaries.md)

## Query Access

- On MySQL and TiDB, plain `EXPLAIN` inherits the inner statement’s classification and access requirements. `EXPLAIN ANALYZE` is not admitted as a read, even around a `SELECT`.
- PostgreSQL checks nested queries for locks, `INTO`, and data-modifying CTEs. Expanding a wildcard requires a physical table binding in the same `SELECT`; a default schema alone is not enough. Column lineage follows known aliases to their physical sources without merging distinct quoted identifiers. Ambiguous aliases stay unresolved.

[#167](https://github.com/Fanduzi/DeltaScope/issues/167) · [Query Access admission](../decisions/2026-12-11-v1-0-2-query-access-admission.md)

## DML audits and report privacy

- A full-table mutation retains an impact ratio of 1; table size alone does not establish how many rows match a `WHERE` condition. MySQL/TiDB audits resolve aliased mutation targets, check each join for its own `ON`, and do not invalidate persistent-table statistics when a temporary table shadows it. PostgreSQL checks that each `FROM` or `USING` source connects to the mutation target.
- Reports replace credential-bearing PostgreSQL `CREATE`/`ALTER` statements for subscriptions, servers, and user mappings with a fixed header. A sensitive static statement inside a MySQL stored program redacts the enclosing program. This is not a general-purpose secret detector for dynamic SQL.
- The splitter recognizes MySQL `DELIMITER` directives only at line starts outside literals and comments, without shifting reported source offsets.

[#168](https://github.com/Fanduzi/DeltaScope/issues/168) · [Audit semantics and redaction](../decisions/2026-12-11-v1-0-2-audit-semantics-and-redaction.md)
