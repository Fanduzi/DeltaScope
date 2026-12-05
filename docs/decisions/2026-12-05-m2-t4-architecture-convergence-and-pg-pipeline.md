# Decision: Architecture Convergence, Declarative PostgreSQL Enrichment Pipeline, and Large-File Modularization

- **Date:** 2026-12-05
- **Status:** Accepted
- **Milestone:** M2-T4 (`#158`)
- **Related Review:** `docs/quality/architecture-review-2026-12-05.md`
- **Related Decisions:**
  - `docs/decisions/2026-09-07-architecture-review-follow-through.md`
  - `docs/decisions/2026-12-05-m2-t3-verification-evidence-hygiene.md`
- **Related Glossary:** `CONTEXT.md` (`Prospective Schema State`, `Audit Evidence Gap`, `Version Identity`)

## Context

Following the `v0.512.0` official DDL acceptance milestone and the `v0.513.0`–`v0.515.0` PostgreSQL 17 rule-family wave, two forms of internal structural drag accumulated:

1. `internal/application/audit/metadata.go` contained 53 inline sequential `if err := enrichPG*(...)` calls (lines `236–397`), manually slicing `enriched[:freshPrefix]` on 45 passes (three of which also received `snapshots`) and passing full `enriched` on 8 passes, with `enrichPGDropColumnDependencies` running last on `enriched[:freshPrefix]`. Adding Milestone 3 minimal PostgreSQL `Prospective Schema State` directly on top of 53 ad-hoc calls would require threading new parameters through every call site and risked accidental scope drift.
2. Four core production files had grown well past 2,000 lines:
   - `internal/infrastructure/parser/tidb/extractor.go` (`4,573` lines)
   - `internal/application/audit/batch_state.go` (`4,007` lines)
   - `internal/infrastructure/metadata/mysql/provider.go` (`2,633` lines)
   - `internal/infrastructure/parser/postgresql/extractor_ddl_alter.go` (`2,357` lines, `//go:build postgresql`)

Meanwhile, public audit verdicts, finding levels, rule IDs, metadata snapshots, error strings, exit codes, and SDK/CLI/HTTP/MCP contracts had to remain 100% invariant.

## Decision

Execute a strictly behavior-preserving architectural convergence pass (`#158`):

1. **Declarative PostgreSQL enrichment pipeline (`internal/application/audit/pg_enrichment_pipeline.go`):**
   - Introduce `pgPassScope` (`pgScopeFreshPrefix`, `pgScopeFullBatch`), `pgEnrichmentSession` (`request`, `statements`, `freshPrefix`, `snapshots`, and `targetStatements(scope)`), and `pgEnrichmentPass` (`name`, `scope`, `run`).
   - Register all 53 existing `enrichPG*` passes in `pgEnrichmentPasses` in their exact original order and exact original scope (`44` `pgScopeFreshPrefix` passes including the 3 snapshot-reading passes, followed by `8` `pgScopeFullBatch` passes, followed by `drop_column_dependencies` on `pgScopeFreshPrefix`).
   - Replace the 53 inline calls in `internal/application/audit/metadata.go` with a single call to `enrichPostgreSQLMetadata(ctx, request, enriched, failures, snapshots)`, preserving exact short-circuit error propagation without modifying the 53 individual `postgresql_*_metadata.go` files.
   - Lock pass count, unique names, scope distribution (`45`/`8`), boundary order, slicing guards, and error short-circuiting with unit tests in `internal/application/audit/pg_enrichment_pipeline_test.go`.
   - Designate `pgEnrichmentSession` as the explicit attachment seam for Milestone 3 minimal PostgreSQL `Prospective Schema State`.

2. **Same-package modularization of the four largest production files:**
   - Split `internal/infrastructure/parser/tidb/extractor.go` (`4,573 → 512` lines) into six sibling files (`extractor.go`, `extractor_ddl_table.go`, `extractor_ddl_alter.go`, `extractor_ddl_objects.go`, `extractor_dml.go`, `extractor_sql_scan.go`), keeping `Extract` and its AST type switch in `extractor.go` so `stmt_disposition_test.go` continues to verify parser dispatch unchanged.
   - Split `internal/application/audit/batch_state.go` (`4,007 → 1,071` lines) into five sibling files matching the package's `batch_state_*.go` convention (`batch_state.go`, `batch_state_create.go`, `batch_state_alter.go`, `batch_state_rename_drop.go`, `batch_state_partition.go`).
   - Split `internal/infrastructure/metadata/mysql/provider.go` (`2,633 → 468` lines) into four sibling files (`provider.go`, `provider_table.go`, `provider_constraints.go`, `provider_objects.go`).
   - Split `internal/infrastructure/parser/postgresql/extractor_ddl_alter.go` (`2,357 → 725` lines) into three sibling files (`extractor_ddl_alter.go`, `extractor_ddl_alter_objects.go`, `extractor_ddl_alter_helpers.go`), preserving the exact `//go:build postgresql` constraint on every file.

3. **Document architecture state and roadmap:**
   - Publish the second architecture review at `docs/quality/architecture-review-2026-12-05.md`.
   - Update `docs/roadmap.md` and the four affected L2 package `README.md` files.

## Rationale

- **Declarative table over generic plugin framework:** A package-private ordered slice (`pgEnrichmentPasses`) eliminates 157 lines of repetitive error-handling boilerplate, makes `freshPrefix` vs `fullBatch` scoping machine-verifiable in unit tests, and provides a clean session object for Milestone 3 without introducing premature dynamic registration or reflection.
- **Zero edits to the 53 `postgresql_*_metadata.go` files:** Leaving individual pass implementations untouched eliminates risk of subtle PG17 catalog-binding regressions and keeps diffs focused on orchestration structure.
- **Same-package splits over sub-package extraction:** Moving cohesive groups of unexported functions and types into sibling files inside the same package eliminates multi-thousand-line navigation hotspots while avoiding artificial exported symbols, import cycles, or package-API churn.
- **Exact error-path preservation:** `enrichPostgreSQLMetadata` intentionally avoids injecting an extra `ctx.Err()` check ahead of individual passes so cancellation errors continue to flow through each pass's existing resolver wrapper (`metadataObjectReadError`) and zero-resolver batches retain exact prior return behavior.

## Public Contract

**Unchanged.** Zero changes to:
- Audit `Verdict`, `Finding Level`, rule IDs, `Rule Catalog`, `Default Policy`, `Inline Suppression`, or `Audit Evidence Gap` semantics
- Metadata snapshot shapes, SQL corpus fixtures, DDL inventory coverage, or Query Access admissibility
- Error strings, CLI exit codes, JSON / Markdown / SARIF / GitHub / GitLab outputs, or SDK / CLI / HTTP / MCP contracts
- Build-tag separation: non-`postgresql` builds and `CGO_ENABLED=1 -tags=postgresql` builds preserve identical compile surfaces

## Deferred / Out Of Scope

- Implementing Milestone 3 PostgreSQL `Prospective Schema State` (only the `pgEnrichmentSession` attachment seam is established here)
- Consolidating parallel raw YAML structs between `internal/application/configlint/raw.go` and `internal/application/configstatus/status.go`
- Splitting second-tier production files under `2,000` lines (`internal/domain/spec/advanced_columns.go`, `internal/domain/rule/ddl/common.go`, `internal/infrastructure/parser/postgresql/query_access.go`, `internal/domain/rule/ddl/partition_topology_rules.go`)
- Splitting large integration/surface test files (`cli_test.go`, `handler_test.go`, etc.)
- Refactoring the direct application-to-infrastructure adapter imports (`5` default / `7` with `-tags=postgresql`) into dependency-injection factories

## Verification Evidence

All repository test, corpus, inventory, hygiene, documentation, release-surface, and lint gates ran cleanly on the converged working tree:

- `make test`
- `make pg-unit-test-gates`
- `make sql-corpus-gates`
- `make ddl-inventory-gate`
- `make ddl-coverage-catalog-test`
- `make query-access-corpus-gates`
- `make verification-hygiene-gate`
- `make docs-example-gates`
- `make release-surface-gates`
- `VERSION=v0.515.0 make release-version-surface-gates`
- Fresh-cache `golangci-lint run` and `CGO_ENABLED=1 golangci-lint run --build-tags=postgresql`
- `gofmt -l internal/ pkg/ cmd/` (empty) and `git diff --check` (clean)
- New pipeline unit tests: `TestPGEnrichmentPipelineMetadataInvariants`, `TestPGEnrichmentPipelineExactOrderAndScopes`, `TestPGEnrichmentPassAdaptersForwardExactSliceAndSnapshots`, `TestPGEnrichmentSessionTargetStatements`, `TestRunPGEnrichmentPassesShortCircuitsAndForwardsCanceledContext`

## Consequences

- Future PostgreSQL metadata enrichment passes register in `pgEnrichmentPasses` with an explicit `pgPassScope` (`pgScopeFreshPrefix` or `pgScopeFullBatch`) and update `pg_enrichment_pipeline_test.go` accordingly.
- Milestone 3 PostgreSQL minimal `Prospective Schema State` attaches to `pgEnrichmentSession` instead of expanding `enrichPostgreSQLMetadata` call sites in `metadata.go`.
- New TiDB AST statement cases continue to be dispatched in `internal/infrastructure/parser/tidb/extractor.go`'s `Extract` switch so `stmt_disposition_test.go` tracks them automatically, while helper implementations go in the domain-aligned `extractor_*.go` sibling files.
- Any new sibling files under `internal/infrastructure/parser/postgresql/` that import `pg_query_go` must carry `//go:build postgresql`.

## Links

- Issue `#158` (M2-T4)
- Second architecture review: `docs/quality/architecture-review-2026-12-05.md`
- Pipeline implementation & tests: `internal/application/audit/pg_enrichment_pipeline.go`, `internal/application/audit/pg_enrichment_pipeline_test.go`
- Updated L2 package docs: `internal/application/audit/README.md`, `internal/infrastructure/parser/tidb/README.md`, `internal/infrastructure/metadata/mysql/README.md`, `internal/infrastructure/parser/postgresql/README.md`
- Roadmap: `docs/roadmap.md`
