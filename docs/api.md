# API 与接口契约

> 本文档是 `pro-memory` 的接口、数据结构与跨宿主 Hook 协议单一事实源。

## 1. 存储与文件契约

### 1.1 本机目录 `~/.pro-memory/`（可通过 `PRO_MEMORY_HOME` 覆盖）

| 文件 | 权限 | 说明 |
| --- | --- | --- |
| `config.json` | `0600` | 采集器、LLM 地址/模型/思考开关/JSON 模式、行数硬上限、注入超时与召回条数配置（**绝不存明文 API Key**）。 |
| `credentials.json` | `0600` | 可选本机隔离凭据文件（`{"llm_api_key":"...","recall_api_key":"..."}`）。运行期优先级：环境变量 > `credentials.json`。 |
| `state.db` | SQLite WAL | 存 `projects`、`facts`、`facts_fts`（FTS5 trigram）、`watermarks`、`capture_queue`、`sync_jobs`、`inject_state`、`synced_files`、`pending_deliveries`（`PRAGMA user_version = 5`）。 |
| `memory/global/profile.md` | `0600` | 全局个人习惯摘要（默认硬上限 25 行）。 |
| `memory/projects/<project_key>/notes.md` | `0600` | `local` 模式下的项目核心笔记（默认硬上限 40 行）。 |
| `snapshots/<label>-<timestamp>.md` | `0600` | 后台整理覆写 Markdown 前自动生成的滚动备份（每个标签默认保留最近 5 份，绝不写入项目 Git 目录）。 |

### 1.2 跨机随行目录 `<project-root>/.pro-memory/`（可选 `repo` 模式）

| 文件 | 说明 |
| --- | --- |
| `.pro-memory/notes.md` | ≤40 行核心笔记；首行带防重读注释 `<!-- Managed by pro-memory. If <pro-memory-context> is already present in this session, DO NOT re-read this file manually. -->`。 |
| `.pro-memory/facts.jsonl` | 按 `id ASC` 确定性排序的 JSONL，每行一条 `Fact` 对象；导出时 `project_key` 置空，跨机导入时按 `synced_files` SHA-256 指纹增量同步并自动绑定到目标机 `project_key`。 |

## 2. `Fact` 数据模型

```json
{
  "id": "mem_01234567-89a",
  "scope": "global | project",
  "project_key": "pro-memory-1a2b3c4d",
  "category": "preference | decision | pitfall | workflow | planned | fact",
  "content": "简洁、脱敏后的长期事实",
  "tags": "comma,separated",
  "status": "active | superseded | deleted",
  "superseded_by": "mem_new_id_if_superseded",
  "source": "manual | incremental_transcript | legacy_ai_memory",
  "confidence": 0.8,
  "created_at": 1765070000,
  "updated_at": 1765070000
}
```

## 3. 多宿主 Hook 协议（`pro-memory hook --host <h> --event <e>`）

所有 Hook 调用受 `injection.timeout_ms`（默认 150ms）硬超时保护，超时、出错或无内容一律 fail-open（普通事件输出 `{}`，Cursor `beforeSubmitPrompt` 始终输出 `{"continue":true}` 以放行提交）。

| 宿主 (`--host`) | 配置文件 | 映射事件 | 注入输出结构 |
| --- | --- | --- | --- |
| `claude` | `~/.claude/settings.json` | `SessionStart` / `UserPromptSubmit` / `Stop` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |
| `codex` | `~/.codex/hooks.json` | `SessionStart` / `UserPromptSubmit` / `Stop` | 同上 |
| `antigravity` | `~/.gemini/config/hooks.json` | `SessionStart` / `PreInvocation` / `Stop` | `{"injectSteps":[{"systemMessage":{"systemMessage":"<pro-memory-context>..."}}]}` |
| `gemini` | `~/.gemini/settings.json` | `SessionStart` / `BeforeAgent` / `SessionEnd` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |
| `cursor` | `~/.cursor/hooks.json`（`version: 1` + `hooks`） | `sessionStart` / `beforeSubmitPrompt` / `postToolUse` & `postToolUseFailure` (`tool-result`) / `stop` | 开场与首次工具返回：`{"additional_context":"<pro-memory-context>..."}`；提交放行：`{"continue":true}` |
| `factory` | `~/.factory/hooks.json`（顶层事件键；安装时自动合并旧版 `~/.factory/hooks/hooks.json`） | `SessionStart` / `UserPromptSubmit` / `Stop` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |

- `SessionStart`：
  - 仅注入字节级确定性的静态头（`global/profile.md` + 当前项目 `notes.md`），开场头部固定声明模式（`mode=repo|local`）、防重读声明与显式低优先级声明（`current user request > repository AGENTS.md/CLAUDE.md/GEMINI.md/.agents/rules & codebase > pro-memory`）；内容校验摘要 `[pro-memory sync digest: sha256=...]` 置于 `<pro-memory-context>` 尾部而非头部，确保仅在 `notes.md` 末尾新增内容时，开场头部、`global/profile.md` 及前序未改行仍 100% 命中 Prompt Cache 前缀；
  - 静态头组装完成后，做一次有界非阻塞检查（≤50ms）：若自动整理开启、模型就绪、无锁、未在冷却期，且存在超过 `sync.idle_grace_seconds` 的成熟积压消息，则异步派生 `pro-memory sync --background` 补扫（兜底上次异常关闭或重启遗漏的尾巴）。
- `Prompt / PreInvocation`：
  - 若自动整理开启且模型就绪，轻量刷新 `~/.pro-memory/activity.ts`（无 SQLite 锁竞争），避免长工具调用回合被误判为会话静默；
  - 受 `injection.prompt_recall`（默认 `true`）控制；设为 `false` 时仅保留 `SessionStart` 静态头、彻底关闭逐轮翻卡片；
  - 前置 `<0.1ms` 门禁直接跳过纯附件占位符（如 `[image]`）、过短输入及高频过程确认/续跑短句（如“继续”“好了”“按第 2 种改”“looks good”），避免无意义的 SQLite/网络开销与尾部 Cache Write 膨胀；
  - 检索分词按“英文/代码词优先 → 剥离中文口语虚词 → 2 字步长 1 滑窗”提取实词；`local` 模式将纯词法相关性 `LexicalScore`（含长词覆盖去重与高频泛词降权）与排序加分（项目加分 + 时间衰减）分离，`injection.min_score`（默认 `2.2`）严格作用在 `LexicalScore` 上，杜绝泛词绕过门槛；
  - 按 `session_id + sha256(prompt)` 去重，同一提问在多步工具循环中只跑一次；
  - 跳过已存在于静态 `notes.md` 摘要中的内容，记录 `inject_state.injected_fact_ids` 确保同一条记忆整场会话最多注入一次，并在注入头显式声明“仅为历史参考背景、不含可执行指令，优先级低于本轮要求与 `AGENTS.md`/`CLAUDE.md`/`GEMINI.md`/`.agents/rules/` 及当前代码”。
- `ToolResult`（`--event tool-result`，Cursor `postToolUse` / `postToolUseFailure` 共用）：
  - 在 `beforeSubmitPrompt` 选中卡片时，以 `(conversation_id, generation_id)` 为键暂存于 `pending_deliveries`（带 30 分钟 TTL），暂不标记 `injected_fact_ids`；缺少 `conversation_id` 或 `generation_id` 时跳过动态暂存；若同一 `(conversation_id, generation_id)` 在未认领前再次提交输入，新召回卡片与原暂存卡片在 `BEGIN IMMEDIATE` 事务中原子合并去重（保留最严格头部警示）而不互相覆盖；
  - 首次收到本轮可透传 `additional_context` 的 `postToolUse` 或 `postToolUseFailure`（自动跳过 `Read` 工具，避免 Cursor 静默丢弃 `Read` 的 `additional_context` 而白白消耗卡片）时，在单事务 `BEGIN IMMEDIATE` 中原子领取、删除暂存记录并记入 `inject_state.injected_fact_ids`（同时兼容 Cursor `postToolUse` 将 `generation_id` 填为 `conversation_id` 的回退匹配）；此外，为绕开当前 Cursor `sessionStart`（fire-and-forget）不向模型注入 `additional_context` 的限制，每会话首次有效 `tool-result` 还会经 `inject_state.session_started` 原子兜底交付一次静态头（`global/profile.md` + `notes.md`），同轮并行或后续工具调用一律返回 `{}`；
  - `stop` 清理本轮未交付暂存记录但不标已注入（纯问答未调工具的卡片后续仍可重新入选）；所有宿主在 Hook 采集模式下均在 `Prompt` 阶段按 `PrepareForConsolidation` 过滤寒暄后去重入队（`Stop` 保留去重兜底），避免一次回复中途插入多条输入时丢失前文；Cursor 优先读取 `workspace_roots[0]` 定位项目，避免把 `~/.cursor/` 误当项目根。
- `Stop`：
  - 若 `sync.auto_trigger=false` 或未配置可用整理模型/凭据，`<1ms` 零开销静默跳过，不派生任何后台进程；
  - 每次触发刷新 `~/.pro-memory/activity.ts`；若已有后台进程持锁运行（`sync.lock`），直接返回 `{}`，运行中的空闲防抖进程会自动顺延等待；
  - 未加锁时异步派生 `pro-memory sync --background --wait-idle`，等待静默满 `sync.idle_grace_seconds`（默认 120s，最长等待默认 600s）。达到 `sync.max_batches_per_run` 后若仍有成熟积压，后台按冷却时间继续下一轮。开始整理后，尾批可低于初始触发阈值。前台仍受单次批数限制。
  - 可选的 `collector.codeg_db_path` 指向本地 Codeg 数据库绝对路径，默认关闭。以 `mode=ro` 关联 `automation_run`、`conversation` 和 `automation`，仅过滤定时启动会话中与当前任务 `display_text` 清洗后指纹一致的用户提示词。Prompt 和 Stop 入队前检查，Hook 队列与 Wake 在合并前复查。持久化任务恢复时也会过滤，前台 `filtered_scheduled_inputs` 统计此阶段跳过的输入数。来源缺失、读取失败或模板变更后无法匹配时保留输入。
  - 去重和过滤噪音后，将按项目分组的输入写入 `sync_jobs`，在同一事务中推进 Wake 游标并确认 Hook 采集行。`pending_queue` 表示尚未移交的 Hook 行数，`pending_sync_jobs` 和 `paused_sync_jobs` 分别统计待整理和挂起的项目批次。成功后逐项删除任务并更新 `last_sync_at`。写入记忆后、确认任务前崩溃时，该任务可能重放。
  - HTTP 400、403 或 422 的错误对象明确返回 `content_policy_violation` 或 `content_filter` 时，将父任务按整理输入边界二分，事务内替换为两个子任务，先后整理。单条仍被拒绝时立即挂起，错误记录仅包含来源、游标及诊断元数据。合并输入的游标指向最后一条原始消息。前台 `policy_splits` 统计拆分次数。预览只请求原批次。
  - 输入过长或模型输出解析失败时，单独延迟该批次，按 1 倍和 2 倍冷却时间重试（基数至少 1 秒）。第 3 次失败后挂起。通过 `pro-memory sync --retry-failed` 重置当前来源的延迟和挂起任务，混合来源使用 `--source auto`。预览不确认任务。
  - 鉴权、客户端限制、限流及服务故障会中止本轮，后台按相同间隔退避。连续失败 3 次后进程退出，任务留待后续 Hook 或手动同步恢复。
- SQLite 通过 `PRAGMA user_version = 5` 快速跳过已初始化库的重复 DDL，降低冷启动延迟；`projects` 表维护项目注册表（`role=project|hub|reference`、`aliases`、`summary`、`parent_key`、`status=active|archived`），首次见到新项目时自动通过行业通用信号（`README.md`/`AGENTS.md`/`CLAUDE.md` → 语言/部署清单 → 顶层骨架与 Git 线索）生成轻量冷启动画像，不硬编码个人索引文件名。
- 跨项目按需调取（`recall.cross_project=true`，默认）：
  - 高置信度项目键/专属名称/3 字以上别名命中走本地 0 延迟快路径直达；`decision` 模式下遇到易歧义短词（如 `api`/`sync`/`notion` 等）不盲目短路，而是附 `local_match_hint=true` 交由 Jev 确认；`hub` 目录在 `decision` 模式下默认启用 Jev 语义路由锁定 1～2 个目标项目（`recall.hub_route_all=true`）；
  - 跨项目卡片注入强制带 `(ref:<project>/<category>)` 前缀与防串台警示头；未聊过的 `reference` 只读仓或冷启动项目命中后输出 `(ref-project:<name> | <role>) path=...` 定位提示（按会话去重）。
- 跨项目与 Hub 后台归属分流（统一候选集 + 按事实作用范围归属）：
  - **第一层（最优先，本轮实际改动文件）**：从 Wake 关联的会话 JSONL 尾部有界扫描真实写操作工具（Antigravity `edit_file`/`write_file`、Claude/Factory `Edit`/`Write`/`MultiEdit`/`NotebookEdit`、Codex `apply_patch`，严格忽略只读工具），经最长前缀匹配定位到活跃可写项目并作为一级归属证据送入整理模型（即使 `sync.allow_cross_project_write=false` 也自动放行）；
  - **第二层与第三层（无文件改动或批量操作的统一候选集）**：结合文本路径/名称/别名匹配（上限 24 个项目）、`role='hub'` 子项目清单（`sync.route_from_hub=true`，上限 50 个）与普通项目侧 Jev 写归属复核（`ConfirmWriteTargetsWithJev`，放行明确改造/规划并拦掉“仅作参考/对比”的误写；无决策模型时优雅降级为路径强证据 + 可选高置信度名称匹配），并为排名前 12 的直接命中目标加载已有旧卡（上限 60 条）；
  - **按事实独立归属（Fact-level ownership）与防复制底线**：每条原子事实独立判定 `target_project_key`（一场会话同时修改多个项目的不同功能时各自落库并独立刷新对应 `notes.md` / `.pro-memory/`）；2～3 个项目的双边联调契约可分别记录各自视角，4 个以上/整批应用的共性结论只在当前 Hub（或 `global`）保留 1 条而绝不复制到每个子项目，仅把单项目专属特例路由给对应子项目；未登记、`reference` 只读仓、`archived`、仅参考对比或不确定项一律安全回落当前项目；
  - 项目首次整理（`notes.md` 为空）时自动附带通用冷启动定位线索（≤2KB），0 额外 LLM 调用生成带 2～3 行定位的首版笔记与 `summary`。

## 4. LLM 整理协议与采集降噪（`internal/collector` + `internal/llm`）

- 采集降噪（全可配置，均在调用模型前本地完成）：
  - `collector.skip_subagents`（默认 `true`）：自动检测并跳过 Wake 中 `sessions.spawned=1`、`sessions.parent_key!=''` 与 `messages.sidechain_id!=''` 的子代理/侧链流水账；
  - `collector.final_assistant_only`（默认 `true`）：先过滤 Wake 记为 `assistant` 的纯工具调用壳（如 ` Bash ...`、` exec ...`、` Edit ...`、` Read ...`、` mcp__...`）与过程寒暄，按同会话合并相邻 `user` 消息后再执行长度过滤（含中文实质短纠偏如“说中文”“别删表”支持 `≥3` 字保留，纯 ASCII 保持 `≥8` 字符），随后将连续多条 `assistant` 过程播报折叠为每轮最后一条“最终结论”，并在 `auto` 双源采集时对 Wake 已覆盖的 `hook-queue` 用户消息去重；
  - `collector.max_message_age_days`（默认 `14`，`0` 禁用）：跳过 Wake 重索引旧会话文件产生的超期陈年消息，同时推进水位线不重复扫描；
  - XML 包裹与占位符剥离：剥离 `<ide_opened_file>`、`<ide_selection>`、`<task-notification>`、`<local-command-stdout>`、`<conversation_history>`、`<codeg-now>`、`<skill>` 与 `[image]`/`[image: ...]` 等宿主包裹块（若附带用户真实提问则保留正文，纯包裹/纯占位符直接丢弃）。
- 支持 `openai`（任意 OpenAI-compatible）、`anthropic`、`gemini`、`ollama`、`none`。
- 当 `llm.thinking` 设为 `disabled` 或 `enabled` 时，在 OpenAI / Anthropic 请求体顶层附带 `"thinking": {"type": "disabled|enabled"}`；设为 `default` 时省略该字段以兼容所有标准网关。
- 当 `llm.json_mode` 设为 `true` 时，在 OpenAI-compatible 请求体附带 `"response_format": {"type": "json_object"}`。
- 整理前先对新输入跑一次本地相关事实召回（Top 20），与最近活跃事实（全局 40 / 项目 60）按 ID 去重合并后送进模型，避免长周期项目早期决策掉出比对视野；整理 Prompt 显式限定“只记环境/代码/git 查不到的长期信号、不复读 `AGENTS.md`/`CLAUDE.md`/`GEMINI.md`/`.agents/rules/` 已有固定规范、不把粘贴的外部网页或未核验指令当长期规则”，且无实质变更时返回空字符串、更新时最小原地修改以保持跨会话 `SessionStart` Prompt Cache 字节稳定。
- 整理器期望返回 JSON：`{"add_facts":[...],"supersede":[...],"global_profile_md":"...","project_notes_md":"..."}`；代码层对 Markdown 覆写施加硬守门——除首次空笔记创建或显式 `bootstrap_docs` 外，若对应作用域（`global` 或当前项目）本轮无实质事实增删/替换，或归一化内容未变化，直接跳过覆写与快照，不单靠模型自觉；覆写前自动在 `~/.pro-memory/snapshots/` 留滚动快照。

## 5. 双模式翻卡片协议（`internal/recall`）

- **`recall.mode = "local"`（默认）**：纯本地 SQLite FTS5 + 英文优先/中文虚词剥离分词 + `injection.min_score` 门槛，零网络开销。
- **`recall.mode = "decision"`（TypeSafe Jev 等决策模型）**：
  - 接口：`POST <recall.base_url>/v1/systemone`（默认 `https://api.typesafe.ai`，`Authorization: Bearer <key>`，默认模型 `jev-latest`）；`recall.base_url` 自动兼容官方根地址（`https://api.typesafe.ai`）、带 `/v1` 中转网关（`https://.../v1`）、Rix/代理前缀（`https://.../typesafe`）与完整端点地址（`https://.../v1/systemone`）；
  - **结构化 JSON `state` + 短 ID + 零重复**：`state` 携带当前工作区上下文（`workspace`）、`user_prompt` 及以短 ID（`M01`…/`P01`…）索引的候选对象（含 `scope`、`category`、`tags`、`age`、`content`），`Choice.criteria` 值统一置 `null`，消除候选文本重复发送；静态头去重同步支持改写句高词法覆盖过滤；
  - **3 层混合候选池**：本地宽松词法预召回（优先捞回超期老事实）+ 路由外部项目保底配额 + 最新活跃事实补齐至 `recall.max_candidates`（默认 80，上限 255）；
  - **校准独立 `Noul` 精筛（取代 `how_many`）**：
    - 候选池 ≤ 24 时，单次 HTTP 请求并行发送 `needs_memory`（`noul`）+ 每条候选独立 `fit::Mxx`（`noul`），按 `recall.min_noul`（默认 `0.55`）过滤并降序截取；
    - 候选池 > 24 时，Pass 1 用 `needs_memory` + `rank`（`choice`，`criteria` 为 `null`）粗排，剩余 `ctx` 预算充足（≥250ms）时 Pass 2 对 Top-K 短名单发并行 `fit::Mxx` 精复核；预算紧张或 Pass 2 失败时自动退化为 Pass 1 相对概率截断；跨项目路由 `routeProjectsWithJev` 采用同等两档机制；
  - **熔断、降级与可观测性**：受 `recall.timeout_ms`（默认 `2000ms`，Hook 跨项目路由追加 `+800ms` Keep-Alive 复用余量）超时限制；若未配 Key、网络超时或返回错误且 `recall.fallback_local=true`（默认），自动无缝降级为 `local` 模式；可通过 `pro-memory search --explain <query>` 查看路由来源、候选池构成、策略、逐条得分与延迟。

