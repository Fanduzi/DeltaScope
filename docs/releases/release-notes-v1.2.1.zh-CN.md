# DeltaScope v1.2.1 发行说明

发布日期：2026-12-26

DeltaScope v1.2.1 基于真实生产仓库的 CI 实战反馈，对 MySQL/TiDB 迁移审核与发布打包进行了针对性加固：扩展了生成列内置确定性函数识别，消除了 `standard`/`safety` 预设下 MySQL/TiDB `MODIFY`/`CHANGE COLUMN` 重申相同列定义时的误报阻断，为 GitHub Actions 离线 PR 评论补充了未校验覆盖度说明，并更新了 Homebrew Cask 渲染模板以兼容 Homebrew 7.0.22+ 跨平台 tap 校验。

## MySQL/TiDB 生成列内置确定性函数扩展

- 在 MySQL/TiDB 表达式事实提取器中补充了常见且与区域/时区无关的纯确定性标量内置函数（`if`、`nullif`、`concat_ws`、`lpad`/`rpad`、`left`/`right`、`substring`/`substr`/`substring_index`、`trim`/`ltrim`/`rtrim`、`length`/`char_length`/`character_length`/`octet_length`、`replace`、`reverse`、`to_base64`/`from_base64`、`ceil`/`ceiling`/`floor`/`round`/`sign`、`greatest`/`least` 以及纯 `json_*` 检查函数）。
- 常见部分唯一存储生成列（如 `IF(..., CONCAT(..., UNHEX(LPAD(HEX(...), 16, '0'))), NULL)`）不再误判为 `unknown_function` 而拉低覆盖度；全部 23 个非确定性函数（包括嵌套在 `IF(...)` 内）继续作为 blocker 阻断，未识别函数与带 schema 限定的调用继续失败关闭。

## `standard` / `safety` 预设去噪、PR 评论说明与 Homebrew Cask 适配

- 将 MySQL/TiDB `MODIFY`/`CHANGE COLUMN` 的 3 条纯语法兜底禁令（`ddl.alter.modify_column.explicit_default_change.forbid`、`ddl.alter.change_column.explicit_default_change.forbid`、`ddl.alter.change_column.explicit_nullability_change.forbid`）收敛到 `strict`（`policy.Default()`）。在 `standard` 和 `safety` 下，仅修改 collation 或注释而按 MySQL 语法重申相同 `NOT NULL DEFAULT ''` 不再产生误报阻断；真实的默认值与可空性变更仍由 `ddl.alter.{modify,change}_column.compatibility.require` 与元数据感知的 `ddl.alter.modify_column.explicit_nullability_change.forbid` 拦截，PostgreSQL 专用的 `SET`/`DROP DEFAULT` 与 `SET`/`DROP NOT NULL` 规则保持启用。
- 在 `safety` 预设中关闭纯提示级别的 `ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory`（`standard` 与 `strict` 保持启用），并同步修正中英双语配置参考文档。
- 当 `action.yml` 在离线模式下产出 `Coverage: unverified`（`Verdict: review`）时，PR 评论表格下方自动追加一行简明说明；同时在 `scripts/render_homebrew_cask.sh` 中新增 `depends_on macos: :monterey` 并将描述更新为涵盖 ClickHouse 的四大方言。

[ControlHub 狗食加固设计决策](../decisions/2026-12-26-controlhub-dogfooding-builtins-presets-pr-comment.md)
