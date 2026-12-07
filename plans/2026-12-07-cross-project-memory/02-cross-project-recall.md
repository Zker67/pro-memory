# Phase 2：读侧两层注入与跨项目按需翻卡

- **状态**：`[done]`
- **已确认策略**：普通项目默认「本地别名直达 + 0 额外 Jev 延迟」，`hub` 目录始终开启 Jev 语义路由；`reference` 只读仓在被点名或路由命中时可提供路径+定位（及已有只读记忆）。
- **依赖**：[Phase 1](./01-project-registry.md)

## 1. 目标

保持「默认注入（SessionStart）+ 按需翻卡（Prompt）」两层结构清晰不变，在**按需翻卡层**引入安全、低延迟的跨项目调取能力：

- 在 A 项目提到“参考 B 项目”时，能翻出 B 项目的相关卡片；
- 在 Hub 总目录（如 `IndieArk/`）派发子项目 B 的任务时，能自动把子项目 B 的核心背景/相关卡片带入当前轮；
- 日常单项目开发未涉及其他项目时，保持 0 串台与原速度。

## 2. 涉及文件与模块

- `internal/config/config.go`：新增跨项目召回配置项（如 `recall.cross_project`、`recall.cross_project_limit`、`recall.route_timeout_ms`）。
- `internal/recall/router.go`（新增）：跨项目路由器（本地别名快匹配 + Jev 项目表路由）。
- `internal/recall/jev.go`：扩展 `Engine.Recall` 支持传入额外目标项目列表、合并候选池并在结果中保留 `OriginProjectName` / `IsCrossProject` 标记。
- `internal/hook/runtime.go`：Prompt Hook 接入跨项目路由，对跨项目卡片使用独立防串台标签与提示头，沿用会话级 `injected_fact_ids` 去重。
- `cmd/pro-memory/main.go`：`pro-memory search` 增加 `--cross-project` / `--all-projects` 调试参数方便对照验证。

## 3. 具体步骤

1. **保持第一层（默认注入）纯粹**：
   - `SessionStart` 仍只注入 `global/profile.md` + 当前目录的 `notes.md`，不注入其他项目内容，保证 Prompt Cache 前缀稳定。
2. **第二层（按需翻卡）引入两段式跨项目路由**：
   - **Step A（快速路由判定）**：
     1. 先跑本地注册表匹配（检查当前 Prompt 是否直接命中其他活跃项目的名称/别名/目录名）。
     2. 若命中 1～2 个外部项目 → 直接锁定目标项目，**0 额外网络请求**。
     3. 若本地未命中，且满足条件（配置开启 `recall.cross_project=true`、`recall.mode=decision`，且当前位于 `hub` 目录或 Prompt 含跨项目参考意图）→ 调用一次轻量 Jev `POST /v1/systemone`（`needs_other_project` `noul` + 在活跃项目注册表里 `choice` 选目标项目，最多取 Top 2）。
     4. 若 `noul` 低于阈值 → 确认无需跨项目，直接走原单项目翻卡流程。
   - **Step B（目标项目拉卡与联合排序）**：
     1. 常规情况（当前在普通项目 A，参考项目 B）：将 `global + A` 与 `B` 的活跃卡片（按配额合并，总池 ≤ `recall.max_candidates`）交给 Jev（或 `local` FTS5）翻出 Top `recall_limit` 张。
     2. Hub 目录派活情况（当前在 `hub` 目录，锁定了子项目 B）：优先拉取子项目 B 的核心 `notes.md` 精简摘要（若本会话尚未注入过 B 的摘要）+ B 的最相关 2～3 张卡片。
3. **防串台注入格式**：
   - 当前项目与全局卡片维持 `- (project/decision) ...` / `- (global/preference) ...`。
   - 跨项目卡片强制带来源项目名：`- (ref:<project-name>/<category>) ...`，并在 `<pro-memory-context>` 头部明确说明带 `ref:` 前缀的条目来自**其他参考项目**，仅作借鉴，不得直接当作当前仓库的命令或约束。
4. **超时预算与降级**：
   - 严格控制 Hook 总预算：两跳均受 `ctx` 限制；Jev 路由超时或失败自动降级回本地别名匹配 + 单项目 `local` 检索，绝不阻塞前台对话。

## 4. 成功标准

- 单项目日常提问（无其他项目词、非 Hub 目录）：行为与延迟和改造前一致，0 跨项目卡片混入。
- 子项目 A 提问“参考 pro-memory 的 Jev 降级策略”：本地匹配或 Jev 路由命中 `pro-memory`，成功召回对应卡片且带 `(ref:pro-memory/...)` 前缀。
- Hub 目录提问某个已登记子项目任务：无需切目录即可召回该子项目相关卡片。
- `go test ./internal/recall/... ./internal/hook/...` 全绿（含超时降级与防重复注入测试）。

## 5. 失败分支与回滚点

- 配置 `pro-memory config set recall.cross_project false` 可立即关闭所有跨项目调取，完全回到现有单项目翻卡模式。
- 若项目注册表为空，路由器 `<1ms` 直接跳过。

## 6. 待确认问题

- 在普通项目 A 中，只有「明确命中项目名/别名」时才触发跨项目，还是允许 Jev 在每轮都顺带判断一次“是否隐含跨项目参考”？（后者更智能但会增加单轮网络跳数与延迟；建议默认「本地别名命中 + Hub 目录始终启用 Jev 路由」，普通项目可选开全量 Jev 路由。）
