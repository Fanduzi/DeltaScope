# DeltaScope Second Architecture Review

- **Date:** 2026-12-05
- **Baseline:** `milestone/m2-hygiene-architecture` (built on `f4757ecd`, after `main` at `3036bb52` and published release `v0.515.0`)
- **Prior Review:** [architecture-review-2026-09-06.html](architecture-review-2026-09-06.html) (`v0.510.4` → `v0.511.0`/`v0.511.1`)
- **Tracking Issue:** `#158` (M2-T4)

---

## 1. Repository & Architecture Evolution Since 2026-09-06

The first architecture review (`2026-09-06`, following `v0.510.4`) targeted interface leaks across transports and application services: shallow Transport Connection Resolution, duplicated Catalog/Loaded/Suppression computation, split incomplete-audit completeness handling, unnamed DML Mutation Targets, and redundant Observed Server Identity probes. Those items landed in `v0.511.0` and `v0.511.1` (`2026-09-06-transport-connection-resolution.md`, `2026-09-07-architecture-review-follow-through.md`).

Between `v0.511.1` and `2026-12-05`, DeltaScope went through its largest semantic expansion to date:

| Era | Releases / Issues | Architectural Shift |
|-----|-------------------|---------------------|
| **Official DDL Acceptance** | `v0.512.0` (`#79`, T01–T32) | Added MySQL/TiDB `Prospective Schema State` (`batchState`), stored-program member analysis, TiDB physical/placement/sequence/resource-group/TTL families, MySQL low-frequency DDL (`SERVER`, `SRS`, `TABLESPACE`, `ALTER INSTANCE`, CPU resource groups), and explicit `unaudited`/`vendor` boundaries. |
| **Rule-Family Follow-up Wave** | `v0.513.0` – `v0.515.0` | Expanded catalog-backed auditing across 19 planned rule families (6 MySQL/TiDB families F01–F06 plus 13 PostgreSQL 17 families F07–F19), adding 53 targeted `enrichPG*` passes in `internal/application/audit/postgresql_*_metadata.go` plus dedicated parser extractors under `internal/infrastructure/parser/postgresql/`. |
| **M1 — DX & CI Foundation** | `#151` (`#152`–`#154`, on `main`) | Eliminated default-policy false positives, introduced `safety`/`standard`/`strict` policy presets with incremental `overrides:`, upgraded the composite GitHub Action, and streamlined Quick Start docs. |
| **M2 Batch 1 — Suppression & Multi-File CLI** | `#155`–`#156` (on `main` at `3036bb52`) | Added fail-closed `Inline Suppression` (`-- deltascope:ignore ... reason="..."`) with explicit `SuppressedFindings` visibility across all surfaces, plus repeatable `--file`/`--dir`/`--glob` and `--order independent|ordered` migration-chain auditing. |
| **M2 Batch 2 — Hygiene & Convergence** | `#157`–`#158` (`milestone/m2-hygiene-architecture`) | Pruned raw verification dumps (`#157`), consolidated the 53 sequential PostgreSQL enrichment calls into a declarative pipeline, and modularized the four largest production Go files (`#158`). |

At `2026-12-05`, the Go codebase comprises **646 production files (142,160 lines)** and **988 test files (293,507 lines)** across **44 Go packages** (**42** product-layer packages plus **2** verification script packages under `scripts/`). Rapid feature growth across `v0.512.0`–`v0.515.0` kept layer boundaries clean, but concentrated structural pressure in three places: repository bloat under `docs/verification/`, an unrolled 53-pass PostgreSQL enrichment cascade in `internal/application/audit/metadata.go`, and four multi-thousand-line Go production files.

---

## 2. Measured Before / After Metrics (M2 Batch 2)

### 2.1 Repository Verification Evidence Hygiene (`#157`, commit `f4757ecd`)

| Metric (`docs/verification/`) | Before (`3036bb52` / `v0.515.0`) | After (`f4757ecd`) | Delta |
|-------------------------------|----------------------------------|--------------------|-------|
| Tracked files | `38,202` | `372` | `-37,830` (`-99.0%`) |
| Logical content bytes | `786,467,287` (`~750 MiB`) | `1,892,284` (`1.80 MiB`) | `-99.76%` |
| Disk footprint (`du -sh`, binary units) | `~2.8 GiB` (per M2-T3 record) | `2.7 MiB` | `-99.9%` |
| Automated enforcement | None | `make verification-hygiene-gate` (`.md`/`.sha256` only, `<=256 KiB`/file, `<=1,000` files, `<=10 MiB` total) | Fail-closed |

All 370 original Markdown verification summaries remain byte-for-byte intact, and raw artifacts remain retrievable from Git via `docs/verification/ARCHIVE_INDEX.md`.

### 2.2 PostgreSQL 53-Pass Enrichment Consolidation (`#158`)

| Artifact | Before | After | Structural Change |
|----------|--------|-------|-------------------|
| `internal/application/audit/metadata.go` | `1,388` lines (53 inline `if err := enrichPG*` calls at lines `236–397`) | `1,231` lines (`1` call to `enrichPostgreSQLMetadata`) | `-157` lines in core orchestrator |
| `internal/application/audit/pg_enrichment_pipeline.go` | — | `175` lines | Declarative `pgEnrichmentPasses` table (`45` `pgScopeFreshPrefix` + `8` `pgScopeFullBatch` = `53` passes) + `pgEnrichmentSession` |
| `internal/application/audit/pg_enrichment_pipeline_test.go` | — | `289` lines | Locks exact pass count (`53`), unique names, complete ordered registration and scopes (`45`/`8`), adapter slice/snapshot forwarding (including zero prefix), clamping guards, exact sentinel short-circuiting, and canceled-context forwarding |
| Individual `postgresql_*_metadata.go` files | 53 passes | Untouched | Zero logic drift across PG17 rule families |

### 2.3 Behavior-Preserving Modularization of the Four Hotspot Files (`#158`)

Every split is a pure same-package function/type move with zero signature, build-tag, or behavior changes.

| Original Hotspot File | Before (lines) | After Split (sibling files & exact line counts) | Peak File After |
|-----------------------|----------------|-------------------------------------------------|-----------------|
| `internal/infrastructure/parser/tidb/extractor.go` | `4,573` | `extractor.go` (`512`), `extractor_ddl_table.go` (`1,181`), `extractor_ddl_alter.go` (`1,113`), `extractor_ddl_objects.go` (`882`), `extractor_dml.go` (`293`), `extractor_sql_scan.go` (`637`) | `1,181` (`-74.2%`) |
| `internal/application/audit/batch_state.go` | `4,007` | `batch_state.go` (`1,071`), `batch_state_create.go` (`853`), `batch_state_alter.go` (`858`), `batch_state_rename_drop.go` (`963`), `batch_state_partition.go` (`297`) | `1,071` (`-73.3%`) |
| `internal/infrastructure/metadata/mysql/provider.go` | `2,633` | `provider.go` (`468`), `provider_table.go` (`728`), `provider_constraints.go` (`975`), `provider_objects.go` (`496`) | `975` (`-63.0%`) |
| `internal/infrastructure/parser/postgresql/extractor_ddl_alter.go` (`//go:build postgresql`) | `2,357` | `extractor_ddl_alter.go` (`725`), `extractor_ddl_alter_objects.go` (`1,277`), `extractor_ddl_alter_helpers.go` (`378`) — all preserving `//go:build postgresql` | `1,277` (`-45.8%`) |
| **Combined 4 Hotspots** | **13,570** (4 files, max `4,573`) | **18 cohesive sibling files**, all comfortably under `1,500` lines | **1,277** |

Repository-wide impact: **zero production Go files now exceed 2,000 lines**. The largest remaining production file is `internal/domain/spec/advanced_columns.go` (`1,768` lines).

Notably, `internal/infrastructure/parser/tidb/stmt_disposition_test.go` parses `extractor.go` via `go/parser` to inspect `Extract`'s top-level AST type switch; retaining `Extract` in `extractor.go` preserves that census invariant unchanged.

---

## 3. Layer Boundary Health Check

Verified via `go list` under both default and `CGO_ENABLED=1 -tags=postgresql` builds across all 44 packages (42 product packages in the six layers below plus 2 standalone proof packages under `scripts/`):

| Layer | Packages | Upward / Forbidden Imports | Health Assessment |
|-------|----------|----------------------------|-------------------|
| `internal/domain/` | 9 | `0` imports of `application/`, `infrastructure/`, `interfaces/`, `cmd/`, or `pkg/` | **Clean.** Specs, rules, catalog, and policy import only `domain`, stdlib, and pure parser/YAML libraries (`tidb/parser`, `yaml/v3`); I/O-free and deterministic. |
| `internal/application/` | 10 | `0` imports of `interfaces/`, `cmd/`, or `pkg/` | **Clean with explicit adapter bindings** (`5` direct `infrastructure/` edges in the default build, `7` with `-tags=postgresql`: `audit`/`queryaccess` → `parser/{tidb,postgresql}`, `auditmeta` → `metadata/{mysql,postgresql}`, `policy` → `config/viper`). No circular or reverse layer leakage. |
| `internal/infrastructure/` | 15 | `0` imports of `interfaces/`, `cmd/`, or `pkg/` | **Clean.** Adapters implement domain/application seams; `//go:build postgresql` isolation remains intact with compile-safe non-PG stubs. |
| `internal/interfaces/` | 4 | `0` imports of `cmd/` | **Clean.** CLI, HTTP, MCP, and shared metadata connection adapters remain thin translators over application services. |
| `cmd/` | 3 | Thin startup entrypoints only | **Clean.** |
| `pkg/deltascope` | 1 | `0` imports of `interfaces/` or `cmd/` | **Clean.** Public SDK facade sits directly over application/domain packages without pulling transport glue. |

---

## 4. Milestone 3 Seam: Minimal PostgreSQL Prospective Schema State

Today, MySQL/TiDB enrichment runs through `batchState` (`enrichOrderedStatements`), which tracks conditional batch-local `Prospective Schema State` across statements. PostgreSQL enrichment instead runs a flat table-snapshot load followed by `invalidateStalePGTargetCatalogs` (which cuts off live catalog trust at `freshPrefix` after earlier unapplied DDL or parse failures) and 53 independent `enrichPG*` passes.

In `#158`, `internal/application/audit/pg_enrichment_pipeline.go` establishes the single explicit seam for Milestone 3 minimal PostgreSQL `Prospective Schema State`:

```text
enrichStatementsWithMetadataLimits (PostgreSQL branch)
  └─▶ enrichPostgreSQLMetadata(ctx, request, enriched, failures, snapshots)
        ├─ freshPrefix := invalidateStalePGTargetCatalogs(enriched, failures)
        ├─ session := &pgEnrichmentSession{
        │      request, statements, freshPrefix, snapshots,
        │      // M3 seam: attach minimal PG prospective state tracker here
        │  }
        └─ runPGEnrichmentPasses(ctx, session, pgEnrichmentPasses)
             ├─ passes  0..43  (pgScopeFreshPrefix)
             ├─ passes 44..51  (pgScopeFullBatch)
             └─ pass   52      (drop_column_dependencies, pgScopeFreshPrefix)
```

Why this seam pays off for Milestone 3:
- **Single attachment point:** A minimal PostgreSQL prospective state tracker (e.g., batch-created tables/columns/schemas/types and targeted invalidation) attaches as one field on `pgEnrichmentSession`, rather than threading extra parameters across 53 inline calls in `metadata.go`.
- **Incremental opt-in per pass:** Existing passes stay untouched via `pgStatementsPass` / `pgSnapshotStatementsPass`, while passes that adopt prospective state can inspect `session` directly (or register a new `pgPassScope` / pre-pass) without disturbing pass ordering or non-adopting passes.
- **Explicit scope discipline:** `pgScopeFreshPrefix` vs `pgScopeFullBatch` is now a first-class typed property of each pass, verified by `pg_enrichment_pipeline_test.go`, preventing accidental widening of stale-catalog assumptions when prospective tracking is introduced.

---

## 5. Remaining Tracked Structural Debt (Explicitly Deferred)

The following structural debt items were audited during this review and are **intentionally deferred** out of `#158` to preserve strict scope discipline and zero behavior risk:

| Area | Files / Current Size | Debt Description | Why Deferred |
|------|----------------------|------------------|--------------|
| Config raw YAML struct duplication | `internal/application/configlint/raw.go` (`53` lines) vs `internal/application/configstatus/status.go` (`610` lines) | Both packages maintain parallel raw YAML structs (`rawConfigFile` / `rawRuleConfig` / `rawInlineSuppressionConfig`) to distinguish absent vs explicitly authored fields. | Low churn today; both packages are well-tested (`805` + `756` test lines) and explicitly note lockstep ownership. Consolidate into a shared internal parser helper when the next config schema field is added. |
| Medium-large domain & PG query-access files | `internal/domain/spec/advanced_columns.go` (`1,768` lines), `internal/domain/rule/ddl/common.go` (`1,708` lines), `internal/infrastructure/parser/postgresql/query_access.go` (`1,613` lines), `internal/domain/rule/ddl/partition_topology_rules.go` (`1,528` lines) | Second tier of production files between `1,500` and `1,800` lines. | Each is currently single-domain cohesive and well below the `2,000+` line hotspot threshold; split opportunistically only when touched by active rule or Query Access milestones. |
| Large integration/surface test suites | `internal/interfaces/cli/cli_test.go` (`4,335` lines), `internal/interfaces/http/handler_test.go` (`3,235` lines), `internal/domain/rule/ddl/postgresql_alter_table_rules_test.go` (`2,892` lines), `internal/interfaces/mcp/server_object_metadata_postgresql_tag_test.go` (`2,642` lines) | Monolithic test files accumulated over many milestones. | Zero production coupling and high regression value; splitting tests without functional work creates review noise without reducing runtime complexity. |
| Application-to-infrastructure direct imports | 5 edges (default) / 7 edges (`-tags=postgresql`: `audit`/`queryaccess` → parsers, `auditmeta` → metadata providers, `policy` → viper) | Application packages construct concrete parser/provider/config adapters directly instead of injecting factories from `cmd/`. | Intentional pragmatic trade-off in DeltaScope: `pkg/deltascope` needs zero-wiring library ergonomics (`deltascope.AuditSQL`), and parser/provider adapters already sit behind narrow internal interfaces. Do not introduce abstract factory ceremony without a concrete multi-implementation consumer. |
