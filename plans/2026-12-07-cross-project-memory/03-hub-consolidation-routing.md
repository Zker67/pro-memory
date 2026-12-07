# Phase 3：写侧后台整理跨项目分流（Hub 总目录归档）

- **状态**：`[done]`
- **已确认策略**：默认仅允许 `hub -> project` 分流，严禁向 `reference` 仓或 `archived` 项目分流写入；首次整理 `notes.md` 为空时附带通用冷启动线索，0 额外 LLM 调用补齐定位。
- **依赖**：[Phase 1](./01-project-registry.md)（可与 Phase 2 解耦验证）

## 1. 目标

解决「在 `IndieArk/`、`Zker67/` 等总目录派发具体子项目任务，但记忆全写进总目录」的问题：后台整理时结合会话目录、对话文本与项目注册表，将明确归属于某子项目的决策、踩坑与约定精准写入对应子项目的卡片库与 `notes.md`。

## 2. 涉及文件与模块

- `internal/config/config.go`：新增 `sync.route_from_hub`（默认 `true`）与 `sync.allow_cross_project_write`（默认仅对 `hub` 目录开启，普通项目默认保守不外写，可按需开启）。
- `internal/llm/consolidator.go`：扩展整理 Prompt 与输出 JSON Schema，允许在白名单内指定 `target_project_key` 与归属置信度。
- `cmd/pro-memory/main.go`：`cmdSync` 统计与 `--dry-run` 输出中清晰展示每条卡片的目标归属项目（`routed_to`）。
- `internal/store/reposync.go`：确保被分流写入的子项目若已启用 `.pro-memory/`（`repo` 模式），自动触发该子项目的导出同步。

## 3. 具体步骤

1. **整理前识别候选子项目**：
   - 当某批待整理消息来自 `role='hub'` 目录（或用户开启了跨项目分流）：
     1. 优先取出该 `hub` 下的活跃子项目列表（通过 `parent_key`）以及文本中本地别名命中的活跃项目。
     2. 若配置了 Jev 且子项目数量较多（例如 > 20 个），先用 Jev 针对本段对话从注册表中筛选出 Top 3 相关子项目，避免把几十个项目塞进整理 LLM Prompt 浪费 Token。
2. **拉取对应目标项目的现有活跃卡（防重与纠错）**：
   - 将当前目录 + 候选子项目各自的相关旧卡（按 ID 标注所属项目）送进 `Consolidator`，保证在总目录纠正了子项目 B 的旧结论时，仍能准确触发 `supersede` 标废 B 的旧卡。
3. **扩展 `ConsolidationOutput` 协议（向后兼容）**：
   - `add_facts` 与 `supersede` 新增可选字段 `target_project_key`（留空则默认归属当前会话目录）。
   - **严格白名单校验**：
     - 仅当 `target_project_key` 存在于本次注入给模型的候选注册表白名单中时才允许跨项目落库；
     - 任何不在白名单里的 key（或模型幻觉编造的 key）一律安全回退到当前会话项目，不丢数据、不建脏项目。
4. **目标项目笔记刷新与跨机联动**：
   - 对本轮实际被分流写入新卡/纠错卡的每个子项目：
     - 写前生成 `~/.pro-memory/snapshots/project-<key>-*.md` 快照；
     - 若模型输出了该项目的 `routed_project_notes_md`（映射 `project_key -> markdown`）则按 40 行上限写入，否则调用确定性 `SyncMarkdownFromFacts` 刷新；
     - 若该子项目启用了 `repo` 模式，立即调用 `ExportProjectToRepo` 同步更新其 `.pro-memory/notes.md` 与 `.pro-memory/facts.jsonl`。
5. **`--dry-run` 可观测性**：
   - `pro-memory sync --dry-run` 输出清晰列出“源会话目录 → 目标归属项目 → 新增/作废卡片预览”，方便用户先验再放行。

## 4. 成功标准

- 在 `IndieArk/`（标记为 `hub`）的一段模拟对话里，同时讨论了“工作区全局约定”和“子项目 B 的部署踩坑”：
  - 全局/工作区级结论留在 `IndieArk`；
  - 子项目 B 的部署踩坑精准写入 B 的 `facts` 并刷新 B 的 `notes.md`；
  - 纠正子项目 B 已有旧卡时，旧卡正确标为 `superseded` 且 `superseded_by` 指向新卡。
- 模型输出非法 `target_project_key` 时，测试验证安全回退至源项目且不报错中断整批 `sync`。
- `go test ./internal/llm/... ./internal/store/...` 全绿。

## 5. 失败分支与回滚点

- 配置 `pro-memory config set sync.route_from_hub false` 即可彻底关闭分流，全部写回会话所在目录。
- 任意子项目 `notes.md` 被误更新时，可从 `~/.pro-memory/snapshots/` 恢复，并通过 `pro-memory forget <id>` 撤销误写卡片。

## 6. 待确认问题

- 普通子项目 A 里聊到子项目 B 的事情时，写侧是否默认**禁止**跨项目落库（只允许 `hub` 总目录向子项目分流），以防止日常开发里不小心把 A 的讨论写歪进 B？（建议默认仅允许 `hub -> 子项目` 分流，更安全。）
