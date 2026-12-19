# DeltaScope v1.1.0 发行说明

发布日期：2026-12-19

现在可以通过 CLI、HTTP API、MCP 服务、Go SDK 和 GitHub Action 审核 ClickHouse SQL。所有构建都包含纯 Go 解析器。离线审核无需连接数据库，也不会执行待审核的 SQL。

## ClickHouse 审核

- 新增 48 条 `ddl.ch.*` 和 `dml.ch.*` 规则，按风险分配到 `safety`、`standard` 和 `strict` 三档预设。规则会检查 MergeTree 排序键和分区键、物化视图、Distributed 表、数据变更操作以及 `OPTIMIZE TABLE ... FINAL` 等高开销语句。
- 审核报告会对识别出的含凭据 SQL 脱敏，包括调用外部表函数和创建命名集合的语句。
- 连接数据库审核时，需显式指定 `--dialect clickhouse`，或在连接配置中设置 `dialect: clickhouse`。DeltaScope 通过 `clickhouse-go/v2` 使用原生 TCP 协议只读查询 `system.*` 系统表，核对表名、列名、集群名和活跃数据部件（part）的数量。

## Query Access

CLI、HTTP API 和 Go SDK 支持基础的 ClickHouse 离线 Query Access 分析。标识符区分大小写。写操作会被拒绝，无法展开的通配符和外部表函数会返回 `indeterminate`。暂不支持 ClickHouse 在线 Query Access，收到这类请求时不会放行。MCP 支持 SQL 审核，未提供 Query Access 接口。

[ClickHouse 方言设计决策](../decisions/2026-12-18-clickhouse-dialect-foundation.md)
