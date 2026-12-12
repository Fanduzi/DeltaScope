# DeltaScope v1.0.3 发行说明

发布日期：2026-12-12

本次补丁修正了 DML 写入目标的识别结果，补上了嵌套查询中漏掉的表和列引用。还修复了 PostgreSQL 连接选错数据库、npm 启动器下载失败后无法重试的问题。DeltaScope 仍只做静态分析，不执行待审核的 SQL，也不授予访问权限。

## DML 审核与运行时修复

- PostgreSQL 审核在检查连接条件时优先使用表别名。没有别名时，会保留 schema 名，以区分不同 schema 下的同名表。`dml.insert.rows.max_count` 现在会统计显式 `VALUES` 列表中的行数。`INSERT ... SELECT` 和 `DEFAULT VALUES` 的行数仍记为零。
- 如果 PostgreSQL 的 `INSERT`、`UPDATE` 或 `DELETE` 包含修改数据的 CTE，即使嵌套在更深层，审核也会报告 `dml.with_modifying_cte`，并标明审核覆盖不完整。目前还不会逐条审核 CTE 内的写操作。
- MySQL 和 TiDB 多表更新时，如果只有部分赋值指明了目标表，审核仍会对这些表执行禁用表检查和元数据检查。如果所有赋值都没指明表名，或有任何表限定符无法解析，目标列表仍为空。
- PostgreSQL 元数据连接和在线会话通过 TCP 或 Unix 套接字连接时，数据库名只编码一次。如果 `tar` 无法启动，npm 启动器会释放缓存锁，方便重新下载。

[#169](https://github.com/Fanduzi/DeltaScope/issues/169) · [DML 审核与运行时修复](../decisions/2026-12-12-v1-0-3-audit-and-runtime-fixes.md)

## Query Access

- 两种模式都要求识别查询读取的所有物理表，包括嵌套表达式中引用的表。严格模式还要求识别所有引用的列。`projection_only` 只追踪最终输出列的来源，来源不明确时不予放行。
- 在 MySQL 和 TiDB 中，如果嵌套查询加锁或给用户变量赋值，Query Access 会将查询判为 `not_read_only` 并拒绝放行。外层是普通 `EXPLAIN` 时也一样。对于 `JOIN ... USING`，严格模式会检查两侧能解析到的连接列。PostgreSQL 的两种模式仍将 `USING` 标为未解析。
- PostgreSQL 会追踪连接条件和嵌套谓词中的列引用，优先使用当前查询的别名，并按列的位置合并集合运算各分支和 `VALUES` 各行的来源。现在也能追踪单列标量子查询的输出来源，仅用于筛选的列不会算作输出来源。

[#170](https://github.com/Fanduzi/DeltaScope/issues/170) · [Query Access 依赖完整性](../decisions/2026-12-12-v1-0-3-query-access-completeness.md)
