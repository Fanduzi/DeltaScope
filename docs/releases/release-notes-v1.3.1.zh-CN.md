# DeltaScope v1.3.1 发行说明

发布日期：2027-01-02

DeltaScope v1.3.1 是一个专门修复 Official MCP Registry 元数据的补丁版。审计规则、解析器、CLI 参数、HTTP 接口和 MCP 工具 schema 都没有改动。

## Official MCP Registry 元数据修正

- Official MCP Registry 校验个人 GitHub 命名空间时区分大小写（`Fanduzi` 账号仅拥有 `io.github.Fanduzi/*` 发布权限）。本版本把 `server.json` 的 `name` 与 `packages/deltascope-mcp/package.json` 的 `mcpName` 从小写的 `io.github.fanduzi/deltascope` 改为 `io.github.Fanduzi/deltascope`，相关使用文档一并更新。
- 将 `server.json` 的 `description` 从 101 字符精简为 79 字符（`Offline-first SQL audit MCP server for MySQL, TiDB, PostgreSQL, and ClickHouse.`），满足官方 schema 不超过 100 字符的限制。
- 在 `scripts/verify_release_version_surfaces.sh` 和 `scripts/verify_docs_examples.py` 补加回归检查，锁定精确大小写命名空间与 1 到 100 字符描述长度，并在 `scripts/test_verify_docs_examples.py` 增加对应单测。原有设计决策文档 `docs/decisions/2026-08-18-mcp-registry-discovery.md` 已在文末追加修订记录。

已发布的 npm 包 `@fanduzi/deltascope-mcp@1.3.0` 不可修改且带有小写的 `mcpName`，而启动器默认按 `package.json` 的版本号拉取对应 GitHub Release 压缩包，因此通过 `v1.3.1` 同步发布 GitHub Release 与 npm `1.3.1`。

[MCP Registry 发现元数据设计决策](../decisions/2026-08-18-mcp-registry-discovery.md)
