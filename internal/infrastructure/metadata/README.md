# Metadata Infrastructure Module

Infrastructure adapters for optional metadata-aware auditing.

## Files

| File | Responsibility |
|------|---------------|
| mysql/ | MySQL-protocol metadata providers for MySQL and TiDB |
| postgresql/ | PostgreSQL metadata provider over `database/sql` using pgx stdlib |
| clickhouse/ | Read-only ClickHouse metadata provider over native TCP using `clickhouse-go/v2` (`system.*` catalogs) |

## Exports

- No package-level exports; concrete providers live in submodules.

## Dependencies
- Upstream: `internal/application/audit`
- Downstream: `internal/infrastructure/metadata/mysql`, `internal/infrastructure/metadata/postgresql`, `internal/infrastructure/metadata/clickhouse`, `database/sql`, `github.com/go-sql-driver/mysql`, `github.com/jackc/pgx/v5/stdlib`, `github.com/ClickHouse/clickhouse-go/v2`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
