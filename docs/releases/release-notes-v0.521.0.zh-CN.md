# DeltaScope v0.521.0 发行说明

发布日期：2026-12-05

## 概述

v0.521.0 交付 Milestone 3（`#159`、`#160`、`#161`），为 PostgreSQL 单批次和多文件有序审计引入最小 `Prospective Schema State`，在线和离线模式均可用。同一批迁移里先后建表、改表、重命名、建索引、删表或写数据时，不再误报“表不存在”或“表已存在”的 blocker，也能检查同一批次新建普通表的列名。需要 PG17 实时目录证据的检查仍须查阅目录，公开 JSON 结构也没有改动。

DeltaScope 依然只做静态分析：不执行提交的 SQL，不返回查询结果，也不做权限判定。

## 最小 PostgreSQL 表存在性状态（#159）

- **挂载在 `pgEnrichmentSession` 上的四态大小写敏感叠加层**：按 `(schema, table)` 严格区分大小写（`"Users"` 与 `"users"` 视为两张表），维护 `untracked`、`present`、`absent`、`unknown` 四种状态。在线模式下运行在过期目录清理（`invalidateStalePGTargetCatalogs`）和全部 53 个 PG17 元数据增强 pass 之后；离线模式下直接跑在归一化语句上，不改动未触及语句，也不会产出 MySQL/TiDB 的 `unknown_table_state` Audit Evidence Gap。
- **表生命周期与共享 `pg_class` 状态转移**：覆盖 `CREATE TABLE`（含分区根与默认分区；已证实的原生拒绝保留前置状态，`CREATE TABLE IF NOT EXISTS` 在已证实存在的表上为 no-op）、`DROP TABLE` 与 `DROP TABLE ... CASCADE`（遵守原生拒绝、无 `IF EXISTS` 的多目标原子失败、`CASCADE` 污染以及已跟踪分区根子分区级联删除）、单动作 `ALTER TABLE ... RENAME TO` 与 `SET SCHEMA`（端点未知或存在非表 `pg_class` 对象时 fail-closed）、`ATTACH`/`DETACH PARTITION`（同步失效子表目录证据），以及共享 `pg_class` 对象 DDL（视图、物化视图、外部表、序列、索引）和多 schema `DROP SCHEMA` / `ALTER SCHEMA`。
- **临时表、不确定 `search_path` 与三段式目标隔离**：临时表（`CREATE TEMP TABLE` / `pg_temp*` / `pg_toast_temp*`）和三段式 catalog 限定目标（含三段式 DML）不进入持久 schema 跟踪，也不会改动持久表状态。会话级临时对象遮蔽或因解析失败、`Unsupported`、`KindUnknown`、资源限制导致的 `search_path` 不确定状态，会对无限定目标 fail-closed 并撤下过期快照。
- **`TRUNCATE` 过期行数清理与 DML 影响估算诚实性**：目标被删除或失效后，单目标和多目标 `TRUNCATE TABLE` 均清除过期的 `table_rows` 估算；`UPDATE` 与 `DELETE` 在推演或过期目标上跳过在线 `EXPLAIN`（`PlanEstimator`），保留 `ImpactSourceShape`，不误标为 `ImpactSourceMetadata`。

## 同批次新建普通表的列名跟踪（#160）

- **严格接纳边界**：只为同批次内的普通 `CREATE TABLE`（包括零列 `CREATE TABLE t ()`）记录精确区分大小写的用户列名集合。排除 `LIKE`、`INHERITS`、`OF type`、分区根与分区表、临时表、三段式 catalog 限定目标、表达式已证失败的建表语句，以及前置状态为 `untracked` 或 `unknown` 的 `CREATE TABLE IF NOT EXISTS`（仅前置状态已证缺失时接纳列名）。
- **单动作转移与失效回退**：支持单动作 `ADD COLUMN`、`DROP COLUMN`、`RENAME COLUMN`（遵循精确大小写、`ADD COLUMN IF NOT EXISTS` / `DROP COLUMN IF EXISTS` no-op 和原生拒绝），在合法的 `RENAME TO`、`SET SCHEMA` 及不改列集合的单动作上保留列名；遇到多动作 `ALTER TABLE`、未建模动作、`ATTACH PARTITION` 或 `INHERITS`/`INHERIT` 时清除列名集合。
- **有界规则接入**：接入单动作 `ddl.alter.add_column.exists.forbid`、`ddl.alter.drop_column.exists.require`（同步抑制 `ddl.pg.alter.drop_column.advisory` 的 no-op 提示）、`ddl.alter.rename_column.exists.require`、`ddl.alter.rename_column.target.exists.forbid`，以及独立 `ddl.create_index.columns.exists.require`（按精确大小写校验键列与 `INCLUDE` 列，对已证缺失表报 `table_not_found`，纯表达式索引不产生误报）。
- **入向依赖风险 fail-closed**：存在存储生成列、外键或依赖对象 DDL（视图、物化视图、规则、触发器、策略、统计信息、发布、函数、过程）时，若已知目标列存在且 `DROP COLUMN` 写了 `RESTRICT` 或省略 `CASCADE`，会产出 `unproven_column_target`（`column.pg_dependencies`）Audit Evidence Gap，不假定删除安全；显式 `CASCADE` 仅解析列存在性，不推演级联副作用并清除删除后的列名集合。
- **不误报列属性规则，不伪造 PG17 目录**：推演快照不会传入 `ddl.table.primary_key.bigint.require` 等依赖列属性的规则，避免空的推演列类型触发 BIGINT 主键误报。`ALTER TABLE IF EXISTS` 继续由实时 PG17 `PGRelation`/`pgAlterRelation` 证据守卫；推演快照从不填充实时 `PGRelation`、`PGColumns`、`PGConstraints`、主键、索引、约束或表选项。

## 有序多文件 CLI、传输层测试、语料、实时 PG17 E2E 与双语文档（#161）

- **多文件 PostgreSQL CLI 有序模式**：`deltascope audit --dialect postgresql` 在 `--order ordered` 下跨文件传递 PostgreSQL `Prospective Schema State` 并保留精确的文件与行列归属；`--order independent` 按文件独立重置状态。
- **跨接入面测试与 SQL 语料**：补齐 CLI、HTTP、MCP 与 Go SDK 的 PostgreSQL 推演集成测试和 JSON 不泄漏验证，新增 4 组 SQL 语料夹具（`testdata/sql-corpus/postgresql/ddl/metadata/prospective_*.{sql,expected.yaml}`），覆盖同批次列名、表生命周期、生命周期 blocker 和重复建表。
- **Docker 实时 PG17 CLI E2E（Case 18–22）**：在 `scripts/test_cli_metadata_e2e_postgresql.sh` 中新增 5 组实时 PostgreSQL 17 端到端用例，覆盖单文件全链路通过与 `shape` 影响来源、`DROP`→`CREATE` 重建无误报、`DROP`→`INSERT` 缺表拦截、重复 `ADD COLUMN` 拦截，以及多文件 `--dir ... --order ordered` 索引缺列拦截与精确文件行号归属。
- **双语文档同步**：更新中英文 CLI 参考（`docs/reference/cli.md`、`docs/reference/cli.zh-CN.md`）、审核能力矩阵（`docs/reference/audit-capability-matrix.md`、`docs/reference/audit-capability-matrix.zh-CN.md`）与路线图。

## 兼容性与剩余边界

- **公开 JSON 结构零变更**：所有内部推演与目标定位字段（`Prospective`、`PGTargetStale`、`PGProspectiveColumnsKnown`、`PGProspectiveDropDepRisk`、`PGTableTemporary`、`PGDropSchemas`、`PGDropCascade`、`PGPartitionTarget`、`PGTargetCatalogQualified`、`PGForeignKey`）均为 `json:"-"`。公开的 Finding Level 字段仍为 `level`，不引入 `severity` 字段。
- **在线无限定批次与多 schema 批次的 `--schema` / `--database` 要求**：在实时 schema 推断（`auditmeta.Prepare`）阶段，无 schema 限定的 `DROP TABLE`（含 `DROP TABLE IF EXISTS`）、`TRUNCATE TABLE`、`INSERT`/`UPDATE`/`DELETE` 以及无 `IF EXISTS` 的 `ALTER TABLE` 都会要求目标在实时目录中已存在（仅 `ALTER TABLE IF EXISTS` 豁免），因此同批次新建表后接这些无限定语句时，请显式传入 `--schema` / `schema`（CLI 需同时传 `--database`），或将所有目标限定到同一个 schema。另外，只要限定目标横跨多个 schema，即使所有目标表都已存在，实时推断仍会因命中多个 schema 而拒绝，同样必须显式指定 schema。
- **与 MySQL/TiDB 有序状态边界分离**：PostgreSQL 继续不进入 MySQL/TiDB `batchState` 引擎、不受 1,024 条 `audit.resource_limit` 语句配额限制，也不会产出 `unknown_table_state` Audit Evidence Gap；未触及的离线语句保持原有 `Verdict` 与 `complete` 覆盖结论。
- **暂不覆盖的范围与上游跟踪**：推演主键、索引、约束、分区、关系类型、列类型/默认值/可空性和系统列形态、`DROP COLUMN CASCADE` 副作用推演、多动作 `ALTER TABLE` 列解析、完整临时表或 `search_path` 模拟、跨库三段式对象跟踪，以及省略 `--schema` 时的推演感知在线推断均不在本版本范围内。五个 PostgreSQL parser-upgrade 候选仍固定为解析错误，继续等待上游 `pg_query_go` 发版（`#149`）。

### 决策记录

- [M3-T1（#159）最小 PostgreSQL 推演表存在性状态](../decisions/2026-12-05-m3-t1-pg-prospective-table-state.md)
- [M3-T2（#160）同批次新建普通 PostgreSQL 表的推演列状态](../decisions/2026-12-05-m3-t2-pg-prospective-column-state.md)
