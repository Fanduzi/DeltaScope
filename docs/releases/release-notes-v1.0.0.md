# DeltaScope v1.0.0 Release Notes

Release date: 2026-12-05

## Summary

v1.0.0 is the first stable DeltaScope release. It follows M1 and M2 in v0.520.0 and M3 in v0.521.0. The 1.0 milestone fixes issues found in real SQL migrations, settles the public Go SDK and transport contracts, and updates the reference docs and landing page.

Static analysis only; not SQL execution or authorization.

## Real-World Migration Fixes (R1–R5)

We ran ordered audits with the `safety` preset against migrations from BinlogServer, ControlHub, Umami, Listmonk, Bytebase, and Mattermost.

- **R1, PostgreSQL DML joins.** `UPDATE ... FROM` and `DELETE ... USING` now accept `WHERE` join conditions that link the Mutation Target to a source. Explicit `CROSS JOIN` without a join condition and source-only Cartesian filters still trigger `dml.join.on.require`.
- **R2, PostgreSQL reserved keywords.** Identifier rules use the PostgreSQL 17 reserved-keyword set from `kwlist.h`. Names such as `key`, `database`, `release`, and `trigger` no longer trigger PostgreSQL findings based on the MySQL/TiDB list.
- **R3, PostgreSQL transaction and session wrappers.** `BEGIN`, `START TRANSACTION`, `COMMIT`, `SAVEPOINT`, `RELEASE`, and ordinary session `SET`/`RESET` preserve Prospective Schema State. `ROLLBACK` and `ROLLBACK TO SAVEPOINT` invalidate that state. `SET`/`RESET search_path` and `RESET ALL` also make schema resolution uncertain. `SET ROLE`, `SET SESSION AUTHORIZATION`, `SET session_replication_role`, prepared transactions, and `DO $$` still report explicit `Unsupported` entries such as `do_block`.
- **R4, MySQL 8.0 collations.** The column collation allowlist now includes `utf8mb4_unicode_ci`, `utf8mb4_0900_ai_ci`, and `utf8mb4_0900_bin`. `safety` and `standard` disable column charset and collation allowlist and match checks, in line with their table-level policy. `strict` keeps those checks enabled.
- **R5, MySQL/TiDB inline `UNIQUE`.** Plain column `UNIQUE` in `CREATE TABLE` now produces an unnamed unique index fact. Inline `UNIQUE` on a column changed or added by `ALTER TABLE` and TiDB inline `UNIQUE GLOBAL` still report `Unsupported`.

## Public SDK and Transport Contracts

- `pkg/deltascope` exports `UnsupportedDetail`, `Diagnostic`, `Statement`, `ImpactEstimate`, and `PlacementPolicyFact` so callers can name the types in public result and provider signatures. The constructor that accepts a transport's Observed Server Identity, `NewOnlineQueryAccessSessionFromIdentifiedConn`, moves behind an internal bridge.
- HTTP and MCP now forward `PlacementPolicyProvider` using `deltascope.Dialect` and forward `MySQLResourceGroupFactsProvider`. Compile-time assertions check both interfaces.
- CLI JSON discovery for `config status`, `rules list`, and `rules explain` reports the resolved version. The CLI, HTTP, and MCP capabilities payloads describe the shipped formats, result fields, and error codes. The CLI help for `--deployment-evidence-file` now documents the required `target` field.
- The release consistency checker runs release-sequence, no-overclaim, and no-leak checks for every release version.

## Documentation and Landing Page

The Go SDK, HTTP API, and CLI references describe the 1.0 contracts. The landing page updates its examples and rule descriptions, drops unused translation keys, and links to the latest bilingual release notes. All ten search-focused pages report `v1.0.0`. [Go SDK](../reference/library.md) · [HTTP API](../reference/http-api.md) · [CLI](../reference/cli.md)

## Compatibility and Maintenance

- **Breaking change for 0.x callers.** The deprecated `PostgreSQLQueryAccessSession` and `MySQLTiDBQueryAccessSession` types, their constructors and analyzers, six legacy error sentinels, and the unused `ErrQueryAccessUnsupportedDialect` are removed. Migrate to `OnlineQueryAccessSession` with `NewOnlineQueryAccessSessionFromConn` and `AnalyzeOnlineQueryAccessWithSession`. Check `ErrOnlineQueryAccess*` sentinels, including `ErrOnlineQueryAccessSessionUnavailable` for a session initialization failure. [Online Query Access SDK](../reference/library.md)
- **Compatibility within v1.x.** The core audit engine and public contracts follow SemVer, including `pkg/deltascope`, CLI flags and JSON output, YAML `preset` + `overrides`, Inline Suppression, and the HTTP and MCP interfaces.
- **Maintenance.** Future work focuses on fixes tracked in issues and updates for upstream database major versions. PostgreSQL 18 is on passive watch until `pg_query_go` ships `libpg_query` 18 support. Five parser-upgrade candidates remain recorded as parser errors. [#149](https://github.com/Fanduzi/DeltaScope/issues/149)

## Verification

- `make test`, `make pg-unit-test-gates`, and `npm test --prefix packages/deltascope-mcp` passed. The launcher suite passed all 20 tests.
- The release version, docs example, verification hygiene, landing lint, and whitespace checks passed.
- The landing page has 157 translated elements with complete English and Chinese coverage, identical key sets, no unused keys, and no placeholder links. All five localized release links switch correctly in both directions.

The decision records list the regression tests for R1–R5 and metadata forwarding.

### Decision Records

- [v1.0.0 engine dogfooding fixes (R1–R5)](../decisions/2026-12-05-v1-engine-dogfooding-fixes.md)
- [v1.0.0 public SDK, transport parity, and release checks](../decisions/2026-12-05-v1-sdk-contract-closure.md)
