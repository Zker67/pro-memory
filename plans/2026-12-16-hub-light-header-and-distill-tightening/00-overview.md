# Hub 轻静态头与首轮子项目挂载 + 提炼写入收紧 `[done]`

## 背景与目标

基于 2026-12-16 对 `wake.db` 与 `state.db` 的交叉实测，暴露出两个相互放大的结构性低效：

1. **Hub 根目录开场噪音大、子项目记忆沉睡**：
   - 近 14 天 **66.8%（264/395）** 的主会话发起于 `IndieArk`（177）和 `Zker67`（87）两个 `role=hub` 根目录，但实际讨论的是具体子项目（`14-social-hub`、`12-aigc-studio`、`pro-memory`、`20069` 等）。
   - 当前 `buildSessionStartContext` 在 Hub 下仍全量硬灌 `[Project Notes: IndieArk]`（4KB / 29 条里混杂大量单一子项目细节）与 `BootIndex`，导致在 Hub 聊 A 项目时开场灌入 B 项目噪音；与此同时，多个活跃子项目库（`20067` 176 条、`tessera` 144 条、`20069` 92 条、`vibe-atlas` 64 条）处于 **0 召回 0 采纳** 的沉睡状态。
2. **写入过宽导致 9 天膨胀 1,496 条活跃记忆，95.8% 项目记忆从未被召回**：
   - 真实采纳转化率显示：`preference`（32.4%）、`workflow`（26.1%）、`pitfall`（22.7%）与稳定 `decision`（22.2%）复利最高；而 `planned` 囤积了 154 条且 **采纳率 0.0%**，另有 80+ 条“已修复待提交 / 0.x.y 已打包 / 测试全绿 / 评审 95 分”类短命进度快照挤占 `notes.md` 黄金槽位。

本计划目标：

1. **读侧提准**：`role=hub` 会话改用“轻静态头 + 首轮命中子项目后按需挂载”，减少无关上下文注入并激活沉睡子项目记忆库；
2. **写侧提纯**：收紧提炼 Prompt 准入（拒写短命过程快照、克制写入 `planned`）并将默认 `planned` TTL 从 30 天压到 7 天，把记忆预算集中到高复利条目。

## 范围与非目标

**包含**：
- `internal/config/config.go`：新增 `injection.hub_light_header`（默认 `true`）与 `injection.hub_mount_max_lines`（或复用合理预算），并将 `DefaultPlannedTTLDays` 由 `30` 收紧为 `7`。
- `internal/hook/runtime.go`、`internal/store/`、`internal/recall/`：实现 Hub 轻静态头与首轮子项目挂载（含同会话去重与防重读提示）。
- `internal/llm/consolidator.go`：收紧系统提示词与输出约束，明确拒绝一次性过程快照并收紧 `planned` 准入；同步回归测试。
- 同步更新 `docs/architecture/design-principles.md`、`docs/api.md` 与 `docs/operations.md`。

**不包含**：
- 不修改 Codex Hook 安装/覆盖率检查（归属 Codex 覆盖率计划）。
- 不修改 `sync.lock`、挂起批次 CLI/GUI 与 `filter.go` 工具壳过滤（归属同步管道健壮性计划）。
- 不自动删除用户已存在的历史记忆（已有过期 `planned` 走现有 `tidy --hygiene` / `tidy --apply` 审校流程）。

## 当前事实与不变量

1. **当前代码触点**：
   - `internal/hook/runtime.go`：`buildSessionStartContext`（L706–L752）负责组装 `SessionStart` 静态头；`EventPrompt`（L287–L416）负责每轮调用 `recall.NewEngine(...).Recall(...)` 并注入卡片。
   - `internal/store/`：`inject_state` 表已按 `session_id` 记录 `injected_fact_ids` / `attributed_fact_ids` / `used_fact_ids`。
   - `internal/llm/consolidator.go`：L832–L890 与 L1007 为提炼系统提示词与输出约束。
   - `internal/config/config.go`：L34 定义 `DefaultPlannedTTLDays = 30`，L121/L754 已支持 `sync.planned_ttl_days`（`0` 禁用）。
2. **核心不变量**：
   - `SessionStart` 必须保持**字节级确定性**（保 Prompt Cache 前缀命中）与零模型调用，且保留防重读声明与优先级声明（`user request > repo rules & codebase > pro-memory`）。
   - `EventPrompt` 必须遵守硬超时熔断与 fail-open；跨项目卡片与挂载内容须带明确来源标记（`ref:<project>` 或 `[Mounted Project Notes: <name>]`），防止将其他项目的端口/命令/规则误用到错误仓库。
   - 不破坏单项目根目录（`role=project`）现有 `SessionStart` 静态头行为。

## 并行协作边界

本计划可与以下两份计划并行分派给不同 Agent 执行：
- [Codex Hook 0 覆盖率排查修复与 `doctor` 真实覆盖率审计](../2026-12-16-codex-hook-and-coverage-audit/00-overview.md)
- [同步管道健壮性修复](../2026-12-16-sync-pipeline-resilience/00-overview.md)

**共享文件提醒**：
- `internal/hook/runtime.go`：本计划只改 `buildSessionStartContext` 与 `EventPrompt` 的 Hub 轻静态头/子项目挂载逻辑，不碰 Codex 协议字段适配。
- `internal/config/config.go`：本计划新增 `injection.hub_light_header` 及调整 `DefaultPlannedTTLDays`，尽量集中改动避免与无关配置键冲突。

## 阶段索引

| 阶段 | 文档 | 状态 | 核心交付 |
| --- | --- | --- | --- |
| 01 | [Hub 轻静态头与首轮子项目按需挂载](./01-hub-light-header-and-subproject-mount.md) | `[done]` | `role=hub` 开场仅注入轻静态头；首轮命中子项目后按需挂载其核心笔记并会话级去重 |
| 02 | [提炼写入收紧与 `planned` 7 天短 TTL](./02-distill-tightening-and-planned-ttl.md) | `[done]` | 禁写短命过程快照、克制 `planned` 提炼、默认 `planned_ttl_days=7` 及单测验证 |

## 验证标准

- `go vet ./...` 与 `go test -timeout 60s ./internal/hook/... ./internal/recall/... ./internal/store/... ./internal/llm/... ./internal/config/...` 全绿。
- 实测在 `role=hub`（如 `C:\Vibe_Coding\IndieArk`）触发 `SessionStart`：输出仅含 `[Global Profile]` + 极简 Hub 边界，体积显著缩小且不再灌入具体子项目杂烩笔记。
- 实测在 Hub 会话首轮发与某子项目（如 `12-aigc-studio` 或 `20067`）相关的 prompt：命中该子项目时自动挂载其精简笔记，且同会话后续轮次不重复挂载。
- 在 `consolidator_test.go` 验证提炼系统提示词明确禁止短命快照与泛滥 `planned`，且新写入的 `planned` 记忆默认 `expires_at = now + 7d`。

## 回滚方案

- 运行时无需改代码即可通过 `pro-memory config set injection.hub_light_header false` 与 `pro-memory config set sync.planned_ttl_days 30` 一键切回旧行为。
- 代码侧可按阶段独立回滚 `internal/hook`、`internal/store`、`internal/llm`、`internal/config` 改动。

## 当前状态

`[done]` — 两个阶段已实施（未提交）。

- 根模块 `go vet ./...`、`go test ./...` 全绿；新增 `internal/hook/hub_test.go` 覆盖轻静态头、开关回退、`role=project` 不变、首轮挂载、同会话不重复、单会话上限 2、`reference` / 跨 realm（含 `enforce_realm=false`）拒挂、卡片重复行跳过与 Cursor 延迟交付。
- 实机复测（复制 `~/.pro-memory` 到临时 `PRO_MEMORY_HOME`，关闭自动整理、`recall.mode=local`）：`SessionStart` 输出 `IndieArk` 7607B → 3283B、`Zker67` 7538B → 3300B，`pro-memory` 子项目前后一致；`IndieArk` 根目录首轮问 20067 挂载 `20067-steam-discounts`，同会话再问 20067 不重复，第三轮问 `12-aigc-studio` 挂载第二个；泛泛提问不挂载；含进程启动单次约 0.45 秒。
- 实施偏差：挂载预算用常量（≤12 行 / ≤1536 字节），未新增 `hub_mount_max_lines` 配置键；挂载目标不要求是该 Hub 的直属子目录，只要求同 realm、`active`、`role=project`；`recall.Result` 新增 `RouteConfident`，弱路由只有在本轮召回到该项目事实时才挂载；notes.md 被截断成 `…` 的行也按卡片重复识别。桌面工作台设置页「注入与隔离」补了 `injection.hub_light_header` 开关。
- 未做：真实 Wake 片段的 `pro-memory sync --dry-run` 抽样（会调用真实整理模型，留给用户按需执行）；用户本机 `config.json` 未写 `planned_ttl_days`，新默认 7 天部署后直接生效。
