# DeltaScope v1.0.0 发行说明

发布日期：2026-12-05

## 概述

v1.0.0 是 DeltaScope 的首个稳定版本。M1 和 M2 已随 v0.520.0 发布，M3 已随 v0.521.0 发布。本次 1.0 里程碑修复了实际 SQL 迁移中发现的问题，明确了 Go SDK 和各接入面的公开契约，并更新了参考文档和首页。

仅静态分析；不执行 SQL，也不是鉴权。

## 实际迁移中的问题修复（R1–R5）

我们用 `safety` 预设对 BinlogServer、ControlHub、Umami、Listmonk、Bytebase 和 Mattermost 的迁移文件做了有序审核。

- **R1，PostgreSQL DML 连接条件。** `UPDATE ... FROM` 和 `DELETE ... USING` 现在识别 `WHERE` 中连接写入目标与来源表的条件。没有连接条件的显式 `CROSS JOIN`、只过滤来源表而形成笛卡尔积的写法，仍会触发 `dml.join.on.require`。
- **R2，PostgreSQL 保留字。** 标识符检查采用 PostgreSQL 17 `kwlist.h` 中的保留字表。`key`、`database`、`release`、`trigger` 等名称不会再因为 MySQL/TiDB 的保留字规则而误报。
- **R3，PostgreSQL 事务与会话参数。** `BEGIN`、`START TRANSACTION`、`COMMIT`、`SAVEPOINT`、`RELEASE` 和普通会话级 `SET`/`RESET` 会保留 `Prospective Schema State`。遇到 `ROLLBACK` 或 `ROLLBACK TO SAVEPOINT` 时，推演状态失效。`SET`/`RESET search_path` 和 `RESET ALL` 还会使 schema 解析结果变为未知。`SET ROLE`、`SET SESSION AUTHORIZATION`、`SET session_replication_role`、两阶段提交和 `DO $$` 仍记为 `Unsupported`，例如 `DO $$` 对应 `do_block`。
- **R4，MySQL 8.0 排序规则。** 列级排序规则白名单新增 `utf8mb4_unicode_ci`、`utf8mb4_0900_ai_ci` 和 `utf8mb4_0900_bin`。`safety` 和 `standard` 关闭列级字符集、排序规则的白名单和匹配检查，与表级策略一致。`strict` 继续开启这些检查。
- **R5，MySQL/TiDB 列内联 `UNIQUE`。** `CREATE TABLE` 列定义中的普通 `UNIQUE` 现在会记录为未命名唯一索引。`ALTER TABLE` 新增或修改列时的内联 `UNIQUE`，以及 TiDB 列定义中的 `UNIQUE GLOBAL`，仍记为 `Unsupported`。

## 公开 SDK 与接入面契约

- `pkg/deltascope` 新增 `UnsupportedDetail`、`Diagnostic`、`Statement`、`ImpactEstimate` 和 `PlacementPolicyFact` 这些公开别名，调用方可以直接引用结果和提供器签名中的类型。接收接入层已识别服务端身份的构造函数 `NewOnlineQueryAccessSessionFromIdentifiedConn` 已从公开 SDK 移入内部桥接层。
- HTTP 和 MCP 使用 `deltascope.Dialect` 转发 `PlacementPolicyProvider`，也补齐了 `MySQLResourceGroupFactsProvider` 的转发。两者都有编译期接口检查。
- CLI 的 `config status`、`rules list` 和 `rules explain` 在 JSON 中输出解析后的版本号。CLI、HTTP 和 MCP 的能力查询结果与实际提供的格式、结果字段和错误码一致。`--deployment-evidence-file` 帮助已注明证据文件必须包含 `target` 字段。
- 所有版本都要检查发布顺序、文案是否夸大支持范围，以及发布说明是否泄漏数据。

## 文档与首页

Go SDK、HTTP API 和 CLI 参考文档已更新到 1.0。首页修订了示例和规则说明，删除了用不到的翻译键，并链接到最新的中英文发行说明。十个专题页均标注 `v1.0.0`。[Go SDK](../reference/library.md) · [HTTP API](../reference/http-api.md) · [CLI](../reference/cli.md)

## 兼容性与维护策略

- **从 0.x 升级。** 已移除废弃的 `PostgreSQLQueryAccessSession` 和 `MySQLTiDBQueryAccessSession`，包括相应的构造函数、分析函数和六个旧错误值。未使用的 `ErrQueryAccessUnsupportedDialect` 也已移除。请用 `NewOnlineQueryAccessSessionFromConn` 创建 `OnlineQueryAccessSession`，再调用 `AnalyzeOnlineQueryAccessWithSession`。错误处理改用 `ErrOnlineQueryAccess*`，例如会话初始化失败时的 `ErrOnlineQueryAccessSessionUnavailable`。[Online Query Access SDK](../reference/library.md)
- **v1.x 兼容性。** 核心审核引擎和公开契约遵循 SemVer，涵盖 `pkg/deltascope`、CLI 参数和 JSON 输出、YAML `preset` + `overrides`、内联豁免（Inline Suppression）及 HTTP 和 MCP 接口。
- **后续维护。** 以 issue 中记录的问题修复和上游数据库大版本适配为主。PostgreSQL 18 继续跟踪，等 `pg_query_go` 发布基于 `libpg_query` 18 的版本再评估。五个待解析器升级的候选用例目前仍记为解析错误。[#149](https://github.com/Fanduzi/DeltaScope/issues/149)

## 验证

- `make test`、`make pg-unit-test-gates` 和 `npm test --prefix packages/deltascope-mcp` 均通过。MCP 启动器的 20 项测试全部通过。
- 发行版本一致性、文档示例、验证目录规范、首页脚本语法和空白字符检查均通过。
- 首页的 157 个翻译元素均有中英文文案。两套翻译键完全一致，没有闲置键或占位链接，五个发行说明链接均可随语言切换。

R1–R5 和元数据转发的回归用例见下方决策记录。

### 决策记录

- [v1.0.0 实际迁移审核修复（R1–R5）](../decisions/2026-12-05-v1-engine-dogfooding-fixes.md)
- [v1.0.0 公开 SDK、接入面一致性与发布校验](../decisions/2026-12-05-v1-sdk-contract-closure.md)
