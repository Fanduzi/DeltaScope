<div align="center">

# DeltaScope

[![Release](https://img.shields.io/github/v/release/Fanduzi/DeltaScope?display_name=tag)](https://github.com/Fanduzi/DeltaScope/releases)
![Platform](https://img.shields.io/badge/platform-darwin%20%7C%20linux-blue)
![Go Version](https://img.shields.io/badge/go-1.26.1-00ADD8?logo=go)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

[![English](https://img.shields.io/badge/docs-English-blue)](README.md) [![简体中文](https://img.shields.io/badge/docs-简体中文-yellow)](README_ZH.md)

[![变更记录](https://img.shields.io/badge/变更记录-informational)](CHANGELOG.md) [![安全策略](https://img.shields.io/badge/安全策略-important)](SECURITY.md) [![许可证](https://img.shields.io/badge/许可证-blue)](LICENSE) [![发行说明](https://img.shields.io/badge/发行说明-success)](docs/releases/README.md)
</div>

面向 MySQL、TiDB、PostgreSQL 与 ClickHouse 的 SQL 审核。离线就能跑，也能连库拿元数据。

<div align="center">
<table>
  <tr>
    <td align="center" valign="top" width="33%">
      <p><strong>MySQL DML</strong></p>
      <img src="docs/assets/deltascope-audit.gif" alt="deltascope audit --sql &quot;delete from users&quot; 返回 Verdict reject，以及 blocker dml.where.require">
      <p><code>delete from users</code></p>
    </td>
    <td align="center" valign="top" width="33%">
      <p><strong>MySQL DDL</strong></p>
      <img src="docs/assets/deltascope-audit-ddl.gif" alt="deltascope audit --sql &quot;alter table users drop column email&quot; 返回 Verdict pass，以及 notice ddl.alter.drop_column.notice">
      <p><code>alter table users drop column email</code></p>
    </td>
    <td align="center" valign="top" width="33%">
      <p><strong>PostgreSQL</strong></p>
      <img src="docs/assets/deltascope-audit-pg.gif" alt="deltascope audit --dialect postgresql --sql &quot;alter table users drop column email&quot; 返回 Verdict review，以及 warning ddl.pg.alter.drop_column.advisory">
      <p><code>--dialect postgresql</code><br><code>alter table users drop column email</code></p>
    </td>
  </tr>
</table>
</div>

## 安装

安装脚本需要 `sha256sum` 或 `shasum`，并在解压前使用 GitHub Release 发布的 SHA-256 校验值验证安装包。
如果 GitHub API 版本发现不可用，脚本会回退到公开的 latest-release 重定向；需要时可设置 `DELTASCOPE_VERSION=vX.Y.Z` 跳过版本发现。

```bash
curl -fsSL https://raw.githubusercontent.com/Fanduzi/DeltaScope/main/install.sh | sh
```

macOS 用户也可以通过 Homebrew 安装：

```bash
brew tap Fanduzi/deltascope
brew install --cask deltascope
```

固定版本安装：

```bash
curl -fsSL https://raw.githubusercontent.com/Fanduzi/DeltaScope/v1.3.1/install.sh | \
  DELTASCOPE_VERSION=v1.3.1 sh
```

在 Linux amd64 上手动下载时，请使用 [v1.3.1 安装包](https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.1/deltascope_1.3.1_linux_amd64.tar.gz)及其校验清单 [`deltascope_1.3.1_linux_amd64_checksums.txt`](https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.1/deltascope_1.3.1_linux_amd64_checksums.txt)。其他平台的安装包见 [v1.3.1 发布页面](https://github.com/Fanduzi/DeltaScope/releases/tag/v1.3.1)。

### 稳定性与维护策略

DeltaScope 的核心审核引擎和公开接口遵循 SemVer `v1.x` 兼容性约定，涵盖 `pkg/deltascope`、CLI 参数和 JSON 输出、YAML `preset` + `overrides`、内联豁免（Inline Suppression）及 HTTP 和 MCP 接口。后续维护以 issue 中记录的问题修复和上游数据库大版本适配为主。[PostgreSQL 18 跟踪（#149）](https://github.com/Fanduzi/DeltaScope/issues/149)

## MCP

MCP 启动器会自己拉二进制，不必先装 CLI。启动器是 `npx -y --prefer-online @fanduzi/deltascope-mcp@latest`。

`mcp.json` 示例：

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

更多安装方式见 [MCP 快速接入](#mcp-快速接入)。

## 和其他工具的位置

| 项目 | 定位 |
|------|------|
| [Yearning](https://github.com/cookieY/Yearning) / [SQLE](https://github.com/actiontech/sqle) | 工单 / 事前审核平台，带 UI |
| [sqlfluff](https://github.com/sqlfluff/sqlfluff) | SQL 检查与格式化 |
| [goInception](https://github.com/hanchuanchuan/goInception) | 中文审核引擎，常见于 [Archery](https://github.com/hhyo/Archery) 后端 |
| **DeltaScope** | CLI + CI + MCP。没有工单 UI。离线就能跑，也能连库拿元数据。 |

## 快速开始

审核高风险 DML：

```bash
deltascope audit --sql "delete from users"
```

示例摘录：

```text
Verdict: reject
Statements: 1
Blockers: 1
Warnings: 0
Notices: 0

Statement 1: DELETE
- [blocker] dml.where.require: UPDATE and DELETE statements must include a WHERE clause
```

审核 `CREATE TABLE` 语句：

```bash
deltascope audit --sql "create table tbl_users (id bigint unsigned not null auto_increment comment 'id', email varchar(255) not null comment 'email', created_at datetime not null default current_timestamp comment 'created', updated_at datetime not null default current_timestamp on update current_timestamp comment 'updated', primary key (id)) comment='users' engine=InnoDB default charset=utf8mb4"
```

示例摘录：

```text
Verdict: review
Statements: 1
Blockers: 0
Warnings: 1
Notices: 0

Statement 1: CREATE TABLE
- [warning] ddl.column.default.require: column "email" should define a default value
```

审核 SQL 文件（自动识别单文件 Goose `-- +goose Up`/`Down` 与 dbmate `-- migrate:up`/`down` 指令，并精确保留原始 1-based 物理行号）：

```bash
deltascope audit --file ./migrations/20260328_add_column.sql
```

按数值前缀（如混用 `0001_` 与 `00061_`）有序审核迁移目录，或在 PR 中通过 `--git-diff` 仅审核变更迁移并自动重放历史基线建立表结构上下文：

```bash
deltascope audit --dir ./migrations --sort numeric --order ordered
deltascope audit --dir ./migrations --sort numeric --order ordered --git-diff origin/main...HEAD
```

在 CI 中使用 JSON 输出：

```bash
deltascope audit \
  --sql "create table tbl_users (id bigint unsigned not null auto_increment comment 'id', email varchar(255) not null comment 'email', created_at datetime not null default current_timestamp comment 'created', updated_at datetime not null default current_timestamp on update current_timestamp comment 'updated', primary key (id)) comment='users' engine=InnoDB default charset=utf8mb4" \
  --format json \
  --fail-on warning
```

示例 JSON 结构：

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

### 策略预设与起始配置

用内置基线代替手写大量规则块：

```bash
deltascope audit --preset safety --file ./migrations/20260328_add_column.sql
deltascope audit --preset standard --file ./migrations/20260328_add_column.sql
```

从预设生成起始配置，再只覆盖需要改的字段：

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

同时省略 `--preset` 与 `--config` 时仍使用默认的 `strict` 策略（`v0.520.0` 已同步移除了 `#152` 中的默认误报）。没有数据库连接的离线审计可能报告 `coverage.status=unverified`、`verdict=review` 且零 finding，但在 `--fail-on blocker` 下仍以 `0` 退出；这是证据缺口，不是“完全没问题”。预设内容与 `overrides:` 合并规则见[配置参考](docs/reference/config.zh-CN.md)。

### 审计契约与能力

- **覆盖与错误**：`coverage.status` 为 `complete`、`unverified` 或 `incomplete`。已识别但不支持的语句保留在 `statements` 中，标记 `coverage.status=incomplete` 并携带有界 `unsupported` 证据，verdict 至少为 `review`，通过 `ErrUnsupportedStatement`（SDK）、CLI 退出 1、HTTP 400 或 MCP `isError=true` 暴露。缺失的元数据事实成为非 finding 的 `evidence_gaps`（`rule_id`、`reason_code`、`required_facts`）：语句标记为 `unverified`，将原本为 `pass` 的 verdict 提升至至少 `review`（不会降级 `reject`），并按 warning 等效权重参与 `--fail-on`。详见 [CLI 参考](docs/reference/cli.zh-CN.md)。
- **有序审计配额（MySQL/TiDB）**：每个请求最多处理 1024 条顶层、已归一化 statement。后续语句保留在结果中，标记 `coverage.status=incomplete` 并携带 `audit.resource_limit` 证据；这不是 policy rule，真正的 parser failure 仍优先。详见[有序审计语句配额](docs/reference/audit-capability-matrix.zh-CN.md#ordered-audit-statement-quota)。
- **PostgreSQL 最小 Prospective Schema State**：在单批次及多文件 `--order ordered` 审计（在线与离线）中按精确大小写跟踪表存在性与同批次新建普通表的列名，独立于 MySQL/TiDB 的 1,024 条配额和 `unknown_table_state` 缺口，且不伪造实时 PG17 目录证据。详见[PostgreSQL 最小 Prospective Schema State](docs/reference/audit-capability-matrix.zh-CN.md#postgresql-minimal-prospective-schema-state)。
- **存储对象生命周期（MySQL/TiDB）**：存储过程、函数、触发器、事件的体只做静态分析，绝不执行；定义或删除对象不会改动同名外层表。详见[存储对象生命周期与外层表状态](docs/reference/audit-capability-matrix.zh-CN.md#stored-object-lifecycle-and-outer-table-state)。
- **版本与实例事实**：离线用 `--target-version [v]MAJOR.MINOR.PATCH` 提供版本；在线以观测到的服务器身份为准，原始 banner 不会出现在输出中。缺失事实产生有界 `evidence_gaps`，绝不按默认值处理。详见[版本身份与实例事实](docs/reference/audit-capability-matrix.zh-CN.md#version-identity-and-instance-facts)。

审核 TiDB 语句：

```bash
deltascope audit --dialect tidb --sql "alter table users add column email varchar(255) not null"
```

审核 PostgreSQL 带约束的 `CREATE TABLE`：

```bash
deltascope audit \
  --dialect postgresql \
  --sql "create table orders (id bigint primary key, user_id bigint references users(id), amount numeric not null check (amount >= 0))"
```

当 SQL 看起来像 PostgreSQL 但方言设为 MySQL 时，DeltaScope 会发出 advisory notice 而不是自动切换：

```bash
deltascope audit --sql "insert into users(id) values (1) returning id;"
```

显式指定 PostgreSQL 方言审核：

```bash
deltascope audit --dialect postgresql --sql "insert into users(id) values (1) returning id;"
```

生成 SARIF 报告用于 GitHub Code Scanning：

```bash
deltascope audit --file ./migrations.sql --format sarif > deltascope.sarif
```

使用 CI 原生输出（支持任意方言）：

```bash
deltascope audit --dialect postgresql --file ./migrations/20260409_add_index.sql --format github-actions
```

向 GitHub Actions 运行页面写入简短审核摘要，使用 `--format github-summary`：

```bash
deltascope audit --file ./migrations.sql --format github-summary --fail-on none >> "$GITHUB_STEP_SUMMARY"
```

在单次审核中同时输出多种格式，可重复传入 `--output-file <format>=<path>`（各附加文件原子落盘且不受 `--quiet` 影响）：

```bash
deltascope audit --file ./migrations.sql \
  --format github-actions \
  --output-file github-summary="$RUNNER_TEMP/deltascope-summary.md" \
  --output-file sarif=deltascope.sarif
```

审核输出格式包括 `markdown`（默认）、`json`、`github-actions`、`github-summary`、`sarif` 和 `gitlab-codequality`。

### GitHub Actions Composite Action

单步单次 CLI 调用完成审核、内联注解、任务摘要、可选 SARIF 2.1.0 报告（`sarif-file`）与策略配置门禁（`config-lint: true | strict`），通过 `RUNNER_TOOL_CACHE` 复用二进制（零外部 `uses:` 依赖），并在解压前验证发布包的 SHA-256 校验值。省略 `version` 时会自动锁定为 `uses: Fanduzi/deltascope@vX.Y.Z` 对应的精确版本标签，零 GitHub API 请求。

```yaml
- uses: Fanduzi/deltascope@v1.3.1
  with:
    dialect: postgresql
    preset: safety
    files: migrations/**/*.sql
    order: ordered
    sort: numeric
    git-diff: ${{ github.event.pull_request.base.sha }}...${{ github.sha }}
    sarif-file: deltascope.sarif
```

启用 `git-diff` 时，请在 `actions/checkout` 中设置 `fetch-depth: 0` 以拉取基线提交。Composite Action 同时支持可选输入 `migration-format`（`auto` | `none` | `goose` | `dbmate`，默认 `auto`）、`order`（`independent` | `ordered`）、`sort`（`lexical` | `numeric`）、`config-lint`（`false` | `true` | `strict`，默认 `false`）以及 `sarif-file`（输出到 `outputs.sarif-file` 供后续 Code Scanning 上传）；当 PR 未命中任何 `.sql` 文件时，步骤会干净通过（设置 `sarif-file` 时输出合法空 SARIF 文档）并以退出码 `0` 结束。

如果只需要只读 CLI 工作流来运行 `config lint --strict`、生成内联注解和任务摘要（不发 PR 评论），见 [docs/examples/github-actions.yml](docs/examples/github-actions.yml)。

要让复合操作使用默认的 `${{ github.token }}` 发布 PR 评论，请为任务授予 `pull-requests: write` 权限。设置 `token: ''` 可关闭评论。输出格式见 [CLI 参考](docs/reference/cli.zh-CN.md)。

在 GitLab CI 中使用 `--format gitlab-codequality` 并将 `gl-code-quality-report.json` 发布为 Code Quality 制品；详见 [use-deltascope-in-gitlab-ci.zh-CN.md](docs/recipe/use-deltascope-in-gitlab-ci.zh-CN.md)。

在 CI 中校验策略配置。配置通过校验时输出 `Config OK`；仅有替换风险告警的配置输出 `Config OK with warnings` 并以退出码 0 结束。加上 `--strict` 可在这些告警上失败：

```bash
deltascope config lint --file ./deltascope.yaml --strict
```

随后可用 `deltascope config status` 查看单条规则的生效 ON/OFF 状态。

## 常用搜索入口

- [MySQL DDL审核工具](https://deltascope.pages.dev/zh/mysql-ddl-audit-tool) — 上线前检查表结构变更风险
- [PostgreSQL / PGSQL DDL审核工具](https://deltascope.pages.dev/zh/postgresql-ddl-audit-tool) — PG 表结构变更和权限分配审核
- [SQL上线审核工具](https://deltascope.pages.dev/zh/sql-release-audit-tool) — 在 CI 中检查数据库变更风险

## 方言选择 & 发布产物

每个 tag 都会产出 archive `deltascope_<version>_<os>_<arch>.tar.gz`，包含经符号裁剪的 Multi-Call 单二进制 `deltascope` 以及相对软链 `deltascope-server -> deltascope` 和 `deltascope-mcp -> deltascope`（也可直接运行 `deltascope server ...` 或 `deltascope mcp ...` 子命令）。所有 archive 均支持 MySQL、TiDB、PostgreSQL 和 ClickHouse 离线审核，通过 `--dialect mysql|tidb|postgresql|clickhouse` 选择方言。installer script（一次安装多个二进制时自动以相对软链去重，单独安装子集时解引用拷贝实体文件）、Homebrew Cask 和 npm MCP launcher 都从 GitHub Release 解析对应平台的 archive。若手动解压使用，请保持三个文件在同一目录、使用 `cp -L`，或改用 `install.sh` / `deltascope mcp` 以避免相对软链断开。详见 [审核能力矩阵](docs/reference/audit-capability-matrix.zh-CN.md) 了解各方言覆盖面，[发行说明](docs/releases/README.md) 了解版本演进。

## DML 影响估算

对于 `DELETE FROM users WHERE id = 42` 这类选择性较强的 DML，DeltaScope 可能会在该语句结果上附加一个 `impact` 对象。这个对象以保守估算为原则，包含 `estimated_rows`、`estimated_ratio`、`risk_level`、`confidence`、`source`、`reason_codes`，以及可选的 `notes`。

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

离线模式只使用 SQL 形状做估算。MySQL、TiDB 和 PostgreSQL 复用有界的单表 `id =` 字面量/参数等值启发式；PostgreSQL 支持 `$1` 占位符。非等值、`OR`、范围和未识别列仍保持 unknown，缺少 `WHERE` 仍表示全表估算。metadata-aware 模式可以基于只读表统计信息进一步收敛估算。在线 PostgreSQL 的 `EXPLAIN` 估算仍使用 `source: plan`，并覆盖形状估算。DeltaScope 不会执行 DML，也不会运行 `EXPLAIN ANALYZE`。

metadata-aware 审核（需要数据库连接）：

```bash
deltascope audit \
  --sql "alter table orders add column status tinyint not null comment 'order status'" \
  --host 127.0.0.1 --port 3306 --user root --ask-password --database app
```

带连接超时的元数据感知审核（MySQL）：

```bash
deltascope audit \
  --sql "alter table users add column email varchar(255)" \
  --dialect mysql \
  --host 127.0.0.1 --port 3306 --user root --ask-password --database app \
  --metadata-connect-timeout 5s
```

带连接超时的 PostgreSQL 元数据感知审核：

```bash
deltascope audit \
  --sql "alter table orders add column status text not null" \
  --dialect postgresql \
  --host 127.0.0.1 --port 5432 --user root --ask-password \
  --database app --schema public \
  --metadata-connect-timeout 5s
```

通过 TLS 的元数据感知审核：

```bash
deltascope audit \
  --sql "alter table orders add column status text not null" \
  --dialect postgresql \
  --host pg.example.com --port 5432 --user root --ask-password \
  --tls-mode enabled --tls-ca-file /etc/ssl/certs/pg-ca.pem \
  --database app --schema public --metadata-connect-timeout 5s
```

Stock MySQL 8.4 自动生成的服务端证书没有可用于主机名校验的 SAN。提供服务端自己的
`ca.pem` 只能建立信任关系，不能让该证书对 `localhost` 或 IP 地址通过校验。TLS 元数据
访问应使用 DNS/IP SAN 与 `--host` 匹配且由相应受信任 CA 签发的服务端证书；DeltaScope
仍保持主机名校验启用。

查看所有内置规则：

```bash
deltascope rules list
```

## 为什么是 DeltaScope

SQL 错误在落库前发现代价极低，落库后代价极高。DeltaScope 在本地开发、CI、HTTP 服务和 MCP 四个环节提供同一套审核引擎，同一套策略全局生效——无需在各工具间重复配置规则，无需担心方言差异。

## 关键能力

- 建表治理：标识符、注释、主键、审计列、字符集/排序规则、索引、表选项。
- 改表治理：破坏性操作、兼容性检查、存在性校验、合并建议。
- 对象生命周期检查：MySQL/TiDB 视图、`DROP TABLE`、`TRUNCATE TABLE` 及 database/schema DDL；TiDB `ALTER VIEW` 仍为厂商边界，PostgreSQL 保留独立视图规则。
- DML 保护：`WHERE`、`LIMIT`、`ORDER BY`、子查询、JOIN 条件、批量写入模式、黑名单对象，以及保守的影响行数估算。
- 原生行号保真的 Goose（`-- +goose Up`/`Down`、`StatementBegin..StatementEnd`）与 dbmate（`-- migrate:up`/`down`）单文件迁移投影（覆盖 CLI、Go SDK、HTTP 与 MCP），并在 CLI 与 GitHub Action 中提供 `--sort numeric` 与 `--git-diff` 基线感知增量 PR 审核。
- 稳定产品接口：`deltascope` CLI、`deltascope-server`、`deltascope-mcp`、`pkg/deltascope`。
- `deltascope-mcp` 是官方 MCP stdio 服务，暴露 `audit_sql`、`describe_rule`、`list_rules`、`get_capabilities`。
- CI 输出保留源文件路径和语句起始行号（支持 GitHub Actions、SARIF 和 GitLab Code Quality 格式）。

## MCP 快速接入

> **无需手动安装二进制。** npm launcher 会自动为当前平台下载并运行对应的 `deltascope-mcp` 二进制文件。

launcher 的前提：

- Node.js 24 或更高版本
- 当前原生目标只支持 `darwin` 或 `linux`，以及 `amd64` 或 `arm64`

推荐 launcher：

```bash
claude mcp add --scope user deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
codex mcp add deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
```

如果你需要通用 stdio TOML、原生 `deltascope-mcp`、direct connection、`connection_ref`、代理配置和常见错误说明，请看 [使用 DeltaScope MCP](docs/recipe/use-deltascope-mcp.zh-CN.md)。

### MCP 使用 runtime config

使用 runtime config 启动 `deltascope-mcp` 以设置日志和元数据默认值：

```bash
deltascope-mcp -runtime-config /etc/deltascope/runtime.yaml
```

MCP 禁止 stdout 日志输出以保护 stdio 协议。Runtime config 可以设置 `output: file` 或 `output: stderr`，不能设置 `stdout`。

### MCP 命名连接带 TLS 与 connect_timeout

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

命名连接（`connections.yaml`）和直接连接（inline `connection`）都支持 `connect_timeout`、`tls_mode`（默认 `disabled`，设为 `enabled` 时启用严格主机名与 CA 证书校验）以及 `tls_ca_file`（仅在 `tls_mode: enabled` 下可用，与 `socket` 互斥），覆盖 MySQL、TiDB、PostgreSQL 和 ClickHouse。`connect_timeout` 留空或 `0s` 使用 runtime config 默认值。`list_rules` 支持可选过滤参数（`query`、`dialect`、`level`、`kind`、`category`、`preset`）与分页参数（`limit`、`offset`），可将单次响应从 662 条规则（约 197.7 KiB）缩减到所需子集，同时保持无参 `{}` 调用返回完整目录。

## AI Agent Skill

> **支持 Claude Code、Codex、Cursor 及 40+ AI 编码工具。**
> 安装一次，在所有 AI 编码会话中获得内联 SQL 审核能力。

DeltaScope 提供通用 AI Agent Skill，可在 AI 编码会话中直接审核 SQL。Skill 会自动检测本地是否安装了 DeltaScope，调用它审核你的 SQL，并给出修复建议——无需离开 AI 编码会话。

```bash
# 通过 npx skills 安装（支持 Claude Code、Codex、Cursor 等 40+ AI 工具）
npx skills add Fanduzi/DeltaScope --skill deltascope-review -a claude-code
```

全局安装（所有项目均可使用）：

```bash
npx skills add Fanduzi/DeltaScope --skill deltascope-review -a claude-code -g
```

保持 Skill 更新：

```bash
npx skills update
```

在任意支持的 AI 会话中调用：

```
/deltascope-review
```

粘贴 SQL 片段或指定文件路径——AI 会用 DeltaScope 审核并给出修复建议。详见 [skills/README.md](skills/README.md)。

## 更多文档

- [Recipes](docs/recipe/README.md)
- [Dev docs](docs/dev/README.md)
- [Reference docs](docs/reference/README.md)
- [使用元数据审核 SQL](docs/recipe/audit-sql-with-metadata.zh-CN.md)
- [迁移前审查 DDL](docs/recipe/review-ddl-before-migration.zh-CN.md)
- [在 CI 中防护 DML](docs/recipe/guard-dml-in-ci.zh-CN.md)
- [使用 DeltaScope MCP](docs/recipe/use-deltascope-mcp.zh-CN.md)

## Recipes

常见使用场景：

审核文件：

```bash
deltascope audit --file ./change.sql
```

给 CI 或 agent 使用 JSON 输出：

```bash
deltascope audit \
  --sql "delete from users" \
  --format json \
  --fail-on warning
```

## 文档导航

完整文档见 [docs/](docs/)。

- [Concept docs](docs/concept/README.md) — 架构与设计决策
- [Dev docs](docs/dev/README.md) — 构建、测试、发布指南
- [Reference docs](docs/reference/README.md) — 规则参考、配置 schema
- [Recipe docs](docs/recipe/README.md) — 典型场景的端到端操作指南
- [Release notes](docs/releases/README.md) — 版本发行说明

## 开发工作流

```bash
make build              # 构建所有二进制到 bin/
make test               # 单元测试（无 Docker）
make sql-corpus-gates   # 未加 tag 的 MySQL/TiDB golden corpus 与 rule-and-dialect fixture coverage gate
make test-e2e-cli       # 端到端测试（需要 Docker）
make pg-unit-test-gates # PostgreSQL tag 单元测试 gate
make pg-e2e-gates       # PostgreSQL CLI / HTTP / MCP 端到端 gate
make clickhouse-e2e-gates # ClickHouse CLI / HTTP / MCP 端到端 gate
make pg-confidence-gates # PostgreSQL confidence 总入口
```

详情见 [Dev docs](docs/dev/README.md)。

## HTTP 服务

```bash
deltascope-server -listen 127.0.0.1:8083
```

使用 runtime config 启动（日志和元数据默认值）：

```bash
deltascope-server -listen 127.0.0.1:8083 -runtime-config /etc/deltascope/runtime.yaml
```

完整 runtime config 示例见 [docs/examples/runtime-config.yaml](docs/examples/runtime-config.yaml)。

`POST /v1/audit` 同时支持离线 JSON 审核请求和带 `connection_id` 的元数据感知请求，`connection_id` 引用服务端 runtime config 中定义的命名连接。HTTP 请求不能直接提交凭据。HTTP 响应会保留公开的审核结果主体，并额外返回 `context` 块。完整协议见 [HTTP API 参考](docs/reference/http-api.zh-CN.md)。

> CLI 保留直接连接标志（`--host`、`--port`、`--user`、`--password-env`、`--ask-password`、`--database`、`--schema`、`--tls-mode`、`--tls-ca-file`）。`connection_id` 边界仅适用于 HTTP。MCP 没有 Query Access 工具，保留其独立的元数据审计连接模型。

### HTTP 元数据感知请求带 connect_timeout

```json
{
  "sql": "alter table users add column email varchar(255)",
  "dialect": "mysql",
  "connection_id": "local_mysql"
}
```

`connection_id` 引用服务端 runtime config 中的命名连接（见 [docs/examples/runtime-config.yaml](docs/examples/runtime-config.yaml)）。命名连接可定义 `connect_timeout`，使用 Go duration 字符串（`500ms`、`5s`、`1m`）。留空或 `0s` 使用 runtime config 默认值。无效或负值返回 `400` 错误。MySQL、TiDB、PostgreSQL 和 ClickHouse 都支持 metadata connect timeout。

## Library 用法

```go
import "github.com/Fanduzi/DeltaScope/pkg/deltascope"

result, err := deltascope.Audit(ctx, deltascope.Request{
    SQL:     "delete from users",
    Dialect: "mysql",
})
```

详情见 [pkg/deltascope README](pkg/deltascope/README.md)。

## Architecture

高层次架构图和实现级图表见 [docs/concept/architecture.md](docs/concept/architecture.md) 和 [docs/dev/architecture.md](docs/dev/architecture.md)。

### Modules

| 模块 | 描述 | 文档 |
|------|------|------|
| `cmd/deltascope` | CLI 入口 | [README](cmd/deltascope/README.md) |
| `cmd/deltascope-server` | HTTP 服务入口 | [README](cmd/deltascope-server/README.md) |
| `cmd/deltascope-mcp` | MCP stdio 服务入口 | [README](cmd/deltascope-mcp/README.md) |
| `internal/interfaces/cli` | CLI 适配层 | [README](internal/interfaces/cli/README.md) |
| `internal/interfaces/http` | HTTP 适配层 | [README](internal/interfaces/http/README.md) |
| `internal/interfaces/mcp` | MCP 适配层 | [README](internal/interfaces/mcp/README.md) |
| `internal/application/audit` | 审核用例 | [README](internal/application/audit/README.md) |
| `internal/application/auditmeta` | 元数据感知审核用例 | [README](internal/application/auditmeta/README.md) |
| `internal/application/connresolve` | 打开连接之前的共享连库路径 | [README](internal/application/connresolve/README.md) |
| `internal/application/rulepresence` | Catalog / Default Policy / Loaded / Suppression | [README](internal/application/rulepresence/README.md) |
| `internal/domain/rule` | rule/finding/level 模型 | [README](internal/domain/rule/README.md) |
| `internal/domain/rule/catalog` | 面向解释和发现的内置规则目录 | [README](internal/domain/rule/catalog/README.md) |
| `internal/domain/rule/ddl` | DDL 规则目录 | [README](internal/domain/rule/ddl/README.md) |
| `internal/domain/rule/dml` | DML 规则目录 | [README](internal/domain/rule/dml/README.md) |
| `internal/domain/policy` | 策略配置模型 | [README](internal/domain/policy/README.md) |
| `internal/domain/report` | 审核结果与 verdict 聚合 | [README](internal/domain/report/README.md) |
| `internal/infrastructure` | 基础设施适配层 | [README](internal/infrastructure/README.md) |
| `internal/infrastructure/parser/tidb` | TiDB parser 适配 | [README](internal/infrastructure/parser/tidb/README.md) |
| `internal/infrastructure/parser/clickhouse` | 纯 Go ClickHouse parser 与 Query Access 适配 | [README](internal/infrastructure/parser/clickhouse/README.md) |
| `internal/infrastructure/config/viper` | YAML 配置适配 | [README](internal/infrastructure/config/viper/README.md) |
| `internal/infrastructure/metadata/mysql` | MySQL/TiDB metadata provider | [README](internal/infrastructure/metadata/mysql/README.md) |
| `internal/infrastructure/metadata/clickhouse` | ClickHouse metadata provider（基于原生 TCP 查询 `system.*`） | [README](internal/infrastructure/metadata/clickhouse/README.md) |
| `internal/infrastructure/output/markdown` | Markdown 渲染器 | [README](internal/infrastructure/output/markdown/README.md) |
| `internal/infrastructure/output/json` | JSON 渲染器 | [README](internal/infrastructure/output/json/README.md) |
| `configs` | 示例配置 | [README](configs/README.md) |
| `pkg/deltascope` | 稳定公共包入口 | [README](pkg/deltascope/README.md) |
