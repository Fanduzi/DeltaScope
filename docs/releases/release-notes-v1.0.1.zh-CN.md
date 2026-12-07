# DeltaScope v1.0.1 发行说明

发布日期：2026-12-08

## 概述

v1.0.1 是 v1.0 系列的一个补丁版本。它修复了 v1.0.0 之后发现的 SDK、规则目录、元数据转发和 SQL 解析问题，统一了 HTTP 与 MCP 的审核契约，为安装流程加入安装包校验，并把快速契约检查纳入拉取请求 CI。公开 API、CLI 参数和 JSON 输出、YAML 策略格式以及 HTTP 和 MCP 契约都没有变化。

DeltaScope 只做静态分析。它不执行 SQL，也不做鉴权。

## Go SDK 与规则目录

- SDK 调用方现在可以把 `ImpactRiskHigh`、`ImpactConfidenceHigh` 和 `ImpactSourcePlan` 直接赋给 `ImpactEstimate`。这三个公开类型别名与影响评估实际使用的类型一致。
- 批次审核会保留可选的 MySQL 权限读取器和空间参考系读取器，不再因为共享适配层而丢弃。分区放置策略映射和入向外键快照在边界处复制，后续语句和调用方无法改动先前语句已记录的事实。
- 规则发现与已发布规则的行为保持一致。元数据说明和解释文本来自同一套分类，`EvidenceGaps` 支持按已启用的注册表判断，规则发现和方言不匹配提示统一使用 MySQL、TiDB 和 PostgreSQL 前缀。
- PostgreSQL 影响评估要求对 `UPDATE` 或 `DELETE` 执行单条普通 `EXPLAIN`。如果输入不满足该条件，审核会继续使用原有的非执行计划估算路径。MySQL 系列的资源组和表空间识别器会拒绝包含未闭合注释的输入。[#162](https://github.com/Fanduzi/DeltaScope/issues/162)

## HTTP、MCP 与安装

- 使用注册表连接时，HTTP 审核按注册表协议和默认预期方言执行；显式 `dialect` 在参数校验中优先。策略会在元数据连接建立前完成校验和加载，无效策略不会连接到数据库。[#163](https://github.com/Fanduzi/DeltaScope/issues/163)
- MCP 保留结构化错误码和部分审核结果。两个错误信息字段都使用限定长度的文本，schema 提示只说明相关配置项，不再转发驱动消息或本地配置路径。
- GitHub Actions 注解会转义换行和属性分隔符。
- `install.sh` 和复合 Action 会在解压前校验安装包的 SHA-256。它们先请求平台校验清单，失败后再使用版本级清单，并要求清单中恰好有一条与安装包文件名匹配的有效摘要。[#163](https://github.com/Fanduzi/DeltaScope/issues/163)

## 维护与验证

- PostgreSQL 对象标识读取在固定连接和 `REPEATABLE READ` 事务中共用同一个目录查询对象。`config lint`、`config status` 和 viper 加载器共用原始配置校验逻辑。文件日志输出提供显式关闭方法，PostgreSQL 的 `default_toast_compression` 和 `wal_compression` 观测结果存入专用 instance fact 字段，不再占用 MySQL 的 `InnoDB*` 字段。[#164](https://github.com/Fanduzi/DeltaScope/issues/164)
- 新增的 `contracts` CI 作业会在每次拉取请求和向 `main` 推送时运行 MCP 启动器测试、验证目录规范检查、公开文档示例检查、Action 与安装器测试，以及文档示例、发布资产、发布工作流规范和发布一致性检查器的测试。
- 发布一致性检查先执行与版本无关的发布面检查：中英文发行说明必须存在并包含版本号，变更日志和发布索引必须有对应条目。仓库中不再跟踪构建产物和原始探测日志。[#165](https://github.com/Fanduzi/DeltaScope/issues/165)

## 兼容性

- v1.0.0 确立的 v1.x 兼容性约定继续适用。本版本没有改动公开 API、CLI、JSON、YAML、HTTP 或 MCP 契约。
- 安装脚本现在需要 `sha256sum` 或 `shasum`。发布任务必须提供平台校验清单或版本级校验清单，安装才能成功。
- SRS 依赖读取仍属内部能力。Docker 元数据 E2E 仍不进入拉取请求 CI。

## 验证

- 全部发布门禁通过：发布一致性、文档示例、版本面、本地版本 smoke、契约门禁、测试门禁、决策记录、gofmt、首页语法、验证目录规范和空白字符检查。
- 决策记录：[v1.0.1 质量加固](../decisions/2026-12-08-v1-0-1-quality-hardening.md)。
