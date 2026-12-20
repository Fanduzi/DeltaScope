# ClickHouse Metadata Provider

`internal/infrastructure/metadata/clickhouse` implements read-only live metadata
retrieval over ClickHouse using `github.com/ClickHouse/clickhouse-go/v2` native
TCP (default port `9000`, strict TLS verification when enabled).

## Read-Only System Tables Queried

- `SELECT version()` — observed server version identity (framed internally as `ClickHouse <version>`)
- `system.clusters` — known cluster names for `ON CLUSTER` / `Distributed` validation
- `system.databases` — database engine (`Atomic`, `Ordinary`, `Replicated`)
- `system.tables` — table existence, engine, sorting/primary/partition keys, row/byte stats, and read-only case-insensitive match candidates (`lower(name) = lower(?)` within the same database) when an exact case-sensitive table lookup returns no rows
- `system.columns` — exact case-sensitive column names, types, defaults, comments, codecs
- `system.parts` — active part counts (`active = 1`) for part-explosion warnings
