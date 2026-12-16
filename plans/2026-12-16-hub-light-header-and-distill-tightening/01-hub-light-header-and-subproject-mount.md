# 阶段 01：Hub 轻静态头与首轮子项目按需挂载 `[done]`

## 目标

改变 `role=hub` 工作区根目录下的两层注入策略：开场不再硬灌大杂烩式的 Hub `notes.md` 与全量 `BootIndex`，改为“轻静态头 + 首轮按意图挂载目标子项目核心笔记”，兼顾低噪音、高 Prompt Cache 命中率与子项目记忆激活。

## 不变量

- 普通项目目录（`role == "project"` 或未注册目录）的 `SessionStart` 行为保持 100% 不变。
- `SessionStart` 仍保持零模型调用、字节级确定性输出，并在头部保留防重读声明与优先级声明。
- `EventPrompt` 总耗时仍严格受 `injection.timeout_ms` / `recall.timeout_ms` 熔断控制，超时 fail-open 返回 `{}`。
- 绝不向跨 `realm` 项目挂载笔记（严格遵守 `realm` 隔离不变量）。

## 涉及文件或模块

- `internal/config/config.go`（新增 `InjectionConfig.HubLightHeader` 默认 `true`，支持 `config set injection.hub_light_header true|false`；新增有界上限如 `HubMountMaxBytes` 或复用合理子项目挂载预算）
- `internal/hook/runtime.go`（`buildSessionStartContext` 判定 `role=hub`；`EventPrompt` 识别首轮命中的目标子项目并按需拼装挂载块）
- `internal/store/`（`inject_state` 新增已挂载子项目记录或复用意图标记，确保同一 `session_id` 对同一子项目只挂载一次；提供读取项目 `role` 的轻量查询）
- `internal/recall/`（若 `RecallResult` 尚未暴露“命中的主目标子项目列表”，补充结构化返回 `MountedTargets` 或从 `res.Facts` / 路由结果中提取高置信目标子项目）
- `internal/hook/runtime_test.go`、`internal/hook/boot_index_test.go`（覆盖 Hub 轻静态头、首轮挂载、同会话不重复挂载、关闭开关回退、Cursor 延迟交付兼容）
- `docs/api.md`、`docs/architecture/design-principles.md`

## 具体步骤

1. **配置与 Hub 角色识别**
   - 在 `internal/config/config.go` 的 `InjectionConfig` 中增加 `HubLightHeader bool`（默认 `true`，兼容旧配置文件缺失时默认开启；支持 `pro-memory config set injection.hub_light_header false` 回退）。
   - 在 `buildSessionStartContext` 中只读查询 `projects` 表判断当前 `proj.Key` 是否为 `role == "hub"`（若未命中或出错则按普通项目处理，fail-safe）。
2. **实现 Hub 轻静态头（`SessionStart`）**
   - 当 `cfg.Injection.HubLightHeader && isHub` 时：
     - 保留 `[Global Profile]`（`global/profile.md`）；
     - 不再整块灌入庞大的 Hub `notes.md` 与 `BootIndex`；改为输出极简的 `[Workspace Hub: <Name>]` 提示块（仅包含该 Hub 注册表中的一句话 `summary` + 若存在明确标记为 Hub 级规则的少量精简条，或直接说明“子项目记忆将在首轮明确目标项目后按需挂载”）；
     - 保留相同的头部优先级声明与尾部 `sha256` digest，确保静态前缀字节级稳定。
3. **实现首轮子项目按需挂载（`EventPrompt`）**
   - 当当前目录为 `role == "hub"` 且 `cfg.Injection.HubLightHeader` 开启时：
     - `engine.Recall(...)` 完成跨项目路由与召回后，识别本轮命中的**明确目标子项目**（仅限同 `realm`、非 `reference` 的 `role=project` 子项目，优先取本轮召回事实所属项目或高置信路由目标，单轮最多挂载 1 个主目标子项目、单会话最多挂载 2 个，防止单轮注入膨胀）。
     - 若该 `targetKey` 尚未在当前 `sessionID` 下挂载过：读取该子项目的有界 `notes.md`（截断在轻量预算内，例如 ≤ 12 行 / ≤ 1.5KB，并跳过与本轮已召回卡片完全重复的行），以清晰区块 `[Mounted Project Context: <Name> | path=<Root>]` 拼装在本次 `EventPrompt` 返回的 `<pro-memory-context>` 中。
     - 将 `mounted:<targetKey>` 记录到 `inject_state`（可复用 `injected_fact_ids` 或新增独立列，推荐复用带前缀标记以零 schema 迁移成本），保证后续轮次不重复挂载，同时把该子项目 `notes.md` 纳入后续轮次 `staticCache` 去重。
     - 兼容 Cursor 延迟交付通道（随 `StagePendingDelivery` 一起在首次合格工具结果原子交付）。
4. **单测与效果验证**
   - 新增单元测试覆盖：
     - `role=hub` 开启 `hub_light_header=true` 时 `SessionStart` 不再输出 Hub `notes.md` 杂烩与 `BootIndex`；
     - `role=hub` 关闭 `hub_light_header=false` 时完全回退为旧行为；
     - `role=project` 不受 `hub_light_header` 影响；
     - Hub 会话首轮提到子项目 A 时挂载 A 的精简笔记；第二轮再聊 A 不重复挂载；聊到 `reference` 仓或不同 `realm` 仓时不触发挂载。
   - 在本机 `C:\Vibe_Coding\IndieArk` 根目录跑 `hook --event session-start` 与模拟 `hook --event prompt` 实测对比输出字节数与相关性。

## 验收标准

- `go test -v -timeout 60s ./internal/hook/... ./internal/recall/... ./internal/store/...` 全绿。
- Hub 根目录 `SessionStart` 注入体积显著降低，且无关子项目记忆不再出现在开场上下文中。
- 在 Hub 根目录提问具体子项目（如 `20067` / `12-aigc-studio`）时，首轮即可获得该子项目核心笔记，且同会话第二轮不重复输出。

## 失败分支与回滚点

- 若首轮 prompt 意图模糊未命中任何明确子项目：不强行挂载任何子项目，保持本次召回结果原样（宁缺毋滥）。
- 随时可通过 `pro-memory config set injection.hub_light_header false` 零重启回退。
