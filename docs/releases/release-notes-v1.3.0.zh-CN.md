# DeltaScope v1.3.0 发行说明

发布日期：2027-01-02

DeltaScope v1.3.0 做了三块改动：用 Multi-Call 单二进制加软链把发布包体积压低了八成，把 GitHub Action 合并成单次 CLI 执行，并为 MCP 补齐四方言云端 TLS 与规则过滤分页。离线审核依然不连数据库，也不执行提交的 SQL。

## Multi-Call 单二进制分发瘦身

- 发行压缩包改为单个经 `-s -w -trimpath` 裁剪的 `deltascope` 二进制，加上指向 `deltascope` 的相对软链 `deltascope-server` 和 `deltascope-mcp`。在 `darwin/arm64` 上压缩包实测从 `85.41 MiB` 降到 `16.53 MiB`（减少 80.6%），`linux/amd64` 实测 `18.17 MiB`（满足 `GLIBC_2.17` 基线），GitHub Release 仍维持 9 个资产。
- 除了软链调用，也支持直接运行 `deltascope server ...` 和 `deltascope mcp ...` 子命令，原生参数原样透传。`cmd/deltascope-server` 与 `cmd/deltascope-mcp` 保留薄入口，不影响 `go run`、`go install` 和独立构建。
- `install.sh` 在同时安装 `deltascope` 时自动用相对软链去重，单独安装 `deltascope-mcp` 等子集时解引用拷贝实体文件，并强制检查 `readlink`、拒绝目标不是 `deltascope` 或 `deltascope` 自身为软链的链式软链。手动解压时请将三个文件放在同一目录或使用 `cp -L`，避免只移动软链导致断链。

## CLI 单次多格式输出与 GitHub Action 升级

- `deltascope audit` 新增可重复参数 `--output-file <format>=<path>`，支持从一次内存审核结果里同时原子写出 `markdown`、`json`、`github-actions`、`github-summary`、`sarif` 和 `gitlab-codequality` 文件。参数在读 SQL 和连库前做校验，写出内容不受 `--quiet` 影响，`--git-diff` 零变更时也会输出合法空报告，未产生可渲染结果时不写文件。SARIF 输出现在会在 `tool.driver.version` 填入 CLI 版本号。
- `action.yml` 在 `ordered` 和 `independent` 模式下都收口为单次批量 CLI 调用（`ordered`/`git-diff` 从 3 次减到 1 次，`independent` 从 `3N` 次减到 1 次）。`inputs.version` 默认改为空，钉死 `@v1.3.0` 时直接按 `github.action_ref` 拉取对应版本，不发 GitHub API 请求；回退 `latest` 时优先使用带鉴权头的 API 并在失败时走 302 重定向。
- Action 将校验通过的二进制缓存到 `RUNNER_TOOL_CACHE`（不引入外部 `uses:` 依赖），并新增 `sarif-file` 输入/输出（零匹配时输出合法空 SARIF）和 `config-lint`（`false`、`true`、`strict`）前置配置检查。兼容性说明：`action.yml >= v1.3.0` 依赖 `--output-file`，不能配合显式 `version: <= v1.2.1` 使用（会以退出码 `2` 失败）；将 `version` 留空由 `action_ref` 自动匹配，或显式指定 `v1.3.0+` 即可。

## MCP 云端 TLS、`list_rules` 过滤分页与流式启动器

- 内联 `connection` 与 `connections.yaml`（`connection_ref`）新增 `tls_mode`（`disabled` 或 `enabled`）和 `tls_ca_file`，复用 `connresolve.Resolve` 覆盖 MySQL、TiDB、PostgreSQL 与 ClickHouse。TLS 校验强制检查主机名与 CA（不支持跳过校验），读取 CA 文件前检查普通文件类型并限制大小不超过 `1 MiB`，`get_capabilities` 同步声明两个新字段。握手与配置错误映射为固定有界文案，不回显路径、PEM 内容或连接凭据。
- `list_rules` 新增可选过滤参数（`dialect`、`level`、`kind`、`category`、`preset`，配合已有 `query`）与分页参数（`limit`、`offset`，返回 `total` 与 `has_more`）。662 条规则的全量响应约 `197.7 KiB`，按方言、级别或预设过滤后单次可降到 `5.6–20.4 KiB`。无参 `{}` 调用行为不变，仍返回完整目录。
- `@fanduzi/deltascope-mcp` 改为边流式写盘边计算 SHA-256，校验通过后才按需提取 `deltascope-mcp`，兼容 `<= v1.2.1` 独立二进制包与 `>= v1.3.0` Multi-Call 软链包（仅允许指向普通文件 `deltascope`）。Node.js 最低要求维持 `>= 24`。

[v1.3.0 分发瘦身、Action 单次执行与 MCP 升级设计决策](../decisions/2027-01-01-v1-3-0-distribution-action-and-mcp-upgrade.md)
