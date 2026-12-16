# Phase 3：体检瘦身工作台、同步日志监控与项目/场域治理

- **状态**：`[done]`
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

把原本藏在命令行和日志文件里的“后台治理”完全可视化、透明化：
1. **体检与整理页（Tidy & Sync）**：一键运行零 LLM 体检、异步拉起 LLM 瘦身提案并用 `editor.DiffView` 审校后安全应用；直观查看 `sync` 队列水位、`sync.log` 异常记录并支持一键同步与挂起批次重试。
2. **项目与场域页（Projects & Realms）**：可视化管理 `projects` 注册表、`realm` 隔离分组（修改 Hub `realm` 时明确提示受影响继承子项目）、扫描目录、`repo` 跨机模式开关与失效目录清理。

## 2. 涉及文件与模块

- `gui/views/tidy/view.go`：体检与整理主视图（顶部动作条 + 上下/左右分栏：左侧体检分类与队列水位，右侧详情与审校区）。
- `gui/views/tidy/hygiene_pane.go`：
  - 零 LLM 体检结果分组展示：`近重复簇`、`过期计划`、`高注入未采纳`、`超长条目`、`失效项目`；
  - 范围切换（当前选中项目 / 全部项目 / 含全局）；
  - 针对「过期计划」行内提供「复核续期」与「遗忘删除」，针对「高注入未采纳」提供「遗忘删除」，针对「失效项目」直达清理确认。
- `gui/views/tidy/proposal_pane.go`：
  - 点击「生成瘦身提案」在后台 goroutine 运行 `tidy.Plan`（展示真实运行态 Spinner + 可取消 `context.CancelFunc`）；
  - 提案返回后展示合并簇清单（旧事实列表 → 合并后新事实）、拟退役列表，若包含 `project_notes_md` 变更则用 `editor.DiffView`（`Editable: true`）并排展示差异并允许用户微调新笔记后再点「应用提案」；
  - 应用完成后立即刷新体检结果、弹出顶部居中 Toast 汇报合并/退役数量。
- `gui/views/tidy/sync_pane.go`：
  - 同步队列状态条（`待处理 Hook 队列` / `待整理批次` / `挂起批次` / `上次同步时间`）；
  - 「立即同步」「恢复挂起批次（`--retry-failed`）」按钮（后台执行，禁用重入）；
  - `sync.log` 结构化列表（按时间倒序展示最近 100 条，高亮 `warn`/`error`、`content_policy_violation` 拆分、`llm_param_downgrade` 降级与 `output_truncated` 截断记录，支持按级别筛选与复制详情）。
- `gui/views/projects/view.go`：
  - 顶栏：搜索过滤、`realm` 筛选（全部 / `personal` / `indieark` / 未分组）、按钮「扫描目录」「清理失效项目（`prune`）」；
  - `ui.Table` 表格展示：项目名称、角色（`project` / `hub` / `reference`）、场域 `realm`、跨机模式（`repo` / `local`）、状态（`active` / `archived`）、活跃记忆数、本地路径；
  - 选中行按需滑出/展开右侧详情编辑栏（可关闭）：修改 `role`、`realm`、`status`、`aliases`、`summary`，以及一键「启用/同步/关闭 `.pro-memory/` 跨机模式」「冷启动生成画像（`bootstrap`）」。
  - **Hub `realm` 变更保护**：当修改 `role=hub` 项目的 `realm` 时，保存前通过 `pkg/app` 查出当前继承该旧 `realm` 的子项目数量，在确认弹窗中明确告知“将同步更新 N 个继承子项目的场域（单独设过其他场域的子项目保持不变）”。
- `gui/views/projects/scan_modal.go`：调用 `mygo.Dialog.Open`（目录选择模式）选根目录，配置角色、扫描深度（1..5）、默认 `realm` 与是否标记为 Hub，先 `dry-run` 列出待登记目录预览再一键确认写入。
- `gui/views/tidy/tidy_test.go` & `gui/views/projects/projects_test.go`：基于 `ui.Tester` 与 mock LLM 的无头交互测试。

## 3. 具体实施步骤

1. **实现零 LLM 体检与同步日志页**：
   - 打开「体检与整理」页时自动跑一次零 LLM `tidy.Inspect`（毫秒级，不阻塞首屏），并加载 `sync` 状态与最近 `sync.log`。
   - 后台异步操作（`tidy.Plan`、`sync`、`retry-failed`）统一经可控 `context.Context` 执行，结果通过 MyGo 主线程安全更新信号，避免跨线程直接操作 UI 元素。
2. **实现 LLM 瘦身提案审校与 `DiffView` 微调**：
   - 当模型未配置时禁用「生成瘦身提案」按钮并在按钮旁轻提示前往「设置 › 模型与召回」配置（零 LLM 体检始终可用）。
   - 支持用户编辑 `DiffView` 右侧的新 `notes.md`，点「应用提案」时以用户微调后的文本落库（仍走 `SnapshotFile` 与 `WriteBoundedMarkdownWithBytes`）。
3. **实现项目与场域表格治理**：
   - 接入 `projects` 列表、按需详情编辑、Hub `realm` 联动数量预览、系统目录选择扫描（`dry-run` → 确认）、`repo` 跨机模式一键启停与 `prune` 失效清理预览。
4. **补齐无头测试**：
   - 覆盖零 LLM 体检展示与就地处理、mock LLM 瘦身提案 Diff 预览与应用、Hub 改 `realm` 联动子项目确认流、`prune` 预览与清理。

## 4. 成功标准

- 无 LLM 配置下，体检页零报错正常运行并可就地 `Verify` / `Forget`。
- 耗时操作（LLM 瘦身、`sync`、`scan`）期间界面完全响应且支持取消，完成后列表与计数即时刷新。
- Hub 修改或清空 `realm` 时正确显示受影响子项目数并在确认后同步更新表格。
- `go -C gui test -timeout 60s ./...` 全绿。

## 5. 失败分支与回滚点

- `tidy.Plan` 失败或被取消时不写任何数据，仅弹出清晰 Toast 告知失败原因（如鉴权失败、超长或模型未配置）。
- `tidy.Apply` 全部采用 `superseded`（不物理删行）+ `SnapshotFile` 滚动备份，发现误合并可在记忆页快照历史恢复笔记并在事实列表查看原记录。

## 6. 待确认问题

- 无阻断项。
