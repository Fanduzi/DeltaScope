# Decision: ClickHouse Case-Mismatch Metadata Diagnostics and Mandatory All-Dialect E2E Gate

- **Date:** 2026-12-20
- **Status:** Accepted
- **Related Decision:** [2026-12-18-clickhouse-dialect-foundation.md](2026-12-18-clickhouse-dialect-foundation.md)

## Context

ClickHouse identifiers (databases, tables, columns, clusters) are strictly case-sensitive. Prior ClickHouse metadata existence rules (`ddl.ch.table.exists.require`, `ddl.ch.alter.column.exists.require`, `ddl.ch.cluster.exists.require`, `ddl.ch.distributed.local_table.exists.require`) reported only that the requested identifier was absent, without pointing out when a differently-cased identifier existed in live `system.*` metadata. In addition, ClickHouse E2E scripts relied on inline bash strings without dedicated constructed `.sql` migration fixtures or explicit live-database zero-execution proof for offline mode, and GitHub Actions ran only unit/corpus/TLS suites rather than full four-dialect Docker E2E suites on every development iteration.

## Decision

1. **Privacy-Bounded ClickHouse Case-Mismatch Diagnostics:**
   - Extend internal non-serialized ClickHouse snapshots (`spec.ClickHouseTableSnapshot.CaseMismatchTables`, `spec.ClickHouseLocalTableSnapshot.CaseMismatchTables`, `json:"-"`) and read-only `system.tables` lookup (`WHERE database = ? AND lower(name) = lower(?)` only when exact lookup returns `sql.ErrNoRows`).
   - When an identifier fails exact case-sensitive existence validation across `system.columns`, `system.tables`, `system.databases`, or `system.clusters`, emit explicit case-mismatch wording in the finding `message`/`suggestion` and bounded metadata fields (`case_mismatch: true`, `case_mismatch_scope`, `case_mismatch_candidates`) **only** for live names matching `strings.EqualFold` against the caller's own authored identifier (excluding the exact spelling).
   - Unrelated catalog names are never exposed; genuinely absent identifiers with no case-only match retain their existing message and omit `case_mismatch` metadata. Exact-case duplicate detection (`ddl.ch.alter.add_column.exists.forbid`) remains exact case-sensitive so distinct-case `ADD COLUMN` does not false-positive.

2. **Constructed ClickHouse E2E SQL Fixtures and Zero-Execution Proof:**
   - Maintain deterministic `.sql` fixtures under `testdata/e2e/clickhouse/` shared across CLI, HTTP, and MCP Docker E2E suites.
   - Explicitly prove offline ClickHouse audit opens zero database connections (unit spy in `internal/interfaces/cli/cli_clickhouse_test.go`) and never executes SQL or mutates live ClickHouse (`system.tables`, `system.columns`, row counts, and `system.query_log` checks in `scripts/test_cli_metadata_e2e_clickhouse.sh`), and verify zero live DB mutations across the entire metadata-aware E2E suite.

3. **Mandatory All-Dialect E2E Gate on Every Development Iteration:**
   - Provide `make mysql-e2e-gates`, `make tidb-e2e-gates`, `make pg-e2e-gates` (including PostgreSQL metadata objects), `make clickhouse-e2e-gates`, and the unified entrypoint `make test-e2e-all` (all four dialects plus `test-e2e-cli-tls`).
   - Add `.github/workflows/e2e.yml` running four unguarded parallel Docker E2E jobs (`mysql-e2e`, `tidb-e2e`, `postgresql-e2e`, `clickhouse-e2e`) on every push to `main` and every pull request, protected by `scripts/test_pr_workflow_contract.py`, and codify the requirement in `CODING_STANDARDS.md`.

## Public Contract

- Rule IDs, finding levels, exit codes, and top-level JSON schemas remain backward-compatible under SemVer v1.x.
- Existing metadata findings gain optional `metadata.case_mismatch`, `metadata.case_mismatch_scope` (`database`, `table`, `column`, `cluster`, `local_table`), and `metadata.case_mismatch_candidates` (`[]string`) only when a case-only match exists in live `system.*` metadata.

## Deferred / Out Of Scope

- Fuzzy edit-distance / Levenshtein identifier suggestions across unrelated catalog names (intentionally excluded to preserve strict catalog no-leak boundaries).
- Integrating ClickHouse into the local arm64-digest-pinned `testdata/ddl-golden/` harness.

## Verification Evidence

- Go unit & contract suites: `make test`, `make pg-unit-test-gates`, `make sql-corpus-gates`, `make query-access-corpus-gates`, `python3 scripts/test_pr_workflow_contract.py`, `make docs-example-gates`, `make verification-hygiene-gate`, `make decision-record-gate`.
- Full four-dialect Docker E2E: `make test-e2e-all` (`mysql-e2e-gates`, `tidb-e2e-gates`, `pg-e2e-gates`, `clickhouse-e2e-gates`, `test-e2e-cli-tls`).
