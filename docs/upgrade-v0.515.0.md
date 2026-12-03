# DeltaScope v0.515.0 升级指南

升级前，用同一份迁移 SQL、相同的目录事实和相同的 `--fail-on` 设置对照 `v0.514.0` 与 `v0.515.0`。优先检查下面三类语句。回放使用 `--fail-on blocker`，因此 warning 可以把裁决改为 `review`，退出码仍为 0。

| 迁移场景 | v0.515.0 的实测变化 | 上线前核对 |
| --- | --- | --- |
| PostgreSQL 17 分区根 `ALTER TABLE` | 默认策略下，`SET (fillfactor=5)` 从 `review/0` 变为 `reject/1`，`RESET (fillfactor=80)` 从 `pass/0` 变为 `reject/1`。 | 确认目标是根表还是叶表。适用于叶表的存储选项应针对叶表，RESET 只写参数名。 |
| 同一分区根上的无值 `RESET` 和 TOAST 选项 | `RESET (fillfactor)` 从 `pass/0` 变为 `review/0`。`SET (toast.autovacuum_enabled=false)` 两版均为 `review/0`。两条语句在 PostgreSQL 17.7 均执行成功，但审核覆盖均从 `complete` 变为 `unverified`。 | 即使退出码为 0，也要查看新出现的 `target_table.pg_heap` 证据缺口。 |
| PostgreSQL 17 `TRUNCATE` | 如果策略启用了 `ddl.table.truncate.rows.max_count`，列表中后面的已绑定表也参与每表比较。在共享策略的测试中，第二个表的 30 行估算超过上限 10，结果从 `pass/0` 变为 `reject/1`。`CASCADE` 证明有额外外键依赖时会新增 warning，已有的通用 TRUNCATE 禁令仍按配置生效。 | 核对每个显式目标及其估算值，按审核结果确认 CASCADE 要清空的范围。用受控环境验证行数和运行影响。 |
| MySQL 8.4、TiDB 8.5 独立 `DROP INDEX` | 对目录可证明的唯一外键支撑索引，新版可由 `pass/0` 转为 `review/0`，并报告 `ddl.drop_index.foreign_key.warn`。有备用键的对照继续通过。离线指定 MySQL `8.4.10` 或 TiDB `8.5.0` 时，两版均因缺少目录事实而返回 `review/0`、`unverified`。 | 删除前查清表的外键和可用替代索引。入向外键警告取决于连接能看到的目录事实。 |

如需复核某项变化，先用两版默认策略对照，再用两版都能加载的同一份显式策略回放。比较 **裁决、finding 的规则 ID 和级别、覆盖状态、证据缺口以及退出码**。报告中的告警和缺口可用于上线判断，原生成功或拒绝以独立对照为据。

已入库的回放覆盖 15 个用例、60 次审计。默认策略有 7 组差异，共享策略有 8 组差异，均与各自原生对照和既有决策吻合。复跑命令、发行包校验和逐用例明细见 [升级对照回执](../testdata/upgrade-v0.515.0/README.md)。 [v0.515.0 发行说明](releases/release-notes-v0.515.0.zh-CN.md)
