# DeltaScope v1.3.1 Release Notes

Release date: 2027-01-02

DeltaScope v1.3.1 is a focused patch release that aligns Official MCP Registry discovery metadata (`server.json` and `@fanduzi/deltascope-mcp`'s `mcpName`) with Official MCP Registry validation and namespace ownership rules. No audit rules, parser behavior, CLI flags, HTTP endpoints, or MCP tool schemas changed.

## Official MCP Registry Metadata Fixes

- Updated the Official MCP Registry namespace in `server.json` (`name`) and `packages/deltascope-mcp/package.json` (`mcpName`) from lowercase `io.github.fanduzi/deltascope` to exact-case `io.github.Fanduzi/deltascope` to match GitHub user namespace authorization (`io.github.Fanduzi/*`) on `registry.modelcontextprotocol.io`.
- Shortened `server.json` `description` from 101 characters to 79 characters (`Offline-first SQL audit MCP server for MySQL, TiDB, PostgreSQL, and ClickHouse.`) to satisfy the Official MCP Registry `<= 100` character schema limit.
- Added automated regression guards for exact-case `server.json` `name` (`io.github.Fanduzi/deltascope`) and `1..100` character `description` length in `scripts/verify_release_version_surfaces.sh` and `scripts/verify_docs_examples.py` (with unit tests in `scripts/test_verify_docs_examples.py`), and recorded the amended namespace decision in `docs/decisions/2026-08-18-mcp-registry-discovery.md`.

Because npm package versions are immutable and `@fanduzi/deltascope-mcp@1.3.0` shipped with lowercase `mcpName` while the launcher resolves GitHub Release tag `v<version>` directly from `package.json`, `v1.3.1` ships matching GitHub Release archives and npm package `1.3.1`.

[MCP Registry discovery metadata decision](../decisions/2026-08-18-mcp-registry-discovery.md)
