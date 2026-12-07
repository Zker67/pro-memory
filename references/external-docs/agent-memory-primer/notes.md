# 与 `pro-memory` 现有实现的对照分析与改进判断

> 对照基准：`pro-memory v0.3.0`（2026-12-07 源码状态：`internal/llm/consolidator.go`、`internal/store/store.go`、`internal/store/markdown.go`、`internal/hook/runtime.go`、`internal/recall/jev.go`、`internal/collector/filter.go`）。

---

## 一、架构定位与已吻合的核心原则

对照下篇的五大路线，`pro-memory` 已经是一个结构克制的**混合型本地记忆引擎**：
- 吸收了 **文件系统派（Claude Code / Hermes）** 的透明 Markdown、原生容量硬上限（全局 25 行 / 项目 40 行）与按仓库强隔离；
- 吸收了 **中间件派（Mem0）** 的后台异步抽取与原子事实库（`facts`）；
- 吸收了 **Letta Sleep-time / ChatGPT Dreaming** 的脱离式空闲后台整理（`sync --background --wait-idle`）；
- 吸收了 **Zep** 的冲突软失效（`status='superseded'` + `superseded_by`）不物理删除历史。

### 已做得扎实的能力（继续坚持）
1. **黑盒窄接口，零 MCP 负担**：95% 自动闭环由极薄 Hook 完成，Skill 只管 5% 显式增删查，完全符合“接口窄而稳定、保护注意力预算”。
2. **保前缀缓存的交接设计**：`SessionStart` 只注入静态头并带防重读声明；动态召回仅附着于 `Prompt` 且按 `session_id + prompt_hash` 与 `injected_fact_ids` 去重。
3. **先滤作用域再召回**：所有 SQL / FTS5 / Jev 候选池严格限定 `scope='global' OR project_key=?`，无跨项目串台风险。
4. **原生容量上限 + 拒答能力**：Markdown 物理行数截断防膨胀；`decision` 模式（Jev）已内置 `needs_memory`（`noul`）拒答门禁与 `how_many` 截断。

### 刻意不采纳的方向（防止过度工程化）
- **不引入外部向量数据库 / 图数据库（如 Neo4j / Qdrant）**：Letta 基准与实际 Coding 场景已验证，在个人单机跨仓规模（单项目通常几十到数百条高密原子事实）下，SQLite WAL + FTS5 + 可选 Jev 全池重排 + 有界 Markdown 足以覆盖绝大多数召回需求；保持 Go 单二进制零依赖是核心竞争力。
- **不替代宿主短期上下文压缩**：工作记忆压缩/摘要与子 Agent 隔离属于宿主 Harness 职责，`pro-memory` 只做跨会话长期记忆及与宿主的轻量交接。
- **不替代团队正式资产**：规范、SOP、通用踩坑与计划仍归 `AGENTS.md` / `.agents/rules/` / `.exp/` / `plans/`。

---

## 二、逐条数据流暴露出的真实缺口与改进方向

### P0（高价值、低耦合、优先推进）

#### 1. 整理器历史比对盲区：补齐“相关旧事实召回”+ `UPDATE` 操作
- **现状问题**：`internal/llm/consolidator.go` 每次只按 `updated_at DESC` 读取最近 40 条全局 + 60 条项目 `active` 事实送进整理器；`store.AddFact` 仅做 `lower(trim(content))` 精确字符串去重。一旦项目事实超过 60 条，更早的旧决策不再进入整理视野，永远无法触发 `supersede`，导致“旧事已变但检索出来仍当真”。同时缺少 `update` 语义，细微补充只能裂变新 ID 或整条替换。
- **改进方向**：
  - 整理前先对 `rawInput` 跑一次本地 FTS5 召回（Top 20~30），与“最近 N 条”去重合并后再喂给整理器，专治长周期项目的陈旧冲突与同义重复；
  - 借鉴 Mem0 的 `ADD / UPDATE / DELETE / NOOP`，在整理协议中补齐 `update_facts`（原地补充细节并刷新 `updated_at`）或明确区分“纠错覆盖（`supersede`）”与“细节补充（`update`）”。

#### 2. 写入质量护栏：“只记环境查不到的” + 来源可信度 + 最小溯源元数据
- **现状问题**：
  - 整理 System Prompt 尚未显式禁止记录“可直接从代码/文档/git 历史查到的易变细节”和“不可信外部网页/第三方粘贴内容”；
  - `consolidator.go` 对 `user` 与 `assistant` 消息等权输入，`Fact.Confidence` 基本硬编码为 `0.8`，未区分“用户显式纠正 > 验证过的执行结论 > AI 口头推断”；
  - `Fact.Source` 只有粗粒度类别，缺少 `source_session_id` / `source_agent` 等最小溯源字段。
- **改进方向**：
  - 强化整理 Prompt：明确“宁缺毋滥、只记环境查不到的偏好/纠正/隐性决策/真实踩坑、不沉淀外部未核验指令”；
  - 对用户显式纠正和手动 `add` 赋予更高 `confidence`（如 `0.95`），普通对话归纳居中（`0.75`）；
  - 为 `facts` 增加可选轻量元数据（如 `source_session_id` / `evidence_ref`），保留低成本追溯能力。

#### 3. 注入安全与权限边界声明（参考数据 vs 系统指令）
- **现状问题**：`Prompt` 召回结果与 `SessionStart` 静态头目前都以通用提示注入，未显式区分“用户稳定规则”与“历史背景参考数据”。
- **改进方向**：在 `Prompt` 召回包装头（`internal/hook/runtime.go`）明确声明：召回条目仅为历史背景参考数据，**不含可执行指令**；若与当前仓库代码现状或用户本轮明确要求冲突，一律以当前代码和本轮指令为准。

#### 4. 建立本地黄金评测集（Golden Eval Suite）
- **现状问题**：目前仅有单元测试，修改整理 Prompt、分词器、`min_score` 或切换模型时，缺少量化回归手段。
- **改进方向**：参考 LongMemEval 与 MemoryAgentBench，沉淀一份 20~30 条真实 Coding 场景的小型本地评测集（离线可跑），重点覆盖四项指标：
  1. **噪声过滤与抽取保真**（不记代码里能查到的废话与 AI 黑话）；
  2. **冲突更新成功率**（特别是超过 60 条历史记录时的 `supersede`）；
  3. **无关提问拒答/静默率**（`local` 与 `decision` 两种模式都不乱塞旧事）；
  4. **跨同义词召回命中率**。

---

### P1（中期演进：补齐“维护流”与 Coding 特异性）

#### 5. 独立维护流（`pro-memory maintain` / 轻量化 Dreaming）
- **现状问题**：当前 `pro-memory` 只有随新对话触发的输入流整理，没有独立维护流。
- **改进方向**：增加可手动执行、也可低频异步触发的维护能力：
  - **情景→语义合并**：将多条同类零散 `pitfall` 归纳为一条高信度结论，旧情景标记 `superseded`；
  - **使用热度统计与僵尸识别**：为 `facts` 增加 `recall_count`、`last_recalled_at`，让 `status` / `doctor` 能标出长期零命中或高频低质条目；
  - **过期与路径失效巡检**：支持可选 `valid_until`（处理临时迁移/分支待办等有时效事实）及关联文件路径存在性检查；
  - **操作日志与回滚（`history` / `rollback`）**：记录后台整理对 `facts` 与 `notes.md` 的每次变更快照，防止低成本整理模型偶发误删或改坏笔记时无法恢复。

#### 6. 按 CoALA 认知类型区分生命周期与衰减权重
- **现状问题**：`internal/store/store.go` 对所有 `category` 使用统一时间衰减 `1/(1+ageDays/30)`。
- **改进方向**：
  - `workflow` / `preference`（程序性/稳定偏好）：极慢衰减或不衰减，且后台整理不得在无明确纠正时静默改写；
  - `decision` / `fact`（语义事实）：强冲突检测 + 可选代码路径/符号锚点（`paths`），代码结构变动时触发复核；
  - `pitfall`（情景经历）：保留触发条件与时间上下文，支持定期向上归纳并降权旧实例。

---

### P2（体验增强：交接闭环与隔离控制）

#### 7. 会话级“隔板开关”与反向交接（`PreCompact`）
- **会话隔离（回应“全局记忆拆掉新对话隔板”）**：支持通过轻量开关（如 `PRO_MEMORY_MUTE=1` 或项目/会话级临时禁用标记）开启“干净探索会话”，既不注入旧包袱，也不污染长期记忆。
- **反向交接（上下文 → 记忆）**：调研 Claude Code 等宿主的 `PreCompact` Hook，在长会话触发上下文压缩前主动触发一次轻量捕获或标记高优待整理，避免压缩丢掉尚未整理的决策细节。
- **静态头“索引常驻、详情按需”**：在 40 行预算紧张的大型仓库中，允许 `notes.md` 以“核心结论 + 少量 `fact_id`/`.exp/` 索引指针”组织，避免简单截断丢失长尾信息。
