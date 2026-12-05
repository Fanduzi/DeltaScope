# DeltaScope v0.520.0 发行说明

发布日期：2026-12-05

## 概述

v0.520.0 重点改善 MySQL、TiDB 和 PostgreSQL 场景下的上手与 CI 接入体验。本版本新增内置策略预设（`safety`、`standard`、`strict`）和字段级 YAML `overrides:`，修复默认策略中的高频误报，加入 fail-closed 内联 SQL 豁免（`-- deltascope:ignore`）与多文件/目录/通配符/有序迁移链 CLI 审核，升级 GitHub Actions 复合操作，清理历史验证产物，拆分过大的 Go 文件并整理 PG 元数据增强管道。

DeltaScope 依然只做静态分析：不执行提交的 SQL，不返回查询结果，也不做权限判定。

## 策略预设、增量覆盖与默认策略误报修复（#152、#153）

- **内置策略预设：** 在 CLI（`audit`、`config init`、`config lint`、`config show-default`、`config status` 的 `--preset`）、HTTP（`POST /v1/audit`、`GET /v1/capabilities`）、MCP（`audit_sql`、`get_capabilities`）和 Go SDK（`Request.Preset`）中提供 `safety`、`standard`、`strict` 三档预设。选择 `strict`，或在配置文件未设置 `preset:` 且调用方省略预设时，沿用默认的 `policy.Default()` 基线。
- **字段级 YAML `overrides:`：** 配置文件新增顶层 `preset:` 与字段级 `overrides:`，并与原有整条替换的 `rules:` 共存。YAML 解析启用严格未知字段校验；在 `overrides:` 中只覆盖显式写出的 `enabled`、`level` 和 `params` 键。无效预设或调用方与文件预设冲突时，会在打开元数据连接前直接失败退出。
- **修复默认策略误报：** 自增列、auto_random 列、identity 列、生成列和 PostgreSQL serial 列不再要求手写 `DEFAULT`。PostgreSQL 的 `bigserial` 与 `serial8` 视作 bigint 主键。表与列的内联注释检查限定于 MySQL 和 TiDB（PostgreSQL 注释使用 `COMMENT ON` 单独声明）。PostgreSQL `ADD COLUMN ... NOT NULL DEFAULT` 在已识别的常量字面量默认值上不再发出表重写提示，非字面量表达式仍保留提示。规则目录摘要去掉重复的动作词。

## 内联 SQL 豁免与多文件迁移链 CLI 审核（#155、#156）

- **结构化 `Inline Suppression`：** MySQL、TiDB 和 PostgreSQL 顶层语句前支持 `-- deltascope:ignore <rule_id>[, ...] reason="<原因>"` 注释，由 `inline_suppression:` 策略控制（默认 `enabled: true`、`allow_blocker: false`）。
- **Fail-closed 与显式报告：** 在可解析语句块和纯注释块中，通配符、语法错误、未知规则 ID、策略关闭或默认禁止豁免的 `blocker` 均按 fail-closed 处理，并记录在 `rejected_suppressions` 中，仅输出固定有界提示，不回显原始注释文本；SQL 解析失败的块则按既有契约输出 `parser_error` 诊断。`EvidenceGaps`、`Unsupported`、`Diagnostics`、解析错误、`audit.resource_limit` 和 `GlobalFindings` 不可通过内联注释跳过。已生效的豁免会显式出现在 JSON、Markdown、GitHub Summary、SARIF 2.1.0（`inSource`）、SDK、HTTP 和 MCP 中；不含指令的 SQL 输出与此前字节一致。
- **多文件、目录、通配符与有序迁移链 CLI：** `deltascope audit` 新增可重复参数 `--file`、`--dir`、`--glob` 及 `--order independent|ordered`（默认 `independent`）。每个文件独立处理 BOM、`DELIMITER`、注释/引号、内联豁免和从 1 开始的行列号；`--order ordered` 在各支持方言下启用跨文件批处理规则，并在 MySQL 与 TiDB 下跨文件传递 `Prospective Schema State` 和有序语句预算。多文件元数据审计复用同一个客户端连接，六种输出格式及 `--quiet` 均保留文件归属；单输入调用输出与此前字节一致。

## GitHub Actions 复合操作与快速上手文档（#154）

- `action.yml` 新增 `dialect`、`preset` 和 `target-version` 输入，支持 Linux 与 macOS runner，直接复用 CLI 的 `github-actions` 行内注解和 `github-summary` 摘要，提供结构化 `outputs.result`（`{file, exit_code, verdict, coverage, summary, findings}`，不包含原始 SQL 和 stderr），并支持按需幂等更新 PR 评论（`<!-- deltascope-sql-audit-comment -->`）。
- 精简 `README.md` 与 `README_ZH.md` 的快速上手内容，完整审核契约保留在中英文审核能力矩阵文档中。

## 仓库验证目录瘦身与内部架构收敛（#157、#158）

- **轻量化 `docs/verification/`：** 在不改写 Git 历史和已发布 tag 的前提下，清理当前工作树中 37,832 个历史原始转储文件（磁盘占用约 `2.8 GiB → 2.7 MiB`），字节级保留全部 370 份原 Markdown 验证总结，通过 [ARCHIVE_INDEX.md](../verification/ARCHIVE_INDEX.md) 索引 `3036bb52` 与 `v0.515.0` 的原始文件路径，并以 `make verification-hygiene-gate` 长期限制目录文件类型与体量。
- **PG 管道收敛与大文件拆分：** 将 `internal/application/audit/metadata.go` 中 53 处顺序 PostgreSQL 元数据增强调用收敛为声明式管道（`pgEnrichmentPasses` 与 `pgEnrichmentSession`，为后续 PostgreSQL `Prospective Schema State` 预留单一接缝），并将四个超过 2,000 行的生产 Go 文件（`tidb/extractor.go`、`audit/batch_state.go`、`mysql/provider.go`、`postgresql/extractor_ddl_alter.go`）在原包内行为等价拆分。详见 [architecture-review-2026-12-05.md](../quality/architecture-review-2026-12-05.md)。

## 兼容性与剩余边界

- 使用复合操作旧版 `outputs.result[].output` 原始字符串字段的工作流，需要迁移到结构化字段（`file`、`exit_code`、`verdict`、`coverage`、`summary`、`findings`）。
- 默认策略误报修复（#152）会消除命中 DDL 上的误报，相关语句的 `Verdict` 可能从 `review`/`reject` 变为 `pass`。
- 公开的 Finding Level 字段仍为 `level`，未新增 `severity` 字段。Query Access 能力边界及 MCP 不提供 query-access 工具的现状保持不变。
- 本版本尚未实现 PostgreSQL `Prospective Schema State`，仅建立内部 `pgEnrichmentSession` 接缝。五个 PostgreSQL parser-upgrade 候选仍固定为解析错误，等待上游 `pg_query_go` 发版（#149）。

### 决策记录

- [DX-T1（#152）默认策略误报修复](../decisions/2026-12-05-dx-t1-default-false-positive-fixes.md)
- [DX-T2（#153）内置策略预设与增量覆盖](../decisions/2026-12-05-dx-t2-policy-presets-and-overrides.md)
- [DX-T3（#154）复合操作输出与 PR 评论契约](../decisions/2026-12-05-dx-t3-action-output-and-pr-comment-contract.md)
- [M2-T1（#155）结构化内联 SQL 豁免](../decisions/2026-12-05-m2-t1-inline-sql-suppression.md)
- [M2-T2（#156）多文件与有序迁移链 CLI 审核](../decisions/2026-12-05-m2-t2-cli-multifile-and-migration-chain.md)
- [M2-T3（#157）轻量化验证证据策略](../decisions/2026-12-05-m2-t3-verification-evidence-hygiene.md)
- [M2-T4（#158）架构收敛与 PG 增强管道](../decisions/2026-12-05-m2-t4-architecture-convergence-and-pg-pipeline.md)
