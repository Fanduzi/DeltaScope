# DeltaScope v1.1.0 Release Notes

Release date: 2026-12-19

DeltaScope now audits ClickHouse SQL through the CLI, HTTP API, MCP server, Go SDK, and GitHub Action. The pure-Go parser ships in every build. Offline audits need no connection and never execute the submitted SQL.

## ClickHouse audits

- The `safety`, `standard`, and `strict` presets draw from 48 ClickHouse rules under `ddl.ch.*` and `dml.ch.*`. They check MergeTree sorting and partition keys, materialized views, Distributed tables, mutations, and operations such as `OPTIMIZE TABLE ... FINAL`.
- Audit reports redact SQL for recognized credential-bearing statements, including external table functions and named collections.
- For live metadata checks, explicitly select `--dialect clickhouse` or set `dialect: clickhouse` on the connection. DeltaScope uses `clickhouse-go/v2` over native TCP to read `system.*` tables and check table, column, and cluster names and active part counts.

## Query Access

The CLI, HTTP API, and Go SDK support basic offline ClickHouse Query Access. Identifiers are case-sensitive. Writes are rejected, and unresolved wildcards and external table functions remain indeterminate. Online ClickHouse Query Access is deferred and fails closed. MCP does not expose Query Access.

[ClickHouse dialect decision](../decisions/2026-12-18-clickhouse-dialect-foundation.md)
