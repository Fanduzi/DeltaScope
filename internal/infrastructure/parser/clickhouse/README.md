# ClickHouse Parser Adapter

`internal/infrastructure/parser/clickhouse` adapts the pure-Go
`github.com/AfterShip/clickhouse-sql-parser` library to DeltaScope's audit and
offline Query Access pipelines.

## Responsibilities

- Parse ClickHouse SQL statements into typed AST nodes (`parser.go`)
- Normalize ClickHouse DDL (`CREATE TABLE`, `ALTER TABLE`, `CREATE MATERIALIZED VIEW`, `CREATE VIEW`, `CREATE/DROP DATABASE`, `DROP`, `TRUNCATE`, `RENAME`, `OPTIMIZE`) and DML/query statements (`DELETE`, `INSERT`, `SELECT`) into `internal/domain/spec` (`extractor*.go`)
- Redact credential-bearing statements (`CREATE USER`, `CREATE NAMED COLLECTION`, `CREATE DICTIONARY`, external credential-bearing table engines/functions)
- Extract offline ClickHouse Query Access facts (`query_access.go`)
