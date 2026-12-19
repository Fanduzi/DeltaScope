# Decision: ClickHouse Dialect Support — Audit, Governance Pack, Metadata, and Offline Query Access

- **Date:** 2026-12-18
- **Status:** Accepted
- **Milestone:** `feat/clickhouse` (ClickHouse full-surface support)
- **Related Glossary:** `CONTEXT.md` (`Verdict`, `Finding Level`, `Rule Catalog`, `Default Policy`, `Inline Suppression`, `Version Identity`, `Instance Fact`, `Audit Evidence Gap`, `Observed Server Identity`, `Official Distribution`)

## Context

DeltaScope v1.x supports three OLTP-oriented SQL dialects (`mysql`, `tidb`, `postgresql`) across CLI, HTTP, MCP, and `pkg/deltascope`. Teams running ClickHouse alongside OLTP databases frequently suffer high-impact production incidents when OLTP SQL habits enter ClickHouse migrations or queries: asynchronous `ALTER TABLE ... DELETE/UPDATE` mutations rewriting data parts, `OPTIMIZE TABLE ... FINAL` saturating cluster I/O, high-cardinality `PARTITION BY` causing `Too many parts`, missing or `Nullable` `MergeTree` sorting keys, unsafe `CREATE MATERIALIZED VIEW ... POPULATE` / `SELECT *`, `Distributed` tables without sharding keys or missing local backing tables, and wide-table `SELECT *` / `FINAL` / external table functions.

Adding ClickHouse requires explicit architectural boundaries so it strengthens DeltaScope without weakening existing MySQL/TiDB/PostgreSQL guarantees, SemVer v1.x compatibility, or privacy/no-leak invariants.

## Decision

1. **Always-Compiled Pure-Go Dialect (`clickhouse`):**
   - Add `spec.DialectClickHouse = "clickhouse"` and `deltascope.DialectClickHouse = "clickhouse"`.
   - Use pure-Go `github.com/AfterShip/clickhouse-sql-parser v0.5.7` (MIT, verified 2026-12-18) for SQL parsing and AST extraction under `internal/infrastructure/parser/clickhouse/`. Because it requires no CGo, `clickhouse` is compiled into both default Go builds and `-tags=postgresql` Official Distributions without a separate build tag.

2. **Strict Dialect Hygiene and `ddl.ch.*` / `dml.ch.*` Rule Namespace:**
   - ClickHouse has fundamentally different storage and execution semantics (columnar LSM-Tree `MergeTree` family, asynchronous mutations, no InnoDB/PostgreSQL MVCC row locks).
   - Existing MySQL/TiDB/PostgreSQL rules must never fire on ClickHouse statements, and ClickHouse rules (`ddl.ch.*`, `dml.ch.*`) must never fire on MySQL/TiDB/PostgreSQL statements.
   - Ship a complete ClickHouse governance rule pack stratified across `safety`, `standard`, and `strict` presets covering:
     - `MergeTree`/engine selection, `ORDER BY` / `PRIMARY KEY` prefix & width, `PARTITION BY` cardinality & nullability, `TTL` changes, `ON CLUSTER` / `Replicated*MergeTree` discipline;
     - Column governance: `Nullable`, `LowCardinality`, invalid `Nullable(LowCardinality(...))` nesting, `CODEC` / `CODEC(NONE)`, `Float` precision, table/column comments, and identifier naming patterns;
     - Materialized views (`TO target_table`, `POPULATE`, `SELECT *`) and `Distributed` tables (sharding key, live local table existence);
     - Destructive DDL & operations: `ALTER TABLE ... DELETE/UPDATE` mutations & selective `WHERE`, `DROP/MODIFY COLUMN`, `DROP PARTITION`, `MODIFY ORDER BY`, `DROP TABLE`, `TRUNCATE TABLE`, `DROP DATABASE`, deprecated `Ordinary` database engine, `OPTIMIZE TABLE ... FINAL`;
     - Live metadata checks against `system.tables`, `system.columns`, `system.clusters`, `system.databases`, and `system.parts` (table/column/cluster existence, duplicate create/add, active parts threshold);
     - ClickHouse DML/query safety: lightweight `DELETE` without `WHERE`, `INSERT` explicit column list, `SELECT *`, `SELECT ... FINAL`, and external table functions (`url`, `s3`, `remote`, `file`, `mysql`, `postgresql`, `jdbc`, etc.).

3. **Lexical, Case-Sensitivity, and Credential-Redaction Contracts:**
   - ClickHouse identifiers (databases, tables, columns, clusters) are case-sensitive across parser extraction, metadata lookup, and Query Access resolution.
   - Statement boundary splitting and Inline Suppression follow ClickHouse lexer rules (`--` comments without requiring trailing whitespace, non-nested `/* ... */`, single-quote backslash + `''` escaping, backtick and double-quote identifiers, no `#` comments, no MySQL `DELIMITER` or `BEGIN...END` compound tracking, no `/*!...*/` executable comments).
   - Credential-bearing ClickHouse statements (`CREATE USER`, `CREATE NAMED COLLECTION`, `CREATE DICTIONARY`, external engines including Redis, and external functions in `SELECT`, `INSERT`, table and view definitions) redact raw SQL payloads in `PublicSQL()` / `PublicNormalizedSQL()` so secrets never leak into audit outputs.
   - Recognized-but-unmodeled side-effecting statements (`SYSTEM`, `GRANT`, `CREATE USER`/`ROLE`, `CREATE NAMED COLLECTION`, `CREATE FUNCTION`, `CREATE LIVE VIEW`, etc.) stay fail-closed with bounded `UnsupportedDetail`.

4. **Online Metadata via `clickhouse-go/v2`:**
   - Require explicit `--dialect clickhouse` or `dialect: clickhouse` for metadata connections. A failed MySQL or PostgreSQL connection must never send credentials over ClickHouse native TCP. Missing `system.clusters` evidence produces one `metadata_unavailable` gap only when live ClickHouse instance facts were requested and returned.
   - Implement `internal/infrastructure/metadata/clickhouse/` over `github.com/ClickHouse/clickhouse-go/v2 v2.52.0` (Apache 2.0, verified 2026-12-18) using native TCP (default port `9000`) with strict TLS verification (`InsecureSkipVerify: false`, optional custom CA PEM) and read-only queries against `SELECT version()`, `system.clusters`, `system.databases`, `system.tables`, `system.columns`, and `system.parts`.
   - Prefix the observed server banner internally as `"ClickHouse " + version` and add `VersionProductClickHouse = "clickhouse"` in `internal/domain/spec/version.go` (validated LTS series: `24.8`, `25.3`, `25.8`, `26.3`, `26.8`) so ClickHouse banners never collide with MySQL `MAJOR.MINOR.PATCH` version parsing.
   - ClickHouse uses a single database namespace (no separate schema layer), so `--database` and `--schema` alias cleanly with conflict detection on disagreement, matching MySQL/TiDB ergonomics while preserving ClickHouse case-sensitivity.
   - Runtime config (`internal/infrastructure/runtimeconfig`) accepts `dialect: clickhouse` connections for `purpose: audit`, keeping bounded non-leaking error classification across CLI, HTTP, and MCP.

5. **ClickHouse Offline Basic Query Access (Online Query Access Explicitly Deferred):**
   - Support offline ClickHouse Query Access analysis in `internal/infrastructure/parser/clickhouse/query_access.go` and `internal/application/queryaccess/extract_clickhouse.go` across SDK, CLI `query-access analyze`, and HTTP `POST /v1/query-access/analyze` (MCP continues to omit Query Access).
   - Preserve all Query Access fail-closed invariants: case-sensitive identifiers, `Outputs` declaration order, `strict` vs `projection_only` requirements, `not_read_only` for writes (`INSERT`, `DELETE`, `ALTER`, `CREATE`, `DROP`, `TRUNCATE`, `RENAME`, `OPTIMIZE`, `SYSTEM`, `GRANT`), and `indeterminate` for parse errors, wildcards without schema, scalar/aggregate/window functions, and external table functions (`url`, `s3`, `remote`, `file`, etc.).
   - The upstream `AfterShip/clickhouse-sql-parser` grammar cannot parse `SELECT ... INTO OUTFILE`. It fails closed as `indeterminate` with `parse_failure` and is never admitted. Table-form `IN` also stays indeterminate because its physical read is unmodeled.
   - Online Query Access (`NewOnlineQueryAccessSessionFromConn` / `internal/application/online`) remains explicitly unsupported/fail-closed for ClickHouse until a ClickHouse-specific builtin effect manifest is independently audited.

## Rationale

- Pure-Go parsing and driver dependencies keep builds fast, portable across darwin/linux amd64/arm64, and compatible with single-binary Homebrew/install.sh/npm-MCP distribution.
- Separating `ddl.ch.*` / `dml.ch.*` prevents false positives from InnoDB/PostgreSQL rules while keeping existing MySQL/TiDB/PostgreSQL contracts, corpus coverage, and DDL inventory byte-stable.
- Explicit `"ClickHouse "` banner framing and `VersionProductClickHouse` prevent silent misclassification of numeric ClickHouse versions (e.g., `26.8.x`) as MySQL.
- Keeping ClickHouse online Query Access deferred honors DeltaScope's rule that function/effect admission requires an audited manifest rather than heuristic allowlists.

## Public Contract

- New dialect constant `deltascope.DialectClickHouse = "clickhouse"` and CLI/HTTP/MCP/Action `--dialect clickhouse`.
- `capabilities` surfaces across CLI, HTTP, and MCP include `"clickhouse"`.
- New cataloged rules under `ddl.ch.*` and `dml.ch.*` with `Dialects: ["clickhouse"]` and `safety` / `standard` / `strict` preset placement.
- ClickHouse offline Query Access available via `deltascope.AnalyzeQueryAccess`, `deltascope query-access analyze --dialect clickhouse`, and `POST /v1/query-access/analyze` with `"dialect": "clickhouse"`.
- ClickHouse online metadata-aware audit supported across CLI, HTTP (`connection_id`), MCP (`connection` / `connection_ref`), and `pkg/deltascope` (`MetadataProvider`).
- Existing MySQL, TiDB, and PostgreSQL outputs, rule IDs, exit codes, and public JSON shapes remain unchanged.

## Deferred / Out Of Scope

- ClickHouse online Query Access effect-identity proofs (`NewOnlineQueryAccessSessionFromConn` stays fail-closed for ClickHouse).
- ClickHouse multi-statement `Prospective Schema State` (ClickHouse metadata enrichment uses live `system.*` snapshots and stays outside the MySQL/TiDB 1,024-statement ordered-state engine).
- ClickHouse HTTP-protocol metadata transport (native TCP via `clickhouse-go/v2` on port `9000` is supported first; HTTP `8123` may be added later if needed).
- ClickHouse `EXPLAIN`-backed DML impact estimation.
- ClickHouse DDL inventory / DDL coverage catalog census (`testdata/ddl-inventory/inventory.yaml` remains MySQL/TiDB-scoped; ClickHouse rules are covered by `testdata/sql-corpus/clickhouse/`).

## Verification Evidence

Verified on branch `feat/clickhouse` (base `main` at `83f5f8b76`) across all repository gates:
- **Unit & tagged tests:** `make test` (all packages PASS), `make pg-unit-test-gates` (`-tags postgresql`, all packages PASS), `npm test --prefix packages/deltascope-mcp` (22/22 PASS).
- **SQL corpus & rule coverage:** `make sql-corpus-gates` PASS; `make sql-corpus-report` reported `922/922 (100.0%)` supported rule-dialect targets covered (`policy_rule_ids=659`, `missing_rule_dialect_targets=0`, `clickhouse:8` fixture pairs covering all 48 ClickHouse rules).
- **Query Access corpus:** `make query-access-corpus-gates` PASS (default + `-tags postgresql`, including 10 offline ClickHouse fixture pairs under `testdata/query-access/clickhouse/`).
- **DDL inventory & coverage catalog:** `make ddl-inventory-gate` PASS; `make ddl-coverage-catalog-test` PASS.
- **Dialect hygiene, docs & release surface gates:** `make release-dialect-hygiene-gates` PASS (verified zero OLTP rules leak onto ClickHouse and zero `ddl.ch.*`/`dml.ch.*` rules leak onto MySQL, TiDB, or PostgreSQL), `make docs-example-gates` PASS, `make verification-hygiene-gate` PASS, `make release-surface-gates` PASS, `make decision-record-gate` PASS.
- **Real Docker ClickHouse E2E suites:** `make clickhouse-e2e-gates` PASS against live `clickhouse/clickhouse-server:26.8.34.13`:
  - `test-e2e-cli-clickhouse` (`scripts/test_cli_metadata_e2e_clickhouse.sh`: 11 cases covering live table/column/cluster/distributed checks, exact case sensitivity, schema inference, bounded auth failure without password leak, OLTP rule hygiene, and offline Query Access);
  - `test-e2e-http-clickhouse` (`cmd/deltascope-server/main_e2e_clickhouse_test.go`: registry-backed `connection_id` audit, no-leak checks, `/v1/capabilities`, offline ClickHouse Query Access pass + online ClickHouse Query Access fail-closed);
  - `test-e2e-mcp-clickhouse` (`cmd/deltascope-mcp/main_e2e_clickhouse_test.go`: direct `connection` + `connection_ref` `audit_sql`, case-sensitive column & distributed/cluster checks, `get_capabilities`).

## Links

- Parser adapter: `internal/infrastructure/parser/clickhouse/`
- Metadata provider: `internal/infrastructure/metadata/clickhouse/`
- Domain spec & rules: `internal/domain/spec/clickhouse.go`, `internal/domain/rule/ddl/clickhouse_*.go`, `internal/domain/rule/dml/clickhouse_rules.go`
- SQL & Query Access corpora: `testdata/sql-corpus/clickhouse/`, `testdata/query-access/clickhouse/`
- Docker E2E: `docker/clickhouse-e2e-compose.yaml`, `scripts/test_cli_metadata_e2e_clickhouse.sh`, `scripts/test_http_metadata_e2e_clickhouse.sh`, `scripts/test_mcp_metadata_e2e_clickhouse.sh`
