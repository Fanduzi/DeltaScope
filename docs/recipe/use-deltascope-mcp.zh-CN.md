# 使用 DeltaScope MCP

DeltaScope 提供 `deltascope-mcp` 作为规范的 MCP stdio server。对于首次接入，推荐 launcher 入口是 `npx -y --prefer-online @fanduzi/deltascope-mcp@latest`。

如果你想要“复制即可用”的体验，用 launcher。若你需要固定本地二进制或自定义 `-connections-path`，则使用原生 binary。

## 前提

- npm launcher 需要 Node.js 24 或更高版本
- 当前原生目标只支持 `darwin` 或 `linux`，以及 `amd64` 或 `arm64`
- launcher 会流式写盘并边写边计算 SHA-256，使用 DeltaScope 官方 release checksums 校验通过后才按需仅提取 `deltascope-mcp`（同时兼容 `<= v1.2.1` 独立二进制压缩包与 `>= v1.3.0` Multi-Call 软链压缩包，对软链目标严格白名单限定为 `deltascope`）

## 服务暴露的工具

DeltaScope MCP 暴露四个官方工具：

- `audit_sql`
- `describe_rule` — 返回一条已发布规则的完整说明
- `list_rules` — 返回精简目录行（`rule_id`、`level`、`dialect`、`kind`、`summary`），支持可选过滤（`query`、`dialect`、`level`、`kind`、`category`、`preset`）与分页（`limit`、`offset`）
- `get_capabilities`

`audit_sql` 会在 `content[0].text` 中给出精简发现摘要：结论、计数、每条 `[level] rule_id: message`，以及存在时的 suggestion。完整结果仍在 `structuredContent`。这段文本不是 structured payload 的第二份 JSON，也不会倾倒 skipped rules 或回显被审计的 SQL。`audit_sql` 同时支持可选参数 `migration_format`（`"auto"`、`"none"`、`"goose"` 或 `"dbmate"`，默认 `"auto"`），可直接审计单文件 Goose 与 dbmate 迁移的 `Up` 区段并保留原始 1-based 物理行号。

`list_rules` 是目录索引。可通过 `dialect`（`mysql`、`tidb`、`postgresql`、`clickhouse`、`common`）、`level`（`blocker`、`warning`、`notice`）、`kind`（`ddl`、`dml`）、`category`（子串）、`preset`（`safety`、`standard`、`strict`）或 `query` 过滤，并配合 `limit` / `offset` 分页以控制 Agent 上下文占用（`structuredContent` 返回 `count`、`total`、`has_more` 及回显的有效过滤条件；无参 `{}` 调用保持 100% 向后兼容，返回完整 Rule Catalog）。需要某一条 `rule_id` 的 why / risk / suggestion / 示例时，使用 `describe_rule`。面向纯文本客户端的 `content[0].text` 是精简表格，不是 `structuredContent` 的第二份 JSON。

## 发现与登记文件

这些文件只用于登记已有的 stdio server，不会改变审核行为。

- 仓库根目录的 [`.mcp.json`](../../.mcp.json) 是 stdio launcher 配置（`npx -y --prefer-online @fanduzi/deltascope-mcp@latest`），供会自动检测仓库根 MCP 配置的目录使用。
- [`server.json`](../../server.json) 是官方 MCP Registry 元数据，命名空间为 `io.github.fanduzi/deltascope`。npm 所有权标记是 [`packages/deltascope-mcp/package.json`](../../packages/deltascope-mcp/package.json) 中的 `mcpName`。要出现在官方 registry 上，仍需在已发布的 npm 包带上该标记后，单独执行 `mcp-publisher` 发布。

## Claude Code

用推荐 launcher 添加服务：

```bash
claude mcp add --scope user deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
```

## Codex

在 Codex 里也用同一个 launcher：

```bash
codex mcp add deltascope -- npx -y --prefer-online @fanduzi/deltascope-mcp@latest
```

## 通用 Stdio TOML

如果你的 MCP 客户端需要原始 stdio 配置，可以把 `command` 指向 launcher：

```toml
[mcp_servers.deltascope]
command = "npx"
args = ["-y", "--prefer-online", "@fanduzi/deltascope-mcp@latest"]
startup_timeout_sec = 20
```

有些客户端的 table 名不同，但 `command` 和 `args` 值应保持不变，只需映射到那个客户端自己的 stdio server 段落里。

## 原生 Binary

如果你已经安装了 release archive，或者用过仓库里的 installer，也可以直接运行原生二进制：

```toml
[mcp_servers.deltascope]
command = "deltascope-mcp"
args = []
startup_timeout_sec = 20
```

如果你需要自定义 `connections.yaml` 路径，可继续使用原生 binary，并传入已有 flag：

```toml
[mcp_servers.deltascope]
command = "deltascope-mcp"
args = ["-connections-path", "/path/to/connections.yaml"]
startup_timeout_sec = 20
```

在 `v1.3.0+` Multi-Call 发行包中，`deltascope-mcp` 是指向 `deltascope` 的相对软链；你也可以直接通过子命令 `deltascope mcp` 启动（例如 `command = "deltascope"`、`args = ["mcp", "-connections-path", "/path/to/connections.yaml"]`）。若不通过 `install.sh` 手动解压，请将 `deltascope` 与 `deltascope-mcp` 保持在同一目录或使用 `cp -L`。

## 代理配置

npm launcher 当前用 Node 的 `fetch()` 下载 DeltaScope release archive。在需要代理的网络里，请同时设置常规代理变量，并开启 Node 的环境代理支持：

```bash
export HTTP_PROXY=http://127.0.0.1:7891
export HTTPS_PROXY=http://127.0.0.1:7891
export NODE_USE_ENV_PROXY=1
```

如果 launcher 仍无法访问 GitHub，可先手动安装 release archive，再走原生 binary 路径。

如果你需要 release mirror，可以只覆盖 archive 下载基址，同时继续使用 GitHub 官方 checksums 做校验：

```bash
export DELTASCOPE_MCP_BASE_URL=https://mirror.example.com/deltascope/releases/download
```

## Direct Connection

当客户端能在请求里直接传 metadata，并且你不想保存 profile 时，使用 direct connection。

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

### PostgreSQL Direct Connection（含云端 TLS）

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

PostgreSQL 的 `database` 是 catalog，`schema` 是命名空间，两者应分别填写。

注意：

- `connection` 和 `connection_ref` 互斥。
- 如果同时提供 `dialect` 和 `connection.dialect`，以顶层 `dialect` 为准。
- direct connection 适合一次性审核，或者客户端本来就知道目标数据库详情的场景。
- PostgreSQL 需要明确填写 `dialect: "postgresql"`；`database` 和 `schema` 是不同的连接字段。
- **云端 TLS（`tls_mode`、`tls_ca_file`）**：同时支持 MySQL、TiDB、PostgreSQL 与 ClickHouse 的内联 `connection` 与 `connections.yaml` 命名连接。`tls_mode` 仅接受 `"disabled"`（默认）或 `"enabled"`（启用严格主机名与 CA 校验，禁止跳过证书校验）。`tls_mode: "enabled"` 要求提供 `host` 与 `user`，且与 `socket` 互斥；`tls_ca_file` 仅在 `tls_mode: "enabled"` 下有效，必须指向可读的普通 PEM 文件（上限 `1 MiB`）。

## `connection_ref`

当你希望使用可复用、具名的连接配置时，使用 `connection_ref`。

```json
{
  "sql": "delete from users where id = 1",
  "connection_ref": "prod_readonly"
}
```

默认情况下，`deltascope-mcp` 读取 `~/.config/deltascope/connections.yaml`。原生 `-connections-path` flag 可以覆盖该路径。

期望的文件结构：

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

适合 `connection_ref` 的场景：

- 多个客户端共享同一个保存好的 profile
- 不想把 host、user、database、schema、secret lookup 放进请求体
- 需要一个可在多次 agent run 间复用的稳定名字

## 常见错误

审计工具在文本和结构化响应中返回相同的错误提示，并省略数据库驱动诊断、连接地址、凭据和本地配置路径。

| Code | 含义 | 常见修复 |
| --- | --- | --- |
| `bad_request` | 请求结构无效，或缺少必填字段（含非法的 `list_rules` 过滤参数或负的 `limit`/`offset`）。 | 检查 tool input JSON 和字段名。 |
| `connection_invalid` | inline `connection` 或引用的 connection profile 无效（含非法 `tls_mode`、未开启 TLS 却设置 `tls_ca_file`、`tls_mode=enabled` 与 `socket` 混用、CA 文件不可读或非合法 PEM）。 | 检查 `host`、`user`、`socket`、`dialect`、`tls_mode`、`tls_ca_file` 和 profile 内容。 |
| `connection_failed` | DeltaScope 无法连到数据库或 TLS 握手校验失败（有界分类：`TLS hostname mismatch`、`TLS unknown certificate authority`、`TLS server did not offer TLS`、`TLS certificate verification failed`、`TLS handshake failed` 或 `connection failed`）。 | 检查网络、socket 路径、凭据、服务端证书 SAN/CA 链和目标库。 |
| `config_invalid` | config file 或 `connections.yaml` 无法解析/加载。 | 检查文件路径和 YAML 语法。 |

如果你需要客户端视角的精确 contract，请先调用 `get_capabilities`。它会返回顶层输入字段、互斥规则，以及 server 公布的稳定错误码。
