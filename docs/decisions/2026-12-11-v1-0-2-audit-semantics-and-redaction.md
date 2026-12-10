# Preserve audit evidence and redact credential-bearing SQL at the report boundary

Date: 2026-12-11 · Status: Accepted · Milestone: v1.0.2 · [Issue #168](https://github.com/Fanduzi/DeltaScope/issues/168)

This completes the milestone alongside [#166: request failure boundaries](2026-12-11-v1-0-2-request-failure-boundaries.md) and [#167: Query Access admission](2026-12-11-v1-0-2-query-access-admission.md).

## Decisions

- Table size is a denominator, not an affected-row estimate. A full-table mutation retains its shape ratio of 1; an unbounded predicate without an estimated row count gains no ratio. Known affected rows can still refine the ratio, capped at 1. No threshold defaults change.
- A MySQL/TiDB Mutation Target is the physical table behind the assignment or DELETE target qualifier. Each actual join needs its own literal `ON`; `USING` and `NATURAL` do not satisfy this policy. PostgreSQL accepts conditioned explicit joins and requires comparison conjuncts connecting each `FROM`/`USING` component to the target, transitively if necessary. An `OR` alternative or two independent filters do not prove a link. Unqualified column pairs remain a single-source heuristic, not catalog proof.
- An ordered MySQL/TiDB mutation uses the same temporary-first binding for the pre-state and for invalidating statistics. A live planner cannot estimate against a temporary shadow that exists only in the batch. Dropping the temporary table reveals the unchanged persistent table.
- SQL that carries credentials is rendered as a fixed header, not edited by searching for password spellings. PostgreSQL CREATE/ALTER SUBSCRIPTION, SERVER and USER MAPPING are redacted by operation, including recognized unsupported forms. Sensitive static members redact the enclosing MySQL stored program, even inside a branch or handler. Internal SQL and source locations remain available to analysis; raw/normalized report text and unsupported entries never override redaction. This does not classify arbitrary dynamic SQL strings or promise generic secret detection.
- `DELIMITER` is MySQL client framing only at a line start in normal lexical state. Real directives are blanked byte-for-byte except for the newline, so file offsets survive. A monotonic cursor determines byte columns without rescanning preceding statements. PostgreSQL dollar quoting and nested comments are not client directives.

## Evidence

The [impact](../../internal/application/audit/impact_optin_test.go), [ordered-state](../../internal/application/audit/dml_table_existence_test.go), and [splitter](../../internal/application/audit/statement_boundary_test.go) regressions exercise the application path. The [MySQL](../../testdata/sql-corpus/mysql/dml/findings/mixed_join_missing_on.sql) and [PostgreSQL](../../testdata/sql-corpus/postgresql/dml/findings/delete_unjoined_source.sql) fixtures assert the join finding. A [metadata fixture](../../testdata/sql-corpus/mysql/dml/metadata/full_table_ratio.expected.yaml) pins the opt-in ratio threshold. The [public contract matrix](../../pkg/deltascope/audit_redaction_postgresql_tag_test.go) checks SDK fields, JSON, Markdown, HTTP and MCP structured content. No new public fields, rules, or SQL execution are introduced.
