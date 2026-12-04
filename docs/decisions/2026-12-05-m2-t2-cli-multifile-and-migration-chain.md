# Decision: File inputs and ordered migration-chain audit

Date: 2026-12-05
Status: Accepted
Milestone: M2-T2

## Context

CI often receives a set of migration files. Some sets contain unrelated changes and others are intended to run in sequence. A report must identify the source of each finding while preserving the output contract for existing single-input callers.

## Decision

The CLI resolves paths in selector order and defaults to auditing each file independently. Ordered mode sends the resolved files to one application audit. The application normalizes and splits each file separately and keeps its authored source coordinates. Ordered enrichment also tracks the position of parse failures in the full batch so it invalidates only later state. Both modes share the same metadata client when a connection is configured, and schema inference parses each source file separately via `ParseFiles` so unclosed comments, quotes, or `DELIMITER` changes never leak across file boundaries. In `--order independent`, any runtime/connection failure aborts the batch with exit 3 and emits no deceptive partial report on stdout, matching `--order ordered` and single-input exit-3 behavior.

## Rationale

Independent evaluation keeps unrelated schema changes from supplying evidence for each other. Ordered evaluation lets later statements use Prospective Schema State and lets batch rules see later statements in the migration chain. Separate parsing keeps BOMs, delimiters, comments, quotes, and Inline Suppression directives local to their files. An optional file report preserves existing single-input output and keeps the multi-file format stable when a directory or glob matches just one file.

## Public Contract

- `--file`, `--dir`, and `--glob` are audit-only and repeatable. Explicit file order comes first, followed by directory expansions and then glob expansions. Each expansion is sorted lexically on slash-normalized paths. First occurrence wins for identical cleaned paths.
- `--order` accepts `independent` or `ordered` and requires a file selector when explicit. Invalid input, an empty expansion, and a blank SQL file exit 2. Parse errors retain diagnostics and valid sibling statements. Runtime errors take priority over user errors, and user errors take priority over unsupported statements and triggered Fail Thresholds.
- JSON exposes `files`, `context.order`, and `context.file_count` in multi-file mode. File Verdict and Coverage come from the audit results, independently of the Fail Threshold. Text and CI formats preserve source attribution for the entries they render.

## Deferred / Out Of Scope

File discovery belongs to CLI audit. HTTP, MCP, the public Go SDK, and Query Access retain their existing input contracts. Migration manifests and SQL execution remain outside this decision.

## Verification Evidence

CLI integration tests cover source ordering, fail-closed resolution, ordered column narrowing, independent state isolation, parser recovery, metadata client reuse, and renderer source fidelity. PostgreSQL-tagged integration tests cover file-local positions and a batch rule that sees a later validation statement across a file boundary. The working-tree CLI matched `fbe298af` on stdout, stderr, and exit status in 140 comparisons across single-input forms and output formats.

## Consequences

An ordered MySQL or TiDB migration chain shares the existing `audit.resource_limit` budget. Independent files each get their own budget. Finding and unsupported indexes in a combined report refer to the combined statement list, while source lines and columns stay local to each file.

## Links

- [Issue #156](https://github.com/Fanduzi/DeltaScope/issues/156)
- Base commit `fbe298af`
- [Application tests](../../internal/application/audit/file_summary_test.go)
- [CLI tests](../../internal/interfaces/cli/audit_multifile_test.go) and [PostgreSQL tests](../../internal/interfaces/cli/audit_multifile_postgresql_tag_test.go)
- [CLI reference](../reference/cli.md) and [Chinese CLI reference](../reference/cli.zh-CN.md)
- [Ordered audit budget](2026-10-05-ddl-ordered-audit-resource-limit.md), [parser recovery](2026-08-30-partial-parser-error-recovery.md), and [Inline Suppression](2026-12-05-m2-t1-inline-sql-suppression.md)
