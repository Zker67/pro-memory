# Kioku 启发升级计划：召回归因、防复活与体检、场域隔离及检索/LLM 韧性

- **状态**：`[done]`
- **创建日期**：`2026-12-16`
- **适用仓库**：`pro-memory`
- **外部参考**：[lonelyman0108/kioku](../../references/external-repos/lonelyman0108__kioku/README.md)（上游 commit `4634f1a4607486d86089f41a53b243180bee4d25`，`Apache-2.0`）

## 1. 背景与目标

`pro-memory` 已具备多宿主极薄 Hook 自动注入、Wake/Hook 双采集降噪、跨项目路由与 Hub 分流、Jev 双模式翻卡以及 `.pro-memory/` 跨机随行能力。在长期多项目实战中（尤其是个人仓库 `Zker67` 与公司仓库 `IndieArk` 同机并存、单项目活跃记忆超过 40 行后），暴露出五类可显著提升的深层痛点：

1. **缺乏“注入 vs 采纳”反馈闭环**：只知道一条事实被注入过，不知道 Agent 是否真的用上了；40 行 `notes.md` 的晋升与淘汰缺少客观依据。
2. **删除复活与旧计划淤积**：`pro-memory forget` 删掉的事实在相似对话整理时可能重新被提炼回来；大量 `[planned]` 短期计划长期挤占 40 行 `notes.md` 预算，且缺少零成本体检与周期去重瘦身工具。
3. **超出 40 行后的“盲区”**：未进 `notes.md` 的重要项目事实或 Hub 子项目只能靠每轮翻卡碰词法/Jev 运气，缺少低成本的开场目录索引槽。
4. **个人/公司双环境缺少场域隔离与精确排查入口**：跨项目路由尚未区分工作/个人 `realm`；排查精确 IP/端口/配置键/报错码时缺少绕过分词的 `--exact` 子串检索；离线评测缺少“近重复挤出率”与“无关静音率”门禁。
5. **外部模型与推理模型兼容性细节**：推理模型输出 `<think>` 块或前置说明容易触发 `ParseError`；第三方兼容网关对 `thinking`/`temperature` 报 400 缺乏自动降级；发往 Jev 决策模型的 `user_prompt` 尚无“剥离密钥为空格（不插占位符）”的出站清洗。

本计划系统吸收 `lonelyman0108/kioku` 在上述五个方向的成熟设计与可移植算法，在**完全守住 `pro-memory` Go 单二进制、SQLite 本地优先、零常驻、零 MCP、`<150ms` Hook 熔断**底线的前提下，分 4 个低耦合阶段落地。

## 2. 范围与非目标

### 范围（In Scope）
- **Schema 升级（`PRAGMA user_version = 6`）**：全部通过向后兼容 `ALTER TABLE` 增列与建索引完成，不破坏既有 `state.db` 与 `.pro-memory/facts.jsonl`。
- **Phase 1（数据闭环）**：召回采纳归因（零额外 LLM 调用）、180 天删除防复活墓碑、`planned` 默认 TTL + `verified_at` + `pro-memory verify`。
- **Phase 2（治理与开场预算）**：零 LLM 体检 `pro-memory tidy --hygiene`、可选 LLM 全库瘦身 `pro-memory tidy --apply`、受控开场索引槽（不侵占 25/40 行正文预算）。
- **Phase 3（隔离、精确检索与评测）**：`projects.realm` 跨项目硬边界、`pro-memory search --exact` 精确字面匹配与居中摘录、`eval_test.go` 近重复挤出率与静音率指标。
- **Phase 4（LLM 与脱敏韧性）**：`<think>` 剥离 + 状态机括号配平 JSON 提取、OpenAI-compatible 参数兼容单次降级、出站查询无占位符密钥剥离 `redact.StripSecretsForQuery`。

### 非目标（Out of Scope）
- 不引入服务端进程、PostgreSQL、Docker 或常驻任务队列。
- 不引入托管凭据库（Secrets Vault）或凭据明文读取功能，继续严守“绝不保存凭据明文”。
- 不引入 MCP 工具面或 Web 人工审校工单流（保持 CLI + 极薄 Hook + Skill 无感自动化）。
- 不引入 Obsidian 式 `[[m-xxxxxx]]` 正文双链图谱与断链扫描。

## 3. 当前事实与不变量

1. **现有存储基线**：`internal/store/store.go` 当前 `currentSchemaVersion = 5`，表包括 `projects`、`facts`、`facts_fts`（FTS5 trigram）、`watermarks`、`capture_queue`、`sync_jobs`、`inject_state`、`synced_files`、`pending_deliveries`。
2. **Hook 零卡顿与 Prompt Cache 不变量**：
   - `SessionStart` 必须保持字节级确定性静态头，新增索引槽位于尾部 `[pro-memory sync digest: sha256=...]` 之前，且未变化时不破坏前缀缓存；
   - `Prompt / PreInvocation` 仍受 `injection.timeout_ms`（默认 150ms）或 `decision` 超时熔断保护，任何异常一律 fail-open。
3. **物理硬上限与快照不变量**：`global/profile.md`（≤25 行）、`project/notes.md`（≤40 行）、覆写前 `store.SnapshotFile` 与写入前 `redact.Sanitize` 不得绕过。
4. **跨机 `repo` 模式兼容**：`.pro-memory/facts.jsonl` 新增元数据字段必须使用 `omitempty`，保证旧版本二进制可读且不产生无关 diff 噪音；召回计数更新**严禁修改 `facts.updated_at`**，避免引发无意义的 `.pro-memory/` 重写与 Git 脏文件。
5. **Apache-2.0 代码复用合规不变量**：凡实质性移植 `lonelyman0108/kioku`（`Apache-2.0`）算法/正则/评测逻辑的 Go 文件，文件顶部注释须标明上游路径、commit SHA 与 `Apache-2.0` 来源，并在仓库根目录新增/维护 `NOTICE` 文件。

## 4. 假设与风险

| 风险 | 影响 | 缓解措施 |
| --- | --- | --- |
| 后台 `RecordRecallAttribution` 更新 `facts` 触发 `facts_au` FTS5 触发器或修改 `updated_at` | 导致无谓的 FTS 重建或污染 `.pro-memory/facts.jsonl` 的 Git diff | `RecordRecallAttribution` 仅更新 `recalled_count`/`used_count`/`last_recalled_at`，**绝不改 `updated_at`**；SQLite 触发器改为 `AFTER UPDATE OF content, tags, category ON facts`（仅文本列变更才重建 FTS 行）；`facts.jsonl` 导出省略本机统计计数字段 |
| `deleted` 墓碑拦截过宽，误挡用户重新主动记录的事实 | 用户后续想重新记住某结论被静默拦掉 | 仅拦截后台自动整理（`incremental_transcript`），用户显式 `pro-memory add` 直接放行并覆盖/清除旧墓碑；墓碑默认 180 天自动过期 |
| 开场索引槽拉长 `SessionStart` 静态头，增加每轮输入 Token | 拖慢首字或增加成本 | 索引槽设硬上限（默认最多 6 行 / 600 字节，可通过 `limits.project_index_max_lines=0` 一键关闭），且仅在存在未进 `notes.md` 的高价值活跃事实或 Hub 子项目时输出 |
| `realm` 配置后阻断合法跨项目查询 | 老用户升级后跨项目翻卡变空 | 默认 `realm = ""`（空串与任意未分组项目互通），仅当项目被显式标记非空 `realm` 时启用同 `realm` 硬边界；CLI 提供 `--cross-realm` 显式放行 |
| OpenAI 兼容网关错误文案千奇百怪，自动降级误触发 | 掩盖真实配置错误 | 仅在 HTTP 400 且错误体精确命中 `thinking`/`temperature`/`response_format` 不支持正则时做**最多 1 次**剥离重试，并将降级记录写入 `sync.log` |

## 5. 阶段索引

| 阶段 | 文档 | 核心交付 | 上游主要参考文件 | 状态 |
| --- | --- | --- | --- | --- |
| Phase 1 | [01-attribution-and-tombstones.md](./01-attribution-and-tombstones.md) | SQLite v6 迁移、召回采纳归因、180 天删除防复活墓碑、`planned` TTL 与 `verify` | `extraction/recallAttribution.ts`<br>`extraction/prompt.ts`<br>`jobs/cleanup.ts`<br>`access/scope.ts` | `[done]` |
| Phase 2 | [02-tidy-hygiene-and-boot-index.md](./02-tidy-hygiene-and-boot-index.md) | 零成本 `tidy --hygiene`、可选 LLM 全库 `tidy --apply`、受控开场索引槽 | `memory/hygieneSweep.ts`<br>`recall/boot.ts`<br>`extraction/crossMemory.ts` | `[done]` |
| Phase 3 | [03-realm-exact-search-and-eval.md](./03-realm-exact-search-and-eval.md) | `projects.realm` 硬隔离、`search --exact` 精确字面检索与居中摘录、检索评测补强 | `access/scope.ts`<br>`recall/exactSearch.ts`<br>`recall/__tests__/retrievalEvalMetrics.ts` | `[done]` |
| Phase 4 | [04-llm-resilience-and-query-scrub.md](./04-llm-resilience-and-query-scrub.md) | `<think>` 剥离与括号配平 JSON 提取、参数兼容单次降级、出站查询无占位符密钥剥离 | `extraction/llmJson.ts`<br>`models/compatibilityCache.ts`<br>`credential/secretScrubber.ts` | `[done]` |

> 注：四个阶段除共享 Phase 1 的 `PRAGMA user_version = 6` 迁移外彼此低耦合；可按顺序推进，也可在完成 Schema v6 迁移后独立挑选任意阶段先行落地。

## 6. 验证标准

- 每个阶段必须补充定向 Go 单元测试并通过：
  - `go vet ./...`
  - `go test -v -timeout 60s ./...`
  - `go build -trimpath -o ./bin/pro-memory ./cmd/pro-memory`
- 跨阶段回归校验：
  - 旧版 `user_version = 5` SQLite 数据库无缝原地升级至 `v6`，原有 `facts`、`projects`、`sync_jobs` 零丢失；
  - `SessionStart` 在未发生实质事实变更时输出字节完全一致（Prompt Cache 稳定性断言）；
  - `eval_test.go` 全量切片（含新增近重复挤出率、无关静音率、跨 `realm` 零泄露）达标。

## 7. 回滚方案

- 所有新增列均带安全默认值（`0` 或 `''`），不删除或重命名任何既有列；如需回退版本，旧二进制忽略新增列即可继续读写。
- 所有行为增强均有独立配置开关（`limits.project_index_max_lines`、`sync.planned_ttl_days`、`sync.tombstone_days`、`recall.enforce_realm`），异常时可零代码回退至既有行为。
- `tidy --apply` 覆写任何 Markdown 前强制经 `store.SnapshotFile` 留存滚动备份。

## 8. 当前状态

- `[done]`（2026-12-16）：四个阶段全部实现，`go vet ./...`、`go test ./...`、`go build` 通过，隔离 `PRO_MEMORY_HOME` 下 CLI 冒烟通过；未做真实模型调用。
- 移植归属：仓库根目录新增 `NOTICE`，各移植文件顶部注明上游路径与 commit。

### 实施偏差与补充

1. **召回近重复折叠（计划外，评测驱动）**：Phase 3 近重复评测暴露本地召回会被同义改写占满 3 个翻卡槽，故在 `recallLocal` 与最终结果上按 token 集合 Jaccard ≥ 0.72 折叠；分词函数统一收敛到 `store.DedupTokens`，体检与静态头去重共用。
2. **墓碑判定放在整理器而非 `AddFact`**：`AddFact` 只负责写 `content_hash`，是否拦截由持有 `sync.tombstone_days` 配置的 consolidator 判断，计数写入 `ApplySummary.blocked_tombstones`；只拦 `incremental_transcript`。
3. **开场索引槽只追加到已有静态头**：没有 `global/profile.md` 与 `notes.md` 时不单独生成静态头，避免改变“无笔记无开场注入”的既有语义（Cursor 静态头兜底测试据此校验）。
4. **`tidy` 退役语义**：退役与合并都标 `superseded`（退役时 `superseded_by` 为空），不物理删除；`notes.md` 仅在单项目模式且模型给出新笔记时覆写，`--all-projects` 模式不改笔记。
5. **CLI 补充**：`search --exact` 与 `tidy` 增加 `--all-projects`（受 realm 边界约束）；`search --cross-realm` 通过单次关闭 `recall.enforce_realm` 实现。
6. **错误分类**：`TruncatedError` 归为输入类错误（单批退避后挂起），`sync.log` 新增 `output_truncated` / `quota_error` / `context_length` 类型。
7. **新增配置项**：`sync.planned_ttl_days`（30）、`sync.tombstone_days`（180）、`limits.project_index_max_lines`（6）、`limits.project_index_max_bytes`（600）、`recall.enforce_realm`（true）；数值项填 `0` 即关闭。
8. **评审后修正（2026-12-16）**：① Schema 升到 v7，`inject_state` 增 `attributed_fact_ids` / `used_fact_ids` 按会话记账，长会话分批整理不再重复计数；② `supersede` 的替换内容命中墓碑、写入失败或与旧事实相同时保留旧事实，不再“只退役不替换”；③ 参数降级改为每个字段最多去掉一次（单次调用最多 3 次），并加锁；④ `verify` 按事实所属项目导出 `facts.jsonl`，去掉未文档化的 `--project`；`forget` 同样改为刷新每条事实所属项目的笔记与导出（`--project` 保留兼容但忽略）；⑤ hub 改 realm 时沿用旧 realm 的子项目一并跟随（首次设置的下沉此前已实现）。

### 上线后待办（需用户操作）

- 重新安装二进制后，首次运行会把本机 `state.db` 从 v5（或 v6）原地迁移到 v7（只加列与索引）。
- 如需个人 / 公司隔离：`pro-memory projects set C:\Vibe_Coding\Zker67 --realm personal`，`pro-memory projects set C:\Vibe_Coding\IndieArk --realm indieark`（需两者已登记为 hub）。
