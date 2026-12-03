# v0.514.0 → v0.515.0 升级对照回执

这份对照比较两版正式发行 CLI。用例选择、发行包摘要和数据库镜像摘要见 [回放矩阵](replay.json)。T37、T38 和 T09 提供原始 SQL、可重建的目录夹具和原生断言。[完整回执](results-darwin-arm64.json) 记录 macOS arm64 上的 15 个用例、60 次审计，包含逐版本、策略和语句的裁决、finding、覆盖和缺口，以及原生退出码和目录读回。

## 从零复跑

在仓库根目录运行。需要 Python 3.11+、本地 Docker（Unix socket）和能下载公开发行资产的 GitHub CLI。回放会在随机命名的 Docker 网络中启动 PostgreSQL 17.7、MySQL 8.4.10 和 TiDB 8.5.0，端口仅绑定回环地址。两个报告使用不同的数据库容器。原生语句只在这些合成夹具执行。

```sh
out=$(mktemp -d)
python3 scripts/replay_upgrade_v05150.py --out "$out/first"
python3 scripts/replay_upgrade_v05150.py --out "$out/second" --assets "$out/first/assets"
cmp "$out/first/report.json" "$out/second/report.json"
```

也可用 `--assets` 指向已有正式发行包的目录。脚本逐个校验发行包 SHA-256，并记录提取出的 CLI 哈希。Linux、macOS 的 amd64/arm64 包均有固定摘要。已入库的回执来自 macOS arm64；其他平台的二进制摘要和引擎版本横幅按实际运行记录。

`default` 使用各版内置默认策略。`shared` 加载同一个 [策略文件](shared-policy.yaml)，关闭通用 `TRUNCATE` 禁令并将每表估算上限设为 10，级别设为 `blocker`。其余规则沿用各版默认。两版和两种策略统一使用 `--fail-on blocker`。离线 MySQL 和 TiDB 用例分别传入 `--target-version 8.4.10` 和 `--target-version 8.5.0`，与原生对照的数据库版本一致。脚本逐次核对 CLI 回报的产品、版本和 `source=target`，将它们写入该次审计的 `target_version` 字段。每次审计后再读夹具，验证审计前后的目录与数据事实一致，然后执行原生对照。

## 逐用例归因

表中单元格为 `旧版裁决/退出码 → 新版裁决/退出码`。仅列一个值表示两端一致。30 组版本对照中，默认策略有 7 组差异，共享策略有 8 组差异。以下差异均符合已有决策，本组用例未发现需修复的回归。

| 场景与对照 | 原生结果 | 默认策略 | 共享策略 | 归因 |
| --- | --- | --- | --- | --- |
| 分区根 `SET (fillfactor=5)` | `42809` | review/0 → reject/1 | review/0 → reject/1 | 新版依据根表身份报告 blocker，根表限制优先于 heap 值域检查。 |
| 分区根 `RESET (fillfactor=80)` | `42601` | pass/0 → reject/1 | pass/0 → reject/1 | 新版对已绑定的根表报告带值 RESET blocker。 |
| 分区根 `RESET (fillfactor)` | 成功 | pass/0 → review/0 | pass/0 → review/0 | 新版报告 `target_table.pg_heap` 缺口，覆盖从 `complete` 转为 `unverified`。 |
| 分区根 `SET (toast.autovacuum_enabled=false)` | 成功 | review/0 | review/0 | 覆盖从 `complete` 转为 `unverified`。新版报告同一缺口，两版均有通用 warning。 |
| `TRUNCATE small, big` | 两张表清空 | reject/1 | pass/0 → reject/1 | `big` 估算 30 行，第二个显式目标现在也受每表限制。默认禁令两版均触发。 |
| `TRUNCATE big, small` | 两张表清空 | reject/1 | reject/1 | 两版均检查第一个目标 `big`，共享策略结果不受这次修正影响。 |
| `TRUNCATE` 两张表均未超过 10 行 | 两张表清空 | reject/1 | pass/0 | 单表阈值不累加两表行数。默认禁令两版均触发。 |
| `TRUNCATE ... CASCADE` 有引用表 | 三张相关表清空，无关表保留 | reject/1 | pass/0 → review/0 | 新增 `ddl.table.truncate.cascade.warn`，`dependents=2`。默认策略还有原禁令。 |
| 分区叶 `TRUNCATE ONLY ... CASCADE` | 叶表清空，无关表保留 | reject/1 | pass/0 | 没有扩展依赖范围，两版均无 CASCADE warning。 |
| MySQL 8.4 删唯一父表外键支撑索引 | `1553` | pass/0 → review/0 | pass/0 → review/0 | 新版绑定可见的入向外键并报告依赖 warning。 |
| MySQL 8.4 删有备用键的子表索引 | 成功，外键保留 | pass/0 | pass/0 | 已观察到替代索引，两版均只报告索引操作 notice。 |
| MySQL 8.4 同一唯一支撑索引，离线审核 | `1553` | review/0 | review/0 | 两版均缺表存在及索引事实，原生对照仍使用同版数据库。 |
| TiDB 8.5 删唯一父表外键支撑索引 | `1553` | pass/0 → review/0 | pass/0 → review/0 | 新版绑定可见的入向外键并报告依赖 warning。 |
| TiDB 8.5 删有备用键的子表索引 | 成功，外键保留 | pass/0 | pass/0 | 已观察到替代索引，两版均只报告索引操作 notice。 |
| TiDB 8.5 同一唯一支撑索引，离线审核 | `1553` | review/0 | review/0 | 两版均缺表、索引与表缓存事实，原生对照仍使用同版数据库。 |

对应决策包括 [分区根存储参数](../../docs/decisions/2026-11-18-postgresql-table-reloptions.md#partition-roots)、[显式 TRUNCATE 每表限制](../../docs/decisions/2026-11-29-postgresql-truncate-explicit-row-limit.md)、[CASCADE 依赖计数](../../docs/decisions/2026-11-30-postgresql-truncate-cascade-dependents.md) 和 [独立 DROP INDEX 外键依赖](../../docs/decisions/2026-11-21-mysql-tidb-drop-index-dependencies.md)。
