# DeltaScope v1.3.0 Release Notes

Release date: 2027-01-02

DeltaScope v1.3.0 cuts release archive sizes by over 80% with a stripped multi-call binary and relative symlinks, consolidates the GitHub Action into a single CLI pass with automatic tag pinning, caching, SARIF output, and config linting, and upgrades MCP with four-dialect cloud TLS, `list_rules` filtering and pagination, and streaming SHA-256 launcher extraction. Offline audits still require no database connection and never execute submitted SQL.

## Multi-Call distribution slimming

- Official release archives now ship one stripped (`-s -w -trimpath`) `deltascope` binary alongside relative symlinks `deltascope-server -> deltascope` and `deltascope-mcp -> deltascope`, shrinking `darwin/arm64` archives from `85.41 MiB` to `16.53 MiB` (-80.6%) and `linux/amd64` archives to `18.17 MiB` (`GLIBC_2.17` verified) while keeping the exact 9-asset release contract unchanged.
- In addition to argv0 symlink dispatch, explicit `deltascope server ...` and `deltascope mcp ...` subcommands forward native flags verbatim. Thin `cmd/deltascope-server` and `cmd/deltascope-mcp` entrypoints remain intact for standalone `go run` and `go install`.
- `install.sh` requires `readlink`, deduplicates multi-binary installs via relative symlinks when `deltascope` is included, dereference-copies standalone subset installs such as `DELTASCOPE_BINARIES="deltascope-mcp"`, and fails closed on unexpected or chained symlinks. When unpacking an archive manually without `install.sh`, keep all three files in the same directory, copy with `cp -L`, or invoke `deltascope server` / `deltascope mcp` directly so relative symlinks do not break.

## CLI `--output-file` and single-pass GitHub Action

- `deltascope audit` adds repeatable `--output-file <format>=<path>` across all six formats (`markdown`, `json`, `github-actions`, `github-summary`, `sarif`, `gitlab-codequality`). Targets are validated fail-closed before reading SQL or connecting, render independently of `--quiet`, write atomically, emit valid empty reports on `--git-diff` zero-changed runs, and write no files when no renderable result is produced. SARIF 2.1.0 output now populates `tool.driver.version` from the CLI version.
- `Fanduzi/DeltaScope@v1.3.0` runs one batch CLI invocation in both `ordered`/`git-diff` (`3× -> 1×`) and `independent` (`3N× -> 1×`) modes. `inputs.version` now defaults to empty (`''`) so pinned `@vX.Y.Z` tags resolve directly from `github.action_ref` with zero GitHub API calls (falling back to authenticated API lookup and public 302 redirect for non-semver refs).
- The Action caches verified binaries in `RUNNER_TOOL_CACHE` with zero external `uses:` dependencies, adds `sarif-file` input/output (writing a minimal valid empty SARIF file on zero matches), and adds `config-lint` (`false` | `true` | `strict`) pre-audit validation. **Compatibility note:** `action.yml >= v1.3.0` relies on CLI `--output-file` and is incompatible with an explicit `version: <= v1.2.1` input (CLI exit `2`); pair it with CLI `>= v1.3.0` or leave `version` empty for automatic tag matching.

## MCP cloud TLS, `list_rules` filtering, and streaming launcher

- Inline `connection` inputs and `connections.yaml` (`connection_ref`) profiles now accept `tls_mode` (`disabled` | `enabled`) and `tls_ca_file` routed through shared `connresolve.Resolve` across MySQL, TiDB, PostgreSQL, and ClickHouse. Hostname and CA verification stay strictly enforced (no `skip-verify`), CA reads require regular files capped at `1 MiB`, `get_capabilities` advertises both fields, and validation/handshake errors map to bounded no-leak messages.
- `list_rules` adds optional filters (`dialect`, `level`, `kind`, `category`, `preset`, alongside `query`) and pagination (`limit`, `offset`, returning `total` and `has_more`), reducing typical single-call payloads from `197.7 KiB` (662 rules) to `5.6–20.4 KiB` while keeping parameterless `{}` calls 100% backward-compatible.
- `@fanduzi/deltascope-mcp` streams release archives directly to disk while computing SHA-256 and extracts only `deltascope-mcp` on demand, supporting both `<= v1.2.1` standalone binaries and `>= v1.3.0` multi-call symlinks targeting regular file `deltascope`. Node.js `>= 24` remains required.

[Distribution slimming, single-pass Action, and MCP upgrade decision](../decisions/2027-01-01-v1-3-0-distribution-action-and-mcp-upgrade.md)
