# deltascope Command Module

Multi-call process entrypoint for `deltascope` CLI, HTTP server (`deltascope-server` / `deltascope server`), and MCP stdio server (`deltascope-mcp` / `deltascope mcp`).

## Files

| File | Responsibility |
|------|---------------|
| main.go | Dispatches `os.Args[0]` basename (`deltascope-mcp`, `deltascope-server`) and explicit leading subcommands (`mcp`, `server`) to `internal/interfaces/{mcp,http}.Run`, falling through to `internal/interfaces/cli.Execute` for all other invocations |
| main_multicall_test.go | Verifies multi-call argv0/subcommand dispatch, real OS symlinks (`deltascope-mcp`, `deltascope-server`, custom `ds`), version output contracts, flag forwarding, MCP stdio handshake, and HTTP `/version` + graceful shutdown |
| main_e2e_postgresql_query_access_test.go | Verifies Docker-backed PG17 COUNT(1) query-access behavior through the CLI surface, including foreign-table negative coverage that must remain fail-closed |

## Exports

- No exported Go API; this directory builds the executable entrypoint.

## Notes

- `deltascope --version` prints the build version for scripts. Release ldflags print the tag; source builds print Go module or VCS information.
- `deltascope version` prints the ASCII logo plus the same build version for humans.
- The command surface includes `audit`, `rules list`/`rules explain`, `config init`/`lint`/`show-default`/`status`, `ddl-coverage`, `query-access`, `capabilities`, `version`, plus multi-call `server` and `mcp` subcommands.
- `deltascope audit` supports offline and metadata-aware runs with MySQL-style connection flags and repeatable `--output-file <format>=<path>`.
- `main_e2e_postgresql_query_access_test.go` is retained as CLI real-route evidence; semantic shape breadth belongs to the unified SDK suite.

## Dependencies
- Upstream: shell users, release packaging tooling
- Downstream: `internal/interfaces/cli`, `internal/interfaces/http`, `internal/interfaces/mcp`, `pkg/deltascope`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
