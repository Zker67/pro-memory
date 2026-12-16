# internal/tidy

记忆治理模块，分两步：先在本地零成本体检，再只把需要判断的少量候选交给整理模型。

| 文件 | 作用 |
| --- | --- |
| `hygiene.go` | 零模型体检：同作用域近重复簇（token 集合 Jaccard ≥ 0.72，倒排索引剪枝）、过期 `planned`、召回 ≥5 次从未采纳、超过 240 字的事实，可选附带注册表失效路径。默认过滤掉用户忽略过的发现（`hygiene_dismissals`），`Options.IncludeDismissed` 全部保留，`Report.Dismissed` 计数。只读。 |
| `dismiss.go` | 发现指纹（类型 + 涉及事实 ID 与归一化正文哈希；过期计划另含到期时间）、各类型默认忽略时长（低采纳 90 天，其余永久）与报告过滤。 |
| `tidy.go` | 把体检候选交给整理模型，得到合并 / 退役提案；提案里出现候选以外的 ID、跨作用域合并或重复 ID 时整批拒绝。应用时旧事实一律标 `superseded`（不物理删除），单项目模式下按需覆写 `notes.md`（覆写前留快照）。 |

调用方：`cmd/pro-memory/tidy_cmd.go`（`pro-memory tidy`）与 `internal/doctor`（`memory_hygiene` 一行汇总）。

设计参考 `lonelyman0108/kioku`（Apache-2.0）的 `hygieneSweep.ts` / `crossMemory.ts`，详见仓库根目录 `NOTICE`。
