# DeltaScope v1.0.2 发行说明

发布日期：2026-12-11

本次补丁修正了只读查询的判定、DML 影响范围的估算，以及审核报告中敏感 SQL 的显示方式。没有新增公开字段或规则。DeltaScope 仍只做静态分析，不执行待审核的 SQL，也不授予访问权限。

## 请求失败与安装

- MySQL/TiDB DDL 中的引号未闭合时，解析器会报错，不再根据残缺的标识符推断结果。元数据探测失败后，程序会先关闭客户端，再返回或尝试其他协议。
- HTTP 审核遇到解析错误时返回 `400`；审核协程发生 panic 时返回 `500 internal_error`，恢复过程中不记录 panic 的值或请求头。监控指标将未匹配的路径归为 `unmatched`、未知方法归为 `OTHER`；关闭指标后也会停止采集。服务器读取请求头、读取请求、写入响应和连接空闲的超时分别为 10、30、60 和 120 秒。
- 交互式安装菜单改为写入标准错误，安装脚本只解压用户选中的程序。安装测试的隔离环境也补上了 `gzip`（[#165](https://github.com/Fanduzi/DeltaScope/issues/165)）。

[#166](https://github.com/Fanduzi/DeltaScope/issues/166) · [请求失败的处理边界](../decisions/2026-12-11-v1-0-2-request-failure-boundaries.md)

## Query Access

- 在 MySQL 和 TiDB 中，普通 `EXPLAIN` 沿用内层语句的分类和访问要求。即使内层是 `SELECT`，`EXPLAIN ANALYZE` 也不能按只读查询放行。
- PostgreSQL 现在会检查嵌套查询中的锁定子句、`INTO` 和修改数据的 CTE。展开通配符必须能在同一条 `SELECT` 中确定物理表，仅有默认 schema 不够。解析列来源时会沿已知别名回溯到物理对象，不再合并不同的带引号标识符；别名有歧义时不猜测来源。

[#167](https://github.com/Fanduzi/DeltaScope/issues/167) · [Query Access 准入条件](../decisions/2026-12-11-v1-0-2-query-access-admission.md)

## DML 审核与报告脱敏

- 修改整张表时，影响比例保留为 1；仅凭表的行数，不再推断某个条件会命中多少行。MySQL/TiDB 审核会解析别名背后的写入目标，逐个检查连接是否有自己的 `ON` 条件；修改同名临时表不会使持久表的统计信息失效。PostgreSQL 审核会检查 `FROM` 或 `USING` 中的每个来源是否与写入目标有关联。
- 对于创建或修改 PostgreSQL 订阅、服务器和用户映射的含凭据语句，报告只显示固定的语句头。MySQL 存储程序中只要有敏感的静态语句，整个程序就会脱敏。这不代表能识别动态 SQL 中的任意密钥。
- MySQL 语句切分器只在行首且位于字面量和注释之外时识别 `DELIMITER` 指令，报告中的源码偏移量保持不变。

[#168](https://github.com/Fanduzi/DeltaScope/issues/168) · [审核语义与报告脱敏](../decisions/2026-12-11-v1-0-2-audit-semantics-and-redaction.md)
