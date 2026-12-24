# DeltaScope v1.2.0 发行说明

发布日期：2026-12-24

DeltaScope v1.2.0 在四大方言与全部公开接入面上新增原生行号保真的单文件 Goose 与 dbmate 迁移指令投影，并在 CLI 与 GitHub Action 中提供混合位宽数值前缀排序（`--sort numeric`）和基线感知的 `--git-diff` 增量 PR 审核。离线审核无需连接数据库，也不会执行待审核的 SQL。

## 行号保真的 Goose 与 dbmate 迁移指令投影

- 在 MySQL、TiDB、PostgreSQL 与 ClickHouse 四大方言下原生识别单文件 Goose（`-- +goose Up`/`Down`、`StatementBegin`..`StatementEnd`、`ENVSUB ON`/`OFF`）和 dbmate（`-- migrate:up`/`down`）迁移指令，对非 `Up` 区段及指令注释行执行原地空格掩码并严格保留换行符。
- CLI（`markdown`、`json`、`github-actions`、`github-summary`、`sarif`、`gitlab-codequality`）、Go SDK（`pkg/deltascope.Request.MigrationFormat`）、HTTP（`POST /v1/audit` `migration_format`）和 MCP（`audit_sql` `migration_format`）输出的语句与规则命中均保持原始文件的 1-based 物理行号，无需维护外部 `Up` 抽取脚本。
- 默认 `auto` 模式仅在 SQL 字符串字面量、引号标识符、PostgreSQL 美元引号块与块注释之外识别顶层指令行，自动掩码首个 `Up` 指令前的前导内容，并对未闭合 `StatementBegin` 或未配对 `ENVSUB ON` 等畸形指令失败关闭（`ErrMalformedMigrationDirective`）。也可显式指定 `none` 禁用投影，或用 `goose` / `dbmate` 固定单一工具语法。

## 数值前缀排序与 `--git-diff` 增量 PR 审核

- 新增 `--sort lexical|numeric`（默认 `lexical`）：`numeric` 模式按同一父目录下的前导十进制数值前缀（`^([0-9]+)[_.]`）严格全序排列，确保混用 4 位（`0001_`..`0053_`）与 5 位（`00054_`..`00061_`）编号的迁移目录按真实演进顺序重放。
- `deltascope audit --git-diff <range>` 与 GitHub Action `Fanduzi/DeltaScope@v1.2.0` 的 `git-diff` 输入直接调用无 shell 的 `git diff --name-only --diff-filter=ACMR` 过滤变更 SQL 文件，并拒绝前导 `-` 参数注入；当变更范围内没有 `.sql` 文件改动时，干净返回 `verdict=pass` 并以退出码 `0` 放行。
- 组合使用 `--order ordered --git-diff <range>` 时，未改动的前序历史迁移会作为 `BaselineOnly` 演进基线重放（推进 MySQL、TiDB 与 PostgreSQL 的 `Prospective Schema State`），同时静默历史基线的规则命中、全局命中、内联豁免记录、证据缺口、`unsupported` 条目、`files` 列表与 `summary` 计数，使 PR 仅报告本次变更的迁移文件。

[迁移指令投影与 Git 增量审核设计决策](../decisions/2026-12-21-v1-2-0-migration-directives-and-git-diff-audit.md)
