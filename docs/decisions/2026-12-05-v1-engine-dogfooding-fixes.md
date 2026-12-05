# Decision: v1.0.0 Pre-Freeze Engine Dogfooding Fixes (R1–R5)

- Date: 2026-12-05
- Status: Accepted
- Scope: `v1.0.0` readiness Packet 1 (PostgreSQL DML joins, PostgreSQL reserved-keyword isolation, PostgreSQL transaction/session control, MySQL 8 column charset/collation alignment, MySQL/TiDB inline column `UNIQUE` graduation)

## Context

Pre-`v1.0.0` dogfooding against six real-world MySQL and PostgreSQL migration corpora (BinlogServer, ControlHub, Umami, Listmonk, Bytebase, Mattermost) uncovered five concrete false-positive or coverage-gap defects under `--preset safety` and `--order ordered`:

1. **PostgreSQL `UPDATE ... FROM` / `DELETE ... USING` (`dml.join.on.require`)**: `internal/infrastructure/parser/postgresql/extractor_dml.go` set `HasJoin: true` whenever `FromClause`/`UsingClause` was present while leaving `HasJoinOn: false`. Every standard PostgreSQL multi-table `UPDATE ... FROM ... WHERE` and `DELETE ... USING ... WHERE` triggered a `dml.join.on.require` blocker demanding an `ON` clause that PostgreSQL syntax does not permit.
2. **PostgreSQL reserved-keyword bleed from MySQL/TiDB**: `internal/domain/rule/ddl/identifier_rules.go` checked the TiDB/MySQL reserved-keyword set before checking `postgreSQLReservedKeywords`, causing PostgreSQL unreserved keywords (`key`, `database`, `release`, `trigger`, `show`, `range`) to trigger `ddl.{table,column,index}.name.keyword.forbid` blockers on PostgreSQL.
3. **PostgreSQL transaction and session-parameter wrappers**: While MySQL/TiDB already exempted `BEGIN`/`COMMIT`/`ROLLBACK`/session `SET`, PostgreSQL fell through to `unsupported` (`feature: "unknown"`, `"postgresql statement type is not in the approved v1 subset"`) for standard migration wrappers (`BEGIN; SET lock_timeout = '2s'; ... COMMIT;`), and reported `DO $$ ... $$` with `feature: "unknown"`.
4. **MySQL 8 column charset/collation defaults and preset drift**: `ddl.column.collation.allowlist` omitted MySQL 8.0's default `utf8mb4_0900_ai_ci`, `utf8mb4_0900_bin`, and `utf8mb4_unicode_ci`; meanwhile `standard` and `safety` presets disabled table-level `ddl.table.charset.allowlist` while leaving column-level charset/collation allowlists and pair-coherence rules enabled as blockers.
5. **MySQL/TiDB `CREATE TABLE` inline column `UNIQUE`**: `email VARCHAR(255) NOT NULL UNIQUE` remained an unextracted column option (`create_table.column.unique`), marking ordinary `CREATE TABLE` migrations `coverage.status=incomplete` even though table-level `UNIQUE (email)` was already modeled.

## Decision

1. **PostgreSQL DML join condition extraction (R1)**:
   - Keep `HasJoin: true` (and `IsSingleTable: false`, `PredicateShape: PredicateShapeJoin`) for PostgreSQL `UPDATE ... FROM` and `DELETE ... USING`.
   - Set `HasJoinOn: true` only when (a) every explicit `JoinExpr` inside `FromClause`/`UsingClause` carries a join condition (`Quals`, `UsingClause`, or `IsNatural`), and (b) `WHERE` links the mutation target to the `FROM`/`USING` sources (rejecting missing `WHERE` and source-only filters such as `DELETE FROM accounts a USING purge_flags f WHERE f.enabled` that would otherwise admit an all-row Cartesian mutation).
2. **Dialect-isolated PostgreSQL reserved keywords (R2)**:
   - Populate `internal/domain/rule/ddl/pg_keywords.go` with the exact 78 PostgreSQL 17 `RESERVED_KEYWORD` entries from PostgreSQL's `parser/kwlist.h` (as vendored in `pg_query_go/v6`).
   - Make `isReservedKeyword` check only `postgreSQLReservedKeywords` for `spec.DialectPostgreSQL` and only TiDB/MySQL `reservedKeywords` for MySQL/TiDB.
3. **PostgreSQL transaction and session-control statements (R3)**:
   - Exempt PostgreSQL `TransactionStmt` (`BEGIN`, `START TRANSACTION`, `COMMIT`, `SAVEPOINT`, `RELEASE SAVEPOINT`, `ROLLBACK`, `ROLLBACK TO SAVEPOINT`) and session `VariableSetStmt` (`SET`/`RESET` except `SET ROLE` and `SET SESSION AUTHORIZATION`) from `unsupported`, mirroring MySQL/TiDB parity.
   - Preserve fail-closed `Prospective Schema State` and live constraint-metadata honesty via a non-serialized internal `spec.PGSessionControl` marker (`json:"-"`): `BEGIN`/`START TRANSACTION`/`COMMIT`/`SAVEPOINT`/`RELEASE` and non-`search_path` session `SET` statements preserve prospective state; `ROLLBACK`/`ROLLBACK TO SAVEPOINT` call `contaminateAll()`; `SET/RESET search_path` and `RESET ALL` call `contaminateSearchPath()`.
   - Keep `PREPARE TRANSACTION` / `COMMIT PREPARED` / `ROLLBACK PREPARED` (`transaction_prepared`), `SET ROLE` (`set_role`), `SET SESSION AUTHORIZATION` (`set_session_authorization`), `SET session_replication_role` (`set_session_replication_role`, which can suppress trigger/FK enforcement), and `DO $$ ... $$` (`do_block`) explicitly unsupported with bounded feature names and clean `"not covered by audited semantics"` reason text.
4. **MySQL 8 column collation defaults and preset parity (R4)**:
   - Expand default `ddl.column.collation.allowlist` values to include `utf8mb4_unicode_ci`, `utf8mb4_0900_ai_ci`, and `utf8mb4_0900_bin`.
   - Disable `ddl.column.charset.allowlist`, `ddl.column.collation.allowlist`, and `ddl.column.charset_collation.match.require` in `standard` (and therefore `safety`), matching `ddl.table.charset.allowlist` and `ddl.table.collation.allowlist`, while keeping them enabled in `strict`/`Default()`.
5. **Graduate MySQL/TiDB `CREATE TABLE` column-level inline `UNIQUE` (R5)**:
   - Model plain `ast.ColumnOptionUniqKey` (non-`GLOBAL`) in `CREATE TABLE` as an unnamed unique index `spec.Index{Name: "", Kind: spec.IndexKindUnique, Columns: []string{column.Name}}` on `ddl.Indexes`, matching table-level unnamed `UNIQUE (col)` and flowing through `spec.StoredIndexNames` and existing index/naming/duplicate/key-length rules.
   - Keep `ALTER TABLE ... ADD/MODIFY/CHANGE COLUMN ... UNIQUE` fail-closed (`alter_table.*.column.unique`) and keep TiDB's `UNIQUE GLOBAL` (`option.StrValue == "Global"`) as the bounded unextracted option `create_table.column.unique_global` (`UnsupportedVendorBoundaryReason` on MySQL, `UnsupportedUnauditedReason` on TiDB).

## Public Contract & Deferred Scope

- **Zero public JSON schema changes**: `PGSessionControl` uses `json:"-"`.
- **No silent downgrades**: `ROLLBACK`, `SET search_path`, `RESET ALL`, `SET ROLE`, `SET SESSION AUTHORIZATION`, two-phase commit (`PREPARE TRANSACTION`), `DO $$`, and `UNIQUE GLOBAL` remain strictly fail-closed.
- **Deferred**: Goose single-file `-- +goose Up` / `-- +goose Down` splitting remains a caller/workflow concern rather than a parser rewrite; PL/pgSQL `DO $$` block execution semantics remain intentionally unaudited (`do_block`).

## Verification

- `internal/infrastructure/parser/postgresql/extractor_dml_postgresql_tag_test.go` (`TestExtractDMLJoinCondition`)
- `internal/domain/rule/ddl/identifier_rules_test.go` (`TestIdentifierKeywordRuleSeparatesPostgreSQLFromMySQLKeywords`)
- `internal/infrastructure/parser/postgresql/parser_basic_postgresql_tag_test.go` (`TestParserHandlesPGTransactionAndSessionStatements`)
- `internal/application/audit/pg_prospective_state_postgresql_tag_test.go` (`v1.0.0 transaction and session SET control preserve or contaminate prospectively`)
- `internal/domain/policy/presets_test.go`
- `internal/application/audit/coverage_t03_test.go` (`TestAuditSQLMySQLInlineUniqueGraduated`)
- `testdata/ddl-golden/T03.json`
- SQL corpus fixtures under `testdata/sql-corpus/{postgresql,mysql}/`
