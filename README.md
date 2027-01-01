<div align="center">

# DeltaScope

[![Release](https://img.shields.io/github/v/release/Fanduzi/DeltaScope?display_name=tag)](https://github.com/Fanduzi/DeltaScope/releases)
![Platform](https://img.shields.io/badge/platform-darwin%20%7C%20linux-blue)
![Go Version](https://img.shields.io/badge/go-1.26.1-00ADD8?logo=go)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

[![English](https://img.shields.io/badge/docs-English-blue)](README.md) [![简体中文](https://img.shields.io/badge/docs-简体中文-yellow)](README_ZH.md)

[![Changelog](https://img.shields.io/badge/Changelog-informational)](CHANGELOG.md) [![Security](https://img.shields.io/badge/Security-important)](SECURITY.md) [![License](https://img.shields.io/badge/License-blue)](LICENSE) [![Release Notes](https://img.shields.io/badge/Release_Notes-success)](docs/releases/README.md)
</div>

SQL audit for MySQL, TiDB, PostgreSQL, and ClickHouse — works offline, or connect to the database for metadata-aware review.

<div align="center">
<table>
  <tr>
    <td align="center" valign="top" width="33%">
      <p><strong>MySQL DML</strong></p>
      <img src="docs/assets/deltascope-audit.gif" alt="deltascope audit --sql &quot;delete from users&quot; returns Verdict reject and blocker dml.where.require">
      <p><code>delete from users</code></p>
    </td>
    <td align="center" valign="top" width="33%">
      <p><strong>MySQL DDL</strong></p>
      <img src="docs/assets/deltascope-audit-ddl.gif" alt="deltascope audit --sql &quot;alter table users drop column email&quot; returns Verdict pass and notice ddl.alter.drop_column.notice">
      <p><code>alter table users drop column email</code></p>
    </td>
    <td align="center" valign="top" width="33%">
      <p><strong>PostgreSQL</strong></p>
      <img src="docs/assets/deltascope-audit-pg.gif" alt="deltascope audit --dialect postgresql --sql &quot;alter table users drop column email&quot; returns Verdict review and warning ddl.pg.alter.drop_column.advisory">
      <p><code>--dialect postgresql</code><br><code>alter table users drop column email</code></p>
    </td>
  </tr>
</table>
</div>

## Install

The installer requires `sha256sum` or `shasum` and verifies the downloaded archive against the release's published SHA-256 checksum before extracting it.
If GitHub API discovery is unavailable, it falls back to the public latest-release redirect; set `DELTASCOPE_VERSION=vX.Y.Z` to bypass discovery when needed.

```bash
curl -fsSL https://raw.githubusercontent.com/Fanduzi/DeltaScope/main/install.sh | sh
```

macOS can also use Homebrew:

```bash
brew tap Fanduzi/deltascope
brew install --cask deltascope
```

Pin a specific release:

```bash
curl -fsSL https://raw.githubusercontent.com/Fanduzi/DeltaScope/v1.3.0/install.sh | \
  DELTASCOPE_VERSION=v1.3.0 sh
```

For manual downloads on Linux amd64, use the [v1.3.0 archive](https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_linux_amd64.tar.gz) and its [`deltascope_1.3.0_linux_amd64_checksums.txt`](https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_linux_amd64_checksums.txt). All platforms are listed on the [v1.3.0 release page](https://github.com/Fanduzi/DeltaScope/releases/tag/v1.3.0).

### Stability & Maintenance

DeltaScope follows SemVer `v1.x` compatibility for its core audit engine and public contracts: `pkg/deltascope`, CLI flags and JSON output, YAML `preset` + `overrides`, Inline Suppression, and the HTTP and MCP interfaces. Ongoing maintenance focuses on fixes tracked in issues and updates for upstream database major versions. [PostgreSQL 18 tracking (#149)](https://github.com/Fanduzi/DeltaScope/issues/149)

## MCP

The MCP launcher fetches the `deltascope-mcp` binary for your platform. You do not need to install the CLI first. The launcher is `npx -y --prefer-online @fanduzi/deltascope-mcp@latest`.

Example `mcp.json`:

```json
{
  "mcpServers": {
    "deltascope": {
      "command": "npx",
      "args": ["-y", "--prefer-online", "@fanduzi/deltascope-mcp@latest"]
    }
  }
}
```

More install options: [MCP Quick Start](#mcp-quick-start).

## Compared with

| Project | What it is |
|---------|------------|
| [Yearning](https://github.com/cookieY/Yearning) / [SQLE](https://github.com/actiontech/sqle) | Work-order / pre-approval platforms with a UI |
| [sqlfluff](https://github.com/sqlfluff/sqlfluff) | SQL linter and formatter |
| [goInception](https://github.com/hanchuanchuan/goInception) | Chinese audit engine, often used behind [Archery](https://github.com/hhyo/Archery) |
| **DeltaScope** | CLI + CI + MCP. No ticket UI. Works offline, or connect for live metadata. |

## Quick Start

Audit a risky DML statement:

```bash
deltascope audit --sql "delete from users"
```

Example excerpt:

```text
Verdict: reject
Statements: 1
Blockers: 1
Warnings: 0
Notices: 0

Statement 1: DELETE
- [blocker] dml.where.require: UPDATE and DELETE statements must include a WHERE clause
```

Audit a `CREATE TABLE` statement:

```bash
deltascope audit --sql "create table tbl_users (id bigint unsigned not null auto_increment comment 'id', email varchar(255) not null comment 'email', created_at datetime not null default current_timestamp comment 'created', updated_at datetime not null default current_timestamp on update current_timestamp comment 'updated', primary key (id)) comment='users' engine=InnoDB default charset=utf8mb4"
```

Example excerpt:

```text
Verdict: review
Statements: 1
Blockers: 0
Warnings: 1
Notices: 0

Statement 1: CREATE TABLE
- [warning] ddl.column.default.require: column "email" should define a default value
```

Audit a file (single-file Goose `-- +goose Up`/`Down` and dbmate `-- migrate:up`/`down` directives are framed automatically with exact 1-based physical line numbers):

```bash
deltascope audit --file ./migrations/20260328_add_column.sql
```

Audit an ordered migration directory with mixed-width numeric prefixes (`0001_` .. `00061_`), or audit only PR-changed migrations while replaying earlier baseline files for schema context:

```bash
deltascope audit --dir ./migrations --sort numeric --order ordered
deltascope audit --dir ./migrations --sort numeric --order ordered --git-diff origin/main...HEAD
```

Use JSON output for CI or agents:

```bash
deltascope audit \
  --sql "create table tbl_users (id bigint unsigned not null auto_increment comment 'id', email varchar(255) not null comment 'email', created_at datetime not null default current_timestamp comment 'created', updated_at datetime not null default current_timestamp on update current_timestamp comment 'updated', primary key (id)) comment='users' engine=InnoDB default charset=utf8mb4" \
  --format json \
  --fail-on warning
```

Example JSON shape:

```json
{
  "verdict": "review",
  "coverage": {
    "status": "complete"
  },
  "summary": {
    "statements": 1,
    "blockers": 0,
    "warnings": 1,
    "notices": 0
  },
  "statements": [ ... ],
  "context": {
    "mode": "offline",
    "dialect": "mysql",
    "dialect_source": "default"
  }
}
```

### Policy Presets & Starter Config

Pick a built-in baseline instead of hand-editing hundreds of rule blocks:

```bash
deltascope audit --preset safety --file ./migrations/20260328_add_column.sql
deltascope audit --preset standard --file ./migrations/20260328_add_column.sql
```

Generate a starter config from a preset, then override only the fields you need:

```bash
deltascope config init --preset safety > deltascope.yaml
```

```yaml
preset: safety
overrides:
  ddl.table.engine.allowlist:
    enabled: true
  ddl.index.key_length.max_bytes.require:
    level: blocker
```

Omitting both `--preset` and `--config` keeps the shipped `strict` default policy (which in `v0.520.0` removes default false positives from `#152`). Offline audits without a database connection can report `coverage.status=unverified` and `verdict=review` with zero findings while still exiting `0` under `--fail-on blocker`; that is an evidence gap, not a clean bill of health. See [Configuration](docs/reference/config.md) for preset contents and `overrides:` merge rules.

### Audit Contracts & Capabilities

- **Coverage and errors**: `coverage.status` is `complete`, `unverified`, or `incomplete`. Recognized-but-unsupported statements stay in `statements` with `coverage.status=incomplete` and bounded `unsupported` evidence, floor the verdict to at least `review`, and surface through `ErrUnsupportedStatement` (SDK), CLI exit 1, HTTP 400, or MCP `isError=true`. Missing metadata facts produce separate `evidence_gaps` entries with `rule_id`, `reason_code`, and `required_facts`. These entries mark the statement `unverified`, floor the verdict to `review`, and carry warning-equivalent `--fail-on` weight. See [CLI reference](docs/reference/cli.md).
- **Ordered audit quota (MySQL/TiDB)**: at most 1024 top-level normalized statements per request. Later statements stay in the result as `coverage.status=incomplete` with `audit.resource_limit` evidence; this is not a policy rule, and a genuine parser failure still takes precedence. See the [ordered-audit quota contract](docs/reference/audit-capability-matrix.md#ordered-audit-statement-quota-mysqltidb).
- **PostgreSQL Minimal Prospective Schema State**: tracks exact case-sensitive table existence and batch-created ordinary table column names across single-batch and multi-file `--order ordered` audits (online and offline), while staying outside the MySQL/TiDB 1,024-statement quota and `unknown_table_state` gaps and never fabricating live PG17 catalog proof. See [PostgreSQL Minimal Prospective Schema State](docs/reference/audit-capability-matrix.md#postgresql-minimal-prospective-schema-state).
- **Stored-object lifecycle (MySQL/TiDB)**: procedure, function, trigger, and event bodies are analyzed statically but never executed, and defining or dropping an object does not mutate a same-named outer table. See [stored-object lifecycle and outer table state](docs/reference/audit-capability-matrix.md#stored-object-lifecycle-and-outer-table-state-mysqltidb).
- **Version and instance facts**: pass the offline version with `--target-version [v]MAJOR.MINOR.PATCH`; online the observed server identity is authoritative, and the raw banner is never emitted. Missing facts become bounded `evidence_gaps`, never assumed defaults. See [version identity and instance facts](docs/reference/audit-capability-matrix.md#version-identity-and-instance-facts).

Audit a TiDB statement:

```bash
deltascope audit --dialect tidb --sql "alter table users add column email varchar(255) not null"
```

Audit a PostgreSQL `CREATE TABLE` with constraints:

```bash
deltascope audit \
  --dialect postgresql \
  --sql "create table orders (id bigint primary key, user_id bigint references users(id), amount numeric not null check (amount >= 0))"
```

When SQL looks like PostgreSQL but the dialect is set to MySQL, DeltaScope emits an advisory notice without auto-switching:

```bash
deltascope audit --sql "insert into users(id) values (1) returning id;"
```

To audit PostgreSQL SQL explicitly:

```bash
deltascope audit --dialect postgresql --sql "insert into users(id) values (1) returning id;"
```

Generate SARIF output for GitHub Code Scanning:

```bash
deltascope audit --file ./migrations.sql --format sarif > deltascope.sarif
```

Use CI-native output with any dialect:

```bash
deltascope audit --dialect postgresql --file ./migrations/20260409_add_index.sql --format github-actions
```

Write a short review summary to the GitHub Actions run page with `--format github-summary`:

```bash
deltascope audit --file ./migrations.sql --format github-summary --fail-on none >> "$GITHUB_STEP_SUMMARY"
```

Emit multiple formats in a single audit pass with repeatable `--output-file <format>=<path>` (each additional file is written atomically and is unaffected by `--quiet`):

```bash
deltascope audit --file ./migrations.sql \
  --format github-actions \
  --output-file github-summary="$RUNNER_TEMP/deltascope-summary.md" \
  --output-file sarif=deltascope.sarif
```

Audit formats are `markdown` (default), `json`, `github-actions`, `github-summary`, `sarif`, and `gitlab-codequality`.

### GitHub Actions Composite Action

Use the composite action for a single-pass audit with inline annotations, a job summary, optional SARIF 2.1.0 output (`sarif-file`), optional policy config gating (`config-lint: true | strict`), `RUNNER_TOOL_CACHE` binary reuse (zero external `uses:` dependencies), and SHA-256 checksum verification before extraction. Leaving `version` unset automatically matches a pinned `@vX.Y.Z` action tag with zero GitHub API calls.

```yaml
- uses: Fanduzi/deltascope@v1.3.0
  with:
    dialect: postgresql
    preset: safety
    files: migrations/**/*.sql
    order: ordered
    sort: numeric
    git-diff: ${{ github.event.pull_request.base.sha }}...${{ github.sha }}
    sarif-file: deltascope.sarif
```

Set `fetch-depth: 0` on `actions/checkout` when using `git-diff` so the base revision is available locally. The action also accepts `migration-format` (`auto` | `none` | `goose` | `dbmate`, default `auto`), `order` (`independent` | `ordered`), `sort` (`lexical` | `numeric`), `config-lint` (`false` | `true` | `strict`, default `false`), and `sarif-file` (exposed on `outputs.sarif-file` for downstream Code Scanning upload). When `git-diff` or `files` matches zero `.sql` files, the step reports a clean pass, writes a valid empty SARIF document when `sarif-file` is set, and exits `0`.

For a read-only CLI workflow with `config lint --strict`, inline annotations, and a job summary without PR comments, see [docs/examples/github-actions.yml](docs/examples/github-actions.yml).

To enable PR comments in the composite action, grant `pull-requests: write` to the job using the default `${{ github.token }}`. Set `token: ''` to disable comments. For the output formats, see the [CLI reference](docs/reference/cli.md).

For GitLab CI, use `--format gitlab-codequality` and publish `gl-code-quality-report.json` as a Code Quality artifact; see [use-deltascope-in-gitlab-ci.md](docs/recipe/use-deltascope-in-gitlab-ci.md).

Validate a policy config in CI. A clean config prints `Config OK`; a config with only replacement-hazard warnings prints `Config OK with warnings` and exits 0. Add `--strict` to fail on those warnings:

```bash
deltascope config lint --file ./deltascope.yaml --strict
```

Follow up with `deltascope config status` to inspect a single rule's effective ON/OFF state.

## Search-focused pages

- [MySQL DDL audit tool](https://deltascope.pages.dev/en/mysql-ddl-audit-tool) — catch risky MySQL schema changes
- [PostgreSQL DDL audit tool](https://deltascope.pages.dev/en/postgresql-ddl-audit-tool) — review PostgreSQL schema changes and DCL
- [SQL migration risk checker](https://deltascope.pages.dev/en/sql-migration-risk-checker) — CI and AI workflow integration

## Dialects & Release Archives

Every tag publishes archives named `deltascope_<version>_<os>_<arch>.tar.gz` containing a stripped multi-call `deltascope` binary plus relative symlinks `deltascope-server -> deltascope` and `deltascope-mcp -> deltascope` (you can also invoke `deltascope server ...` or `deltascope mcp ...` directly). All archives support MySQL, TiDB, PostgreSQL, and ClickHouse offline audit via `--dialect mysql|tidb|postgresql|clickhouse`. The installer script (which deduplicates multi-binary installs with relative symlinks and dereferences standalone subset installs), Homebrew Cask, and npm MCP launcher all resolve platform-specific archives from GitHub Release assets. If unpacking manually, move all three files together, copy with `cp -L`, or use `install.sh` / `deltascope mcp` so the relative symlinks stay intact. See the [audit capability matrix](docs/reference/audit-capability-matrix.md) for per-dialect coverage and [release notes](docs/releases/README.md) for version-by-version changes.

## DML Impact Estimation

For a selective DML such as `DELETE FROM users WHERE id = 42`, DeltaScope may add an `impact` object to the statement result. The object is conservative by design and reports `estimated_rows`, `estimated_ratio`, `risk_level`, `confidence`, `source`, `reason_codes`, and optional `notes`.

```json
{
  "raw_sql": "DELETE FROM users WHERE id = 42",
  "impact": {
    "estimated_rows": 1,
    "estimated_ratio": 0.0001,
    "risk_level": "low",
    "confidence": "high",
    "source": "metadata",
    "reason_codes": ["pk_equality"],
    "notes": ["refined with table statistics"]
  }
}
```

Offline mode uses SQL shape only. MySQL, TiDB, and PostgreSQL share the bounded single-table `id =` literal/parameter equality heuristic; PostgreSQL `$1` placeholders are supported. Non-equality, `OR`, range, and unrecognized-column predicates remain unknown, while a missing `WHERE` remains a full-table estimate. Metadata-aware mode may refine the estimate with read-only table statistics. A live PostgreSQL `EXPLAIN` estimate remains `source: plan` and overrides the shape estimate. DeltaScope does not execute the DML and does not run `EXPLAIN ANALYZE`.

Audit with live metadata (instance-aware rules):

```bash
deltascope audit \
  --sql "alter table orders add index idx_status (status)" \
  --host 127.0.0.1 --port 3306 --user root --ask-password --database app
```

Metadata-aware audit with an explicit connect timeout (MySQL):

```bash
deltascope audit \
  --sql "alter table users add column email varchar(255)" \
  --dialect mysql \
  --host 127.0.0.1 --port 3306 --user root --ask-password --database app \
  --metadata-connect-timeout 5s
```

Metadata-aware audit with PostgreSQL:

```bash
deltascope audit \
  --sql "alter table orders add column status text not null" \
  --dialect postgresql \
  --host 127.0.0.1 --port 5432 --user root --ask-password \
  --database app --schema public \
  --metadata-connect-timeout 5s
```

Metadata-aware audit over TLS:

```bash
deltascope audit \
  --sql "alter table orders add column status text not null" \
  --dialect postgresql \
  --host pg.example.com --port 5432 --user root --ask-password \
  --tls-mode enabled --tls-ca-file /etc/ssl/certs/pg-ca.pem \
  --database app --schema public --metadata-connect-timeout 5s
```

Stock MySQL 8.4 auto-generated server certificates have no hostname-valid SAN. Supplying the
server's `ca.pem` establishes trust but does not make that certificate valid for `localhost` or an
IP address. For TLS metadata access, use a server certificate with a DNS/IP SAN matching `--host`
and the corresponding trusted CA; DeltaScope keeps hostname verification enabled.

See all shipped rules:

```bash
deltascope rules list
```

## Why DeltaScope

SQL mistakes are cheap to catch before they run and expensive after. DeltaScope gives you one consistent engine across local dev, CI, HTTP service, and MCP so the same policy applies everywhere — no per-tool rule duplication, no dialect surprises.

## Key Features

- Create-table governance across identifiers, comments, primary keys, audit columns, charset/collation, indexes, and table options.
- Alter-table governance for destructive actions, compatibility checks, existence validation, and merge guidance.
- Object-lifecycle checks for MySQL/TiDB views, `DROP TABLE`, `TRUNCATE TABLE`, and database/schema DDL; TiDB `ALTER VIEW` remains a vendor boundary. PostgreSQL retains its separate view rules.
- DML protections for `WHERE`, `LIMIT`, `ORDER BY`, subqueries, join conditions, bulk insert patterns, denylisted objects, and conservative affected-row impact estimation.
- Native line-preserving Goose (`-- +goose Up`/`Down`, `StatementBegin..StatementEnd`) and dbmate (`-- migrate:up`/`down`) migration framing across CLI, Go SDK, HTTP, and MCP, plus `--sort numeric` and `--git-diff` baseline-aware incremental PR auditing on the CLI and GitHub Action.
- Stable product surfaces: `deltascope` CLI, `deltascope-server`, `deltascope-mcp`, and `pkg/deltascope`.
- `deltascope-mcp` is the official MCP stdio server and exposes `audit_sql`, `describe_rule`, `list_rules`, and `get_capabilities`.
- CI outputs preserve source file path and statement-start line numbers for GitHub Actions, SARIF, and GitLab Code Quality formats.

## MCP Quick Start

> **No install required.** The npm launcher fetches and runs the correct `deltascope-mcp` binary for your platform automatically.

Launcher requirements:

- Node.js 24 or newer
- supported native targets: `darwin` or `linux`, `amd64` or `arm64`

Recommended launcher:

```bash
claude mcp add --scope user deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
codex mcp add deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
```

For raw stdio TOML, native `deltascope-mcp`, direct connection, `connection_ref`, proxy setup, and common errors, see [Use DeltaScope MCP](docs/recipe/use-deltascope-mcp.md).

### MCP with runtime config

Run `deltascope-mcp` with runtime config for logging and metadata defaults:

```bash
deltascope-mcp -runtime-config /etc/deltascope/runtime.yaml
```

MCP stdout logging is forbidden to protect the stdio protocol. Runtime config can set `output: file` or `output: stderr`, but not `stdout`.

### MCP named connection with TLS and connect timeout

```yaml
# ~/.config/deltascope/connections.yaml
connections:
  cloud_pg:
    host: pg.example.com
    port: 5432
    user: audit_bot
    password_env: PG_DB_PASSWORD
    database: app
    schema: public
    dialect: postgresql
    tls_mode: enabled
    tls_ca_file: /etc/ssl/certs/pg-ca.pem
    connect_timeout: 5s
```

Both named connections (`connections.yaml`) and inline `connection` inputs accept `connect_timeout`, `tls_mode` (`disabled` default or `enabled` with strict hostname/CA verification), and `tls_ca_file` (requires `tls_mode: enabled`, incompatible with `socket`) across MySQL, TiDB, PostgreSQL, and ClickHouse. Empty or `0s` `connect_timeout` falls back to the runtime config default. `list_rules` also accepts optional filters (`query`, `dialect`, `level`, `kind`, `category`, `preset`) and pagination (`limit`, `offset`) to keep agent context compact while preserving full-catalog output when called with `{}`.

## AI Agent Skill

> **Works in Claude Code, Codex, Cursor, and 40+ AI coding agents.**
> Install once, get inline SQL review in every session.

DeltaScope ships a universal AI agent skill for inline SQL review during AI coding sessions. The skill detects whether DeltaScope is installed locally, calls it to audit your SQL, and surfaces findings with fix suggestions — without leaving your AI coding session.

```bash
# Install via npx skills (Claude Code, Codex, Cursor and 40+ AI agents)
npx skills add Fanduzi/DeltaScope --skill deltascope-review -a claude-code
```

Install globally (available across all projects):

```bash
npx skills add Fanduzi/DeltaScope --skill deltascope-review -a claude-code -g
```

Keep the skill up to date:

```bash
npx skills update
```

Then invoke in any supported AI session:

```
/deltascope-review
```

Paste a SQL snippet or point to a file — the agent audits it with DeltaScope and suggests fixes. See [skills/README.md](skills/README.md) for full setup and usage.

## More Docs

- [Recipes](docs/recipe/README.md)
- [Dev docs](docs/dev/README.md)
- [Reference docs](docs/reference/README.md)
- [Audit SQL with metadata](docs/recipe/audit-sql-with-metadata.md)
- [Review DDL before migration](docs/recipe/review-ddl-before-migration.md)
- [Guard DML in CI](docs/recipe/guard-dml-in-ci.md)
- [Use with AI agents](docs/recipe/use-with-ai-agents.md)
- [Inspect rules and config](docs/recipe/inspect-rules-and-config.md)
- [Troubleshoot metadata-aware audit](docs/recipe/troubleshoot-metadata-aware-audit.md)

## Documentation

- [Admin docs](docs/admin/README.md)
- [Concept docs](docs/concept/README.md)
- [Dev docs](docs/dev/README.md)
- [Reference docs](docs/reference/README.md)
- [Audit capability matrix](docs/reference/audit-capability-matrix.md)

## Developer Workflows

- `make test` runs `go test ./...`
- `make sql-corpus-gates` runs the untagged MySQL/TiDB golden corpus and supported rule-and-dialect fixture coverage gate
- `make build` produces all local binaries under `bin/`
- `make build-linux` produces Linux amd64 binaries under `bin/`
- `make test-e2e-cli` runs the Docker-backed metadata CLI smoke suite
- `make pg-unit-test-gates` runs the PostgreSQL-tagged unit gate set
- `make pg-e2e-gates` runs the Docker-backed PostgreSQL CLI, HTTP, and MCP suites
- `make clickhouse-e2e-gates` runs the Docker-backed ClickHouse CLI, HTTP, and MCP suites
- `make pg-confidence-gates` runs the canonical PostgreSQL confidence closure
- [docs/dev/testing.md](docs/dev/testing.md) covers the full target set

## HTTP Service

Run the HTTP adapter over the same audit engine:

```bash
deltascope-server -listen 127.0.0.1:8083
```

Run with runtime config for logging and metadata defaults:

```bash
deltascope-server -listen 127.0.0.1:8083 -runtime-config /etc/deltascope/runtime.yaml
```

See [docs/examples/runtime-config.yaml](docs/examples/runtime-config.yaml) for a complete runtime config example.

Endpoints:

- `GET /healthz`
- `GET /version`
- `POST /v1/audit`

`POST /v1/audit` supports both offline JSON audit requests and metadata-aware requests with a `connection_id` that references a named connection defined in the server's runtime config. HTTP requests cannot submit credentials directly. The HTTP response keeps the public audit result body and adds a `context` block. See the full contract in [HTTP API reference](docs/reference/http-api.md).

> The CLI retains direct connection flags (`--host`, `--port`, `--user`, `--password-env`, `--ask-password`, `--database`, `--schema`, `--tls-mode`, `--tls-ca-file`). The `connection_id` boundary applies to HTTP only. MCP has no Query Access tool and retains its separate metadata-audit connection model.

### HTTP metadata-aware request with connect timeout

```json
{
  "sql": "alter table users add column email varchar(255)",
  "dialect": "mysql",
  "connection_id": "local_mysql"
}
```

The `connection_id` references a named connection in the server's runtime config (see [docs/examples/runtime-config.yaml](docs/examples/runtime-config.yaml)). The named connection can define `connect_timeout` as a Go duration string (`500ms`, `5s`, `1m`). Empty or `0s` falls back to the runtime config default. Invalid or negative values return a `400` error. MySQL, TiDB, PostgreSQL, and ClickHouse all support metadata connect timeout.

## Library Usage

```go
result, err := deltascope.Audit(ctx, deltascope.Request{
    SQL:     "delete from users",
    Dialect: deltascope.DialectMySQL,
})
```

The stable public API lives in [pkg/deltascope](pkg/deltascope/README.md).

## Architecture

DeltaScope keeps one audit path and exposes it through multiple entrypoints. Product-level and implementation-level diagrams live in [docs/concept/architecture.md](docs/concept/architecture.md) and [docs/dev/architecture.md](docs/dev/architecture.md).

### Modules

| Module | Description | Doc |
|--------|-------------|-----|
| `cmd/deltascope` | CLI process entrypoint | [README](cmd/deltascope/README.md) |
| `cmd/deltascope-server` | HTTP service entrypoint | [README](cmd/deltascope-server/README.md) |
| `cmd/deltascope-mcp` | MCP service entrypoint | [README](cmd/deltascope-mcp/README.md) |
| `internal/interfaces` | Transport adapter namespace | [README](internal/interfaces/README.md) |
| `internal/interfaces/cli` | CLI adapter layer | [README](internal/interfaces/cli/README.md) |
| `internal/interfaces/http` | HTTP adapter layer | [README](internal/interfaces/http/README.md) |
| `internal/interfaces/mcp` | MCP adapter layer | [README](internal/interfaces/mcp/README.md) |
| `internal/application` | Use-case orchestration layer | [README](internal/application/README.md) |
| `internal/application/audit` | Application parse/audit orchestration | [README](internal/application/audit/README.md) |
| `internal/application/auditmeta` | Shared metadata-aware audit preparation | [README](internal/application/auditmeta/README.md) |
| `internal/application/connresolve` | Shared Transport Connection Resolution path that stops before open | [README](internal/application/connresolve/README.md) |
| `internal/application/rulepresence` | Catalog vs Default Policy vs Loaded vs Suppression | [README](internal/application/rulepresence/README.md) |
| `internal/application/online` | Shared online identity, session, and bounded error boundary | [README](internal/application/online/README.md) |
| `internal/application/policy` | Application policy loader | [README](internal/application/policy/README.md) |
| `internal/domain` | Core domain types and rules | [README](internal/domain/README.md) |
| `internal/domain/spec` | Normalized statement specifications | [README](internal/domain/spec/README.md) |
| `internal/domain/rule` | Rule findings and level model | [README](internal/domain/rule/README.md) |
| `internal/domain/rule/catalog` | Explanation-oriented shipped rule catalog | [README](internal/domain/rule/catalog/README.md) |
| `internal/domain/rule/ddl` | DDL rule catalog | [README](internal/domain/rule/ddl/README.md) |
| `internal/domain/rule/dml` | DML rule catalog | [README](internal/domain/rule/dml/README.md) |
| `internal/domain/policy` | Policy configuration model | [README](internal/domain/policy/README.md) |
| `internal/domain/report` | Audit result aggregation and verdicts | [README](internal/domain/report/README.md) |
| `internal/infrastructure` | Infrastructure adapter layer | [README](internal/infrastructure/README.md) |
| `internal/infrastructure/parser` | Parser adapter namespace | [README](internal/infrastructure/parser/README.md) |
| `internal/infrastructure/parser/tidb` | TiDB parser adapter | [README](internal/infrastructure/parser/tidb/README.md) |
| `internal/infrastructure/parser/clickhouse` | Pure-Go ClickHouse parser and Query Access adapter | [README](internal/infrastructure/parser/clickhouse/README.md) |
| `internal/infrastructure/config/viper` | YAML config adapter | [README](internal/infrastructure/config/viper/README.md) |
| `internal/infrastructure/metadata/mysql` | Metadata provider for MySQL/TiDB-compatible engines | [README](internal/infrastructure/metadata/mysql/README.md) |
| `internal/infrastructure/metadata/clickhouse` | Metadata provider for ClickHouse (`system.*` over native TCP) | [README](internal/infrastructure/metadata/clickhouse/README.md) |
| `internal/infrastructure/output` | Output renderer namespace | [README](internal/infrastructure/output/README.md) |
| `internal/infrastructure/output/markdown` | Markdown renderer | [README](internal/infrastructure/output/markdown/README.md) |
| `internal/infrastructure/output/json` | JSON renderer | [README](internal/infrastructure/output/json/README.md) |
| `configs` | Example configuration files | [README](configs/README.md) |
| `pkg/deltascope` | Stable public package surface | [README](pkg/deltascope/README.md) |
