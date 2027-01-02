# Use DeltaScope MCP

DeltaScope ships `deltascope-mcp` as the canonical MCP stdio server. For day-one onboarding, the recommended launcher is `npx -y --prefer-online @fanduzi/deltascope-mcp@latest`.

Use the launcher when you want a copy-and-use setup. Use the native binary when you need a fixed local executable or a custom `-connections-path`.

## Requirements

- Node.js 24 or newer for the npm launcher
- supported native targets: `darwin` or `linux`, `amd64` or `arm64`
- launcher downloads stream the archive directly to disk while computing SHA-256, verify the digest against official DeltaScope release checksums before extracting, and extract only `deltascope-mcp` on demand (compatible with both `<= v1.2.1` standalone binaries and `>= v1.3.0` multi-call archives where `deltascope-mcp` is a relative symlink to `deltascope`, strictly allowlisting only the `deltascope` target)

## What The Server Exposes

DeltaScope MCP exposes four official tools:

- `audit_sql`
- `describe_rule` — full body of one shipped rule
- `list_rules` — compact catalog rows (`rule_id`, `level`, `dialect`, `kind`, `summary`) with optional filters (`query`, `dialect`, `level`, `kind`, `category`, `preset`) and pagination (`limit`, `offset`)
- `get_capabilities`

`audit_sql` puts a compact finding summary in `content[0].text`: verdict, counts, each `[level] rule_id: message`, and the suggestion when present. The full result stays in `structuredContent`. The text is not a second JSON copy of that object and does not dump skipped rules or echo the audited SQL. `audit_sql` also accepts an optional `migration_format` (`"auto"`, `"none"`, `"goose"`, or `"dbmate"`, default `"auto"`) so single-file Goose and dbmate migrations audit only the forward `Up` section while keeping exact 1-based physical line numbers.

`list_rules` is the catalog index. Filter by `dialect` (`mysql`, `tidb`, `postgresql`, `clickhouse`, `common`), `level` (`blocker`, `warning`, `notice`), `kind` (`ddl`, `dml`), `category` (substring), `preset` (`safety`, `standard`, `strict`), or `query`, and paginate with `limit` / `offset` to keep agent context small (`structuredContent` reports `count`, `total`, `has_more`, and echoed active filters; calling `list_rules` with `{}` remains 100% backward-compatible and returns the full Rule Catalog). Use `describe_rule` when you need why / risk / suggestion / examples for one `rule_id`. The text-only `content[0].text` surface is a compact table, not a second JSON copy of `structuredContent`.

## Discovery Files

These files list the existing stdio server. They do not change audit behavior.

- Repo-root [`.mcp.json`](../../.mcp.json) is the stdio launcher config (`npx -y --prefer-online @fanduzi/deltascope-mcp@latest`) for catalogs that auto-detect a repo-root MCP config.
- [`server.json`](../../server.json) is official MCP Registry metadata for namespace `io.github.Fanduzi/deltascope`. The npm ownership marker is `mcpName` in [`packages/deltascope-mcp/package.json`](../../packages/deltascope-mcp/package.json). Listing on the official registry still requires a separate `mcp-publisher` publish after that marker is present on the published npm package.

## Claude Code

Add the server with the recommended launcher:

```bash
claude mcp add --scope user deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
```

## Codex

Add the same launcher through Codex:

```bash
codex mcp add deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
```

## Generic Stdio TOML

If your MCP client wants raw stdio configuration, point `command` at the launcher:

```toml
[mcp_servers.deltascope]
command = "npx"
args = ["-y", "--prefer-online", "@fanduzi/deltascope-mcp@latest"]
startup_timeout_sec = 20
```

Some clients use a different table name. Keep the same `command` and `args` values and map them into that client's stdio server section.

## Native Binary

If you already installed the release archive or used the repository installer, you can run the native binary directly:

```toml
[mcp_servers.deltascope]
command = "deltascope-mcp"
args = []
startup_timeout_sec = 20
```

If you need a custom `connections.yaml` path, use the native binary and pass the existing flag:

```toml
[mcp_servers.deltascope]
command = "deltascope-mcp"
args = ["-connections-path", "/path/to/connections.yaml"]
startup_timeout_sec = 20
```

In `v1.3.0+` multi-call archives, `deltascope-mcp` is a relative symlink to `deltascope`. You can also invoke `deltascope mcp` directly (for example `command = "deltascope"`, `args = ["mcp", "-connections-path", "/path/to/connections.yaml"]`). If unpacking an archive manually without `install.sh`, keep `deltascope` alongside `deltascope-mcp` or copy with `cp -L`.

## Proxy Setup

The npm launcher currently uses Node's `fetch()` to download the DeltaScope release archive. In proxy-restricted networks, set the normal proxy variables and enable Node's environment-proxy support:

```bash
export HTTP_PROXY=http://127.0.0.1:7891
export HTTPS_PROXY=http://127.0.0.1:7891
export NODE_USE_ENV_PROXY=1
```

If the launcher still cannot reach GitHub, retry with the native binary path after installing the release archive manually.

If you need a release mirror, you can override only the archive base URL while still verifying the archive against the official GitHub checksums:

```bash
export DELTASCOPE_MCP_BASE_URL=https://mirror.example.com/deltascope/releases/download
```

## Direct Connection

Use direct connection when the client can send metadata inline with the request and you do not want a saved profile.

```json
{
  "sql": "delete from users where id = 1",
  "connection": {
    "host": "127.0.0.1",
    "port": 3306,
    "user": "deltascope",
    "schema": "app",
    "dialect": "mysql",
    "password_env": "DELTASCOPE_PASSWORD"
  }
}
```

### PostgreSQL Direct Connection (with Cloud TLS)

```json
{
  "sql": "delete from users where id = 1",
  "connection": {
    "host": "pg.example.com",
    "port": 5432,
    "user": "deltascope",
    "database": "app",
    "schema": "public",
    "dialect": "postgresql",
    "tls_mode": "enabled",
    "tls_ca_file": "/etc/ssl/certs/pg-ca.pem",
    "password_env": "DELTASCOPE_PASSWORD"
  }
}
```

Notes:

- `connection` and `connection_ref` are mutually exclusive.
- If both `dialect` and `connection.dialect` are present, the top-level `dialect` wins.
- Use direct connection for one-off audits or when the MCP client already knows the live target details.
- **PostgreSQL requires `dialect: "postgresql"`** — unlike MySQL/TiDB, the dialect is not auto-detected. Always include it explicitly in the connection block or as a top-level field.
- **Cloud TLS (`tls_mode`, `tls_ca_file`):** supported across MySQL, TiDB, PostgreSQL, and ClickHouse for both inline `connection` and `connections.yaml` profiles. `tls_mode` accepts `"disabled"` (default) or `"enabled"` (strict hostname and CA verification; insecure/skip-verify modes are never allowed). `tls_mode: "enabled"` requires `host` and `user` and cannot be combined with `socket`. `tls_ca_file` requires `tls_mode: "enabled"` and must point to a readable regular PEM file (`<= 1 MiB`).

## `connection_ref`

Use `connection_ref` when you want reusable named connection profiles.

```json
{
  "sql": "delete from users where id = 1",
  "connection_ref": "prod_readonly"
}
```

By default, `deltascope-mcp` reads `~/.config/deltascope/connections.yaml`. The native `-connections-path` flag overrides that path.

Expected file shape:

```yaml
connections:
  prod_readonly:
    host: 10.0.0.12
    port: 3306
    user: audit_bot
    schema: app
    dialect: mysql
    password_env: PROD_DB_PASSWORD
  pg_readonly:
    host: pg.example.com
    port: 5432
    user: audit_bot
    database: app
    schema: public
    dialect: postgresql
    tls_mode: enabled
    tls_ca_file: /etc/ssl/certs/pg-ca.pem
    password_env: PG_DB_PASSWORD
```

Use `connection_ref` when:

- several clients should share the same saved profile
- you want to keep host, user, database, schema, and secret lookup out of the request body
- you need a stable name that can be reused across agent runs

## Common Errors

The audit tool returns the same client-safe message in the text and structured error response. It omits driver diagnostics, database endpoints, credentials, and local config paths.

| Code | Meaning | Usual fix |
| --- | --- | --- |
| `bad_request` | The request shape is invalid or missing required fields (including invalid `list_rules` filters or negative `limit`/`offset`). | Check the tool input JSON and field names. |
| `connection_invalid` | The inline `connection` block or referenced connection profile is invalid (including invalid `tls_mode`, `tls_ca_file` without `tls_mode=enabled`, `tls_mode=enabled` with `socket`, unreadable CA file, or invalid PEM). | Check `host`, `user`, `socket`, `dialect`, `tls_mode`, `tls_ca_file`, and the profile contents. |
| `connection_failed` | DeltaScope could not reach the database or complete TLS verification (`TLS hostname mismatch`, `TLS unknown certificate authority`, `TLS server did not offer TLS`, `TLS certificate verification failed`, `TLS handshake failed`, or `connection failed`). | Check network access, socket path, credentials, server SAN/CA certificate chain, and the target database. |
| `config_invalid` | The config file or `connections.yaml` could not be parsed or loaded. | Check file path and YAML syntax. |

If you need the exact client-facing contract, use `get_capabilities` first. It returns the top-level inputs, mutual-exclusion rules, and the stable error codes the server advertises.
