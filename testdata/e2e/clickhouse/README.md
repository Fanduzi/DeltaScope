# ClickHouse E2E Constructed SQL Fixtures

Deterministic ClickHouse migration and query fixtures executed by the real-Docker
CLI, HTTP, and MCP E2E suites (`make clickhouse-e2e-gates` and `make test-e2e-all`)
against `docker/clickhouse-e2e-compose.yaml` (`docker/clickhouse/init.sql` and
`docker/clickhouse/clusters.xml`).

## Fixtures

| File | Mode | What it proves |
|------|------|----------------|
| `01_offline_clean_migration.sql` | Offline | Clean MergeTree DDL + DML passes (`mode=offline`), opens zero DB connections, and never creates probe table/column/rows on live ClickHouse |
| `02_offline_risky_migration.sql` | Offline | Governance blockers/warnings (nullable ORDER BY, PK prefix mismatch, invalid Nullable(LowCardinality), MV POPULATE/SELECT *, DELETE mutation, OPTIMIZE FINAL, DROP TABLE) plus `s3(...)` credential redaction |
| `03_metadata_clean_add_column.sql` | Metadata | Live `system.tables` + `system.columns` check passes for a new column while leaving live `analytics.events` untouched |
| `04_metadata_table_lifecycle.sql` | Metadata | Duplicate `CREATE TABLE analytics.events` and truly missing `analytics.no_such_table` blockers without false `case_mismatch` hints |
| `05_metadata_casing_errors.sql` | Metadata | Intentional casing errors across column (`eventid`/`tenantname`), table (`EVENTS`), database (`Analytics`), cluster (`Prod_Cluster`), and Distributed local table (`EVENTS`), proving explicit `case_mismatch_candidates` diagnostics from `system.*` |
| `06_metadata_exact_case_controls.sql` | Metadata | Exact case sensitivity control: `ADD COLUMN EventID` is blocked as duplicate while `ADD COLUMN eventid` is not |
| `07_metadata_cluster_and_distributed_bad.sql` | Metadata | Unknown cluster `ghost_cluster` and missing local table `missing_local` blockers |
| `08_metadata_cluster_and_distributed_ok.sql` | Metadata | Valid `prod_cluster` and existing local table `analytics.events` pass cleanly |
| `09_metadata_schema_inference.sql` | Metadata | Unqualified `audit_log` infers `archive` database from `system.tables` |
| `10_metadata_active_parts.sql` + `active_parts_policy.yaml` | Metadata | Live `system.parts` (`active = 1`) count check fires `ddl.ch.parts.active.max_count` |
| `ordered_dir/001_add_region.sql`, `002_wrong_case_drop.sql` | Metadata | Multi-file `--dir ... --order ordered` migration directory audit |
| `11_query_access_read.sql` | Offline QA | Read-only ClickHouse `SELECT` is `admissible` |
| `12_query_access_write.sql` | Offline QA | ClickHouse `ALTER TABLE ... DELETE` mutation is `rejected` (`not_read_only`) |
