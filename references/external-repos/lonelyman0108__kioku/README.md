# lonelyman0108/kioku 参考笔记

[返回外部仓库](../README.md) · [版本差异与当前实现](./delta.md)

[2026-12-30 第三阶段复核](../2026-12-30-shared-memory.md#kioku-的纠错与撤回)记录了版本冲突、删除时处理关联候选和原生格式的适用范围。

## 2026-12-29 核对

最新正式版为 [v1.5.0](https://github.com/lonelyman0108/kioku/releases/tag/v1.5.0)（`8e4cde1`），默认分支为 [main](https://github.com/lonelyman0108/kioku/commit/87b0f8b279d99d6dcde37173e47d969171f856b6)（`87b0f8b`）。自原参考点起共 10 个提交，其中 7 个检索与整理改动已被上游整体撤回。净变化只涉及 3 个文档文件，没有新增运行时代码。后续参考应以核对当时的主分支和正式版为准，并保留移植时实际采用的提交及许可记录。

当前 pro-memory 已提供[可选的只读历史 MCP](../../../docs/history.md)，保留 CLI、Hook 和 Skill。下文的“零 MCP”描述原选型时的产品状态。

## 2026-12-16 原参考点

- **上游仓库**：<https://github.com/lonelyman0108/kioku>
- **查阅 Commit**：`4634f1a4607486d86089f41a53b243180bee4d25`（2026-12-14，`feat(hygiene): 精简结构检查面板、补齐断链摘录与常驻提醒并收口入口 (#331)`）
- **查阅日期**：`2026-12-16`
- **许可证**：`Apache-2.0`（含 `NOTICE`，部分思路源自 MIT 许可的 `FFatTiger/lore`）
- **关联计划**：[2026-12-16 Kioku 启发升级计划](../../../plans/2026-12-16-kioku-inspired-upgrades/00-overview.md)
- **落地状态**：2026-12-16 下表“采纳”各项已全部实现，移植归属见仓库根目录 [NOTICE](../../../NOTICE)，实施偏差见计划 §8

## 为什么参考它

`kioku` 是面向单人多设备、多 Coding Agent 的自托管长期记忆与托管凭据服务（Node 22 + PostgreSQL/pgvector/zhparser + Vue 3 + 11 个 MCP 工具）。其整体架构明显重于 `pro-memory`（Go 单二进制 + SQLite + 极薄 Hook + 零 MCP），但在**召回质量闭环、防退化治理、精确检索、LLM 兼容韧性与出站查询脱敏**上沉淀了大量经过实战打磨的纯算法和工程细节，可直接以 Go/SQLite 轻量化移植吸收。

## 许可证与代码复用边界

- `kioku` 采用 **Apache-2.0**，`pro-memory` 采用 **MIT**。
- 语言与存储栈不同（TypeScript + PostgreSQL vs Go + SQLite），不存在整文件拷贝；对计划中涉及**算法逻辑、正则规则或数据结构实质性移植**的模块（如 `exactSearch.ts`、`llmJson.ts`、`compatibilityCache.ts`、`retrievalEvalMetrics.ts`、`secretScrubber.ts`），实施时必须在对应 Go 文件顶部注释注明上游仓库、文件路径、commit SHA 与 Apache-2.0 来源，并在 `pro-memory` 根目录维护 `NOTICE` 文件保留上游版权归属。

## 可借鉴点与上游精确路径对照

| 主题 | 上游做法 | 上游精确路径与关键符号 | `pro-memory` 适配结论 |
| --- | --- | --- | --- |
| 召回采纳归因 | `prompt.submit` 记下注入短 ID；后台摘要零额外 LLM 成本产出 `used_short_ids`；单条批量 UPDATE 累加注入/采纳计数且不改 `updated_at` | `apps/server/src/extraction/recallAttribution.ts`（`recordRecallAttribution`、`normalizeRecalledShortIds`）<br>`apps/server/src/extraction/prompt.ts`（`buildRecalledBlock`、`ParsedEpisodeSummary.usedShortIds`） | **采纳（Phase 1）**：复用现有 `inject_state.injected_fact_ids` + 后台 `Consolidator` 返回 `used_fact_ids`，写入 `facts.recalled_count` / `used_count` / `last_recalled_at` |
| 驳回/删除防复活墓碑 | 驳回的整理建议在 30–180 天保留轻量 `fingerprint` 墓碑，防止后台重复复活 | `apps/server/src/jobs/cleanup.ts`（`REJECTED_TOMBSTONE_RETENTION_DAYS = 180`） | **采纳（Phase 1）**：复用 `facts.status='deleted'` + `content_hash`，180 天内注入整理器负约束并拦截重复自动入库 |
| 短期有效期与核实时间 | 区分长期记忆与短期 `episode`（14 天过期），记录 `valid_to` / `verified_at` | `apps/server/src/db/schema.ts`（`entries.validTo`、`verifiedAt`）<br>`apps/server/src/access/scope.ts`（`stillValidSql`） | **采纳（Phase 1）**：为 `facts` 增 `verified_at` / `expires_at`，给 `planned` 类默认 30 天 TTL 并新增 `pro-memory verify` |
| 零成本体检与周期整理 | 增量整理与周期深度整理分离；先做零 LLM 成本结构检查再做深度整理 | `apps/server/src/memory/hygieneSweep.ts`（`inspectDeterministicFixes`）<br>`apps/server/src/extraction/crossMemory.ts` | **采纳（Phase 2）**：新增 `pro-memory tidy --hygiene`（零 LLM）与可选 `pro-memory tidy --apply`（LLM 去重瘦身） |
| 三态常驻与独立目录槽 | `boot_mode: none \| index \| full`；`index` 占独立单行目录槽永不抢占全文预算，按场景精准度分桶且全局 ≤ 50% | `apps/server/src/recall/boot.ts`（`classifyBootBucket`、`compilePinnedRows`、`selectCatalogLines`、`BOOT_GLOBAL_BUDGET_RATIO`） | **采纳（Phase 2）**：保持 `profile.md` / `notes.md` 硬上限不变，末尾增加受控独立索引槽（活跃未进笔记事实主题索引 / Hub 子项目速查） |
| 静态场域硬边界（`realms`） | 访问密钥与词条均带 `realms`，检索与写入前在应用层与 SQL 双重硬隔离 | `apps/server/src/access/scope.ts`（`entryRealmConditionSql`、`canReadEntry`、`resolveAllowedRealmsWithFocus`） | **轻量化采纳（Phase 3）**：给 `projects` 表加 `realm`（如 `personal` / `indieark`），跨项目读/写路由严禁跨 `realm` 越界 |
| 精确字面检索 + 居中摘录 | `mode: "exact"` 绕过分词做 `ILIKE` 匹配，纯 ASCII 至少 2 字符，层级排序并裁剪居中单行 `snippet`，0 命中时提示回退混合检索 | `apps/server/src/recall/exactSearch.ts`（`isExactQueryTooShort`、`cropAroundMatch`、`extractExactSnippet`、`shouldHintHybridFallback`、`exactSearchEntries`） | **直接移植算法（Phase 3）**：新增 `pro-memory search --exact` 与 `internal/store/exact_search.go` |
| 检索评测扩展指标 | 度量近重复簇占位率、超额冗余率、不同侧面被挤出率、场景冲突压制率与无关静音率 | `apps/server/src/recall/__tests__/retrievalEvalMetrics.ts`（`NearDuplicateQueryDetail`、`SceneConflictQueryDetail`、`OffTopicQueryCase`） | **直接移植指标（Phase 3）**：补强 `internal/recall/eval_test.go` |
| `<think>` 剥离与括号配平 JSON 解析 | 确定性剥离前置 `<think>` 块 + 字符串状态机括号配平提取首个合法 JSON 对象 | `apps/server/src/extraction/llmJson.ts`（`scanFirstJsonObject`、`extractLlmJsonObject`）<br>`apps/server/src/models/compatibilityCache.ts`（`LEADING_THINK_BLOCK_RE`、`isReasoningUnsupportedError`） | **直接移植算法（Phase 4）**：新增 `internal/llm/json_extract.go` 并在 `internal/llm/client.go` 补单次参数兼容降级 |
| 出站查询剥离密钥（不插占位符） | 查询发往外部模型前，在 32KB 窗口内剥离密钥为空格而非 `[REDACTED]`，避免占位词污染语义匹配 | `apps/server/src/credential/secretScrubber.ts`（`prepareEmbeddingQuery`、`mergeRedactSpans`、`applyRedactSpans`） | **直接移植思路（Phase 4）**：在 `internal/redact/redact.go` 新增 `StripSecretsForQuery`，接入 `internal/recall/jev.go` 出站链路 |

## 界面结构参考（2026-12-16 追加）

第一轮只借鉴了后端机制。用户对照 Kioku 的界面后决定，桌面工作台的布局和信息结构也系统地向它学习，见计划 [2026-12-16 桌面工作台按 Kioku 布局重构](../../../plans/2026-12-16-kioku-style-workbench/00-overview.md)。**落地状态**：2026-12-16 下表各项已在代码中实现（待用户视觉验收），实际做法和计划不一样的地方见该计划的 [实施报告](../../../plans/2026-12-16-kioku-style-workbench/09-implementation-report.md) §3。只学结构和视觉令牌，不搬 Vue 代码（技术栈不同）。下表路径都相对上游 `apps/web/src/`。

| 主题 | 上游路径 | 采纳方式 |
| --- | --- | --- |
| 外壳：顶栏页签、待处理数、后台任务、随手记 `⌘J`、搜索 `⌘K` | `layouts/ConsoleLayout.vue:407-704`、`components/BackgroundTasksIndicator.vue`、`routes.ts:112-160` | 采纳页签、待处理数、后台任务；**不采纳**随手记，搜索仍是原来顶栏居中的「搜索或跳转」；设置与使用说明仍放在左下角弹窗 |
| 三栏骨架和分级收窄（216 / clamp(304,24vw,356) / 1fr；`<1280` 左栏改抽屉） | `components/WorkbenchShell.vue`、`assets/css/layout.css:9-27, 381-406` | 采纳，另外加上可拖动宽度并记住 |
| 左栏树（全部 / 常驻 / 按需 / 回收站 + 项目 + 预算底部条） | `components/MemoryIndexRail.vue` | 按概念映射采纳（计划 00 §4） |
| 筛选栏、meta 行、筛选 pill、列表行、批量条 | `components/ui/ListFilterBar.vue`、`MemoryList.vue`、`MemoryListRow.vue`、`MemoryFilterPopover.vue`、`memorySort.ts` | 采纳；不用左缘条纹，选中态去掉左竖线 |
| 详情：状态 chip、元信息、小节目录、原位编辑、SaveBar、历史弹窗 | `MemoryEditor.vue`、`MemoryReadMeta.vue`、`MemoryCompactToc.vue`、`MemoryHistoryDrawer.vue` | 采纳；事实的历史改用取代链 |
| 整理审校台：风险分组、决定栏、`A` / `E` / `D` | `pages/InboxPage.vue`、`OrganizeIndexRail.vue`、`DreamSuggestionCard.vue`、`HygieneSweepDrawer.vue` | 采纳，作用对象换成体检发现和瘦身提案 |
| 纸墨令牌：零圆角、无阴影、1px 结构线、整行反色选中 | `assets/css/main.css:8-197`、`theme.ts:178-217`、`primitives.css`、`surfaces.css` | 实施后**撤回**（2026-12-16 用户验收）：只学布局，配色、圆角、阴影与选中态沿用 pro-memory 原有的纸墨色板 |

上面这些调整了下面第 3 条「不采纳 Web 审校台」的范围：不采纳的是「把人工审校作为写入记忆的必经关口」；审校台的**界面结构**用于本地整理页。

## 明确不采纳的部分

1. **C/S 服务端 + PostgreSQL/pgvector + pg-boss 后台队列**：违背 `pro-memory` Go 单二进制、零常驻、`<150ms` 本地 Hook 与 `.pro-memory/` Git 跨机的核心定位。
2. **托管凭据库（`credentials` 表 + AES-256-GCM + `kioku run` + 审计）**：属于正交安全域，不混入记忆引擎，继续坚守 `pro-memory`“脱敏、绝不存凭据”原则。
3. **11 个常驻 MCP 工具与 Web 审校台（Review-first）**：`pro-memory` 已有 `CLI + 极薄 Hook + Skill` 无感闭环与滚动快照回滚，无需常驻 MCP Token 开销或人工工单审校。
4. **正文 `[[m-xxxxxx]]` 双向图谱与断链扫描**：`pro-memory` 存储原子短事实而非长篇 Wiki 文档，双链维护收益低且复杂度高。
