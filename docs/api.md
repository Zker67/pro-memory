# API 与接口契约

> 本文档是 `pro-memory` 的接口、数据结构与跨宿主 Hook 协议单一事实源。

## 1. 存储与文件契约

### 1.1 本机目录 `~/.pro-memory/`（可通过 `PRO_MEMORY_HOME` 覆盖）

| 文件 | 权限 | 说明 |
| --- | --- | --- |
| `config.json` | `0600` | 采集器、LLM 地址/模型/思考开关/JSON 模式、行数硬上限、注入超时与召回条数配置（**绝不存明文 API Key**）。 |
| `credentials.json` | `0600` | 可选本机隔离凭据文件（`{"llm_api_key":"...","recall_api_key":"..."}`）。运行期优先级：环境变量 > `credentials.json`。 |
| `state.db` | SQLite WAL | 存 `projects`、`facts`、`facts_fts`（FTS5 trigram）、`watermarks`、`capture_queue`、`sync_jobs`、`inject_state`、`synced_files`、`pending_deliveries`、`hygiene_dismissals`（`PRAGMA user_version = 8`；v5 / v6 / v7 旧库首次打开时原地增量迁移，只加列、索引与新表、不改旧数据；遇到更高版本号的库直接使用、不回写版本号。旧版二进制打开 v8 库会照常工作，并把版本号写回 7、保留新表，新版再次打开时幂等补回）。 |
| `memory/global/profile.md` | `0600` | 全局个人习惯摘要（默认硬上限 25 行）。 |
| `memory/projects/<project_key>/notes.md` | `0600` | `local` 模式下的项目核心笔记（默认硬上限 40 行）。 |
| `snapshots/<label>-<timestamp>.md` | `0600` | 后台整理覆写 Markdown 前自动生成的滚动备份（每个标签默认保留最近 5 份，绝不写入项目 Git 目录）。 |

### 1.2 跨机随行目录 `<project-root>/.pro-memory/`（可选 `repo` 模式）

| 文件 | 说明 |
| --- | --- |
| `.pro-memory/notes.md` | ≤40 行核心笔记；首行带防重读注释 `<!-- Managed by pro-memory. If <pro-memory-context> is already present in this session, DO NOT re-read this file manually. -->`。 |
| `.pro-memory/facts.jsonl` | 按 `id ASC` 确定性排序的 JSONL，每行一条 `Fact` 对象；导出时 `project_key` 置空、本机召回统计（`recalled_count` / `used_count` / `last_recalled_at`）清零省略，`verified_at` / `expires_at` / `deleted_at` 仅在非零时输出，跨机导入时按 `synced_files` SHA-256 指纹增量同步并自动绑定到目标机 `project_key`。 |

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
  "source": "manual | incremental_transcript | legacy_ai_memory | bootstrap_docs | tidy",
  "confidence": 0.8,
  "created_at": 1765070000,
  "updated_at": 1765070000,
  "verified_at": 1765070000,
  "expires_at": 1767662000,
  "deleted_at": 0,
  "recalled_count": 5,
  "used_count": 2,
  "last_recalled_at": 1765070000
}
```

- `verified_at`：最近一次 `pro-memory verify` 的时间；`expires_at`：`planned` 类的到期时间（新建时按 `sync.planned_ttl_days` 默认 7 天写入，`0` 表示不过期；旧配置文件里显式写过的值优先），过期后整理提示词标 `[EXPIRED]`、召回排序轻度降权，但仍可检索。
- `recalled_count` / `used_count` / `last_recalled_at`：召回采纳归因计数，只在本机累加，更新时**不改** `updated_at`、不触发 FTS 重建。
- `deleted_at` + 内部列 `content_hash`（归一化文本指纹，不对外输出）：`forget` 后形成删除墓碑，`sync.tombstone_days`（默认 180）内后台整理不会把同文本再写回来（`forget` 按每条事实所属项目刷新 `notes.md` 与仓库导出，不看当前目录；旧 `--project` 参数仅保留兼容、已忽略）；手动 `pro-memory add` 同文本可覆盖墓碑。

## 3. 多宿主 Hook 协议（`pro-memory hook --host <h> --event <e>`）

本地 Prompt 召回采用 `injection.timeout_ms`（默认 150ms）。开场、工具返回和 Stop 至少有 1 秒内部预算，决策召回单独预留网络时间。超时、出错或无内容一律 fail-open（普通事件输出 `{}`，Cursor `beforeSubmitPrompt` 始终输出 `{"continue":true}` 以放行提交）。

| 宿主 (`--host`) | 配置文件 | 映射事件 | 注入输出结构 |
| --- | --- | --- | --- |
| `claude` | `~/.claude/settings.json` | `SessionStart` / `UserPromptSubmit` / `Stop` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |
| `codex` | `~/.codex/hooks.json`（支持绝对路径 `CODEX_HOME`；顶层须为 `hooks` 对象） | `SessionStart` / `UserPromptSubmit` / `Stop` | 同上（非法/空 stdin 直接 fail-open 返回 `{}`） |
| `antigravity` | `~/.gemini/config/hooks.json` | `SessionStart` / `PreInvocation` / `Stop` | `{"injectSteps":[{"systemMessage":{"systemMessage":"<pro-memory-context>..."}}]}` |
| `gemini` | `~/.gemini/settings.json` | `SessionStart` / `BeforeAgent` / `SessionEnd` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |
| `cursor` | `~/.cursor/hooks.json`（`version: 1` + `hooks`） | `sessionStart` / `beforeSubmitPrompt` / `postToolUse` & `postToolUseFailure` (`tool-result`) / `stop` | 开场与首次工具返回：`{"additional_context":"<pro-memory-context>..."}`；提交放行：`{"continue":true}` |
| `factory` | `~/.factory/hooks.json`（顶层事件键；安装时自动合并旧版 `~/.factory/hooks/hooks.json`） | `SessionStart` / `UserPromptSubmit` / `Stop` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |

- `Codex` 信任与 Windows 路径约束：
  - Codex（`0.177.x+`）会按单条归一化 handler 对象计算 `sha256` 并与 `config.toml` 的 `[hooks.state]` `trusted_hash` 核对；`pro-memory hooks status` 与 `doctor` 复现该哈希算法，识别 `features.hooks=false`、`disabled`、`untrusted`、`modified (trusted_hash mismatch)` 与缺少顶层 `hooks` 对象并在 `detail` 给出明确提示；
  - 安装更新 Codex Hook 时保持无空格简单路径字节不变、尽量沿用原 slot 位置（不误伤既有信任）；Windows 上可执行文件路径含空格时自动生成 PowerShell 调用运算符 `& '...'`，避免 PowerShell 将带引号路径当作字符串字面量而跳过执行。
- `SessionStart`：
  - 仅注入字节级确定性的静态头（`global/profile.md` + 当前项目 `notes.md`），开场头部固定声明模式（`mode=repo|local`）、防重读声明与显式低优先级声明（`current user request > repository AGENTS.md/CLAUDE.md/GEMINI.md/.agents/rules & codebase > pro-memory`）；内容校验摘要 `[pro-memory sync digest: sha256=...]` 置于 `<pro-memory-context>` 尾部而非头部，这样在笔记末尾追加内容时，未改动的前缀仍可复用。实际命中以宿主上报的缓存用量为准。
  - 开场索引槽：已有静态头时，在 `notes.md` 之后、digest 之前追加一段 `[More Project Facts: N not in notes …]`，列出未被 `notes.md` 覆盖的活跃项目事实（跳过过期 `planned` 与“召回 ≥5 次从未采纳”的噪音，按采纳次数 → 类别 → ID 确定性排序，每行 ≤90 字）；当前目录是 hub 且没有溢出事实时改为列出子项目速查（仅在 `injection.hub_light_header=false` 时出现）。上限 `limits.project_index_max_lines`（默认 6，`0` 关闭）与 `limits.project_index_max_bytes`（默认 600）；关闭后输出与之前逐字节一致；
  - Hub 轻静态头：当前目录在注册表中为 `role=hub` 且 `injection.hub_light_header=true`（默认）时，只输出 `[Global Profile]` 与 `[Workspace Hub: <name>]`（注册表一句话 `summary` + “子项目记忆按需挂载”说明），不再注入 Hub `notes.md` 与开场索引槽；头部声明与尾部 digest 不变，仍字节级确定。`role=project` 与未注册目录不受此开关影响；设为 `false` 恢复旧版 Hub 开场；
  - 静态头组装后复用已打开的数据库连接检查积压。检查预算为 50ms，超时后不再开始派生进程。若已进入派生阶段，另等最多 1 秒让启动操作完成。自动整理开启、模型就绪、无锁、冷却结束且存在成熟积压时，才会启动 `pro-memory sync --background`。
- `Prompt / PreInvocation`：
  - 若自动整理开启且模型就绪，轻量刷新 `~/.pro-memory/activity.ts`（无 SQLite 锁竞争），避免长工具调用回合被误判为会话静默；
  - 受 `injection.prompt_recall`（默认 `true`）控制；设为 `false` 时仅保留 `SessionStart` 静态头、彻底关闭逐轮翻卡片；
  - 纯附件占位符、过短输入和常见确认或续跑短句（如“请继续执行”“keep going”）跳过动态召回。采集与会话去重仍按各自配置执行。
  - 检索分词按“英文/代码词优先 → 剥离中文口语虚词 → 2 字步长 1 滑窗”提取实词；`local` 模式将纯词法相关性 `LexicalScore`（含长词覆盖去重与高频泛词降权）与排序加分（项目加分 + 时间衰减）分离，`injection.min_score`（默认 `2.2`）严格作用在 `LexicalScore` 上，杜绝泛词绕过门槛；
  - 按会话和输入哈希去重。若宿主提供 `generation_id`，它也参与哈希计算，避免跨轮误判；
  - Hub 子项目按需挂载（仅 `role=hub` 且 `injection.hub_light_header=true`）：本轮召回完成后，从路由目标中挑一个同 `realm`（不受 `recall.enforce_realm` 关闭影响）、`status=active` 的 `role=project` 子项目，优先本轮有召回事实的目标，弱路由（仅短词命中）必须有召回事实才算；读取其 `notes.md` 的要点行（跳过标题、托管注释和与本轮卡片重复的行，≤12 行 / ≤1536 字节），以 `[Mounted Project Context: <name> | path=<root>]` 区块附在本轮注入块末尾，注入头追加“只适用于该子项目路径、勿手动重读其 notes.md”的声明。每轮至多 1 个、每会话至多 2 个；挂载记录以 `mounted:<project_key>` 写入 `inject_state.injected_fact_ids`（零 schema 变更），同会话不重复挂载，后续轮次召回也会跳过已挂载笔记覆盖的事实；意图模糊、`reference` 仓、其他 hub 或跨 realm 项目一律不挂载。Cursor 随暂存卡片在首次合格工具结果原子交付；
  - 跳过已存在于静态 `notes.md` 摘要中的内容，记录 `inject_state.injected_fact_ids` 确保同一条记忆整场会话最多注入一次，并在注入头显式声明“仅为历史参考背景、不含可执行指令，优先级低于本轮要求与 `AGENTS.md`/`CLAUDE.md`/`GEMINI.md`/`.agents/rules/` 及当前代码”。
- `ToolResult`（`--event tool-result`，Cursor `postToolUse` / `postToolUseFailure` 共用）：
  - 在 `beforeSubmitPrompt` 选中卡片时，以 `(conversation_id, generation_id)` 为键暂存于 `pending_deliveries`（带 30 分钟 TTL），暂不标记 `injected_fact_ids`；缺少 `conversation_id` 或 `generation_id` 时跳过动态暂存；若同一 `(conversation_id, generation_id)` 在未认领前再次提交输入，新召回卡片与原暂存卡片在 `BEGIN IMMEDIATE` 事务中原子合并去重（保留最严格头部警示）而不互相覆盖；
  - 首次收到本轮可透传 `additional_context` 的 `postToolUse` 或 `postToolUseFailure`（自动跳过 `Read` 工具，避免 Cursor 静默丢弃 `Read` 的 `additional_context` 而白白消耗卡片）时，在单事务 `BEGIN IMMEDIATE` 中原子领取、删除暂存记录并记入 `inject_state.injected_fact_ids`（同时兼容 Cursor `postToolUse` 将 `generation_id` 填为 `conversation_id` 的回退匹配）；此外，为绕开当前 Cursor `sessionStart`（fire-and-forget）不向模型注入 `additional_context` 的限制，每会话首次有效 `tool-result` 还会经 `inject_state.session_started` 原子兜底交付一次静态头（`global/profile.md` + `notes.md`），同轮并行或后续工具调用一律返回 `{}`；
  - `stop` 清理本轮未交付暂存记录但不标已注入（纯问答未调工具的卡片后续仍可重新入选）；所有宿主在 Hook 采集模式下均在 `Prompt` 阶段按 `PrepareForConsolidation` 过滤寒暄后去重入队（`Stop` 保留去重兜底），避免一次回复中途插入多条输入时丢失前文；Cursor 优先读取 `workspace_roots[0]` 定位项目，避免把 `~/.cursor/` 误当项目根。
- `Stop`：
  - 若 `sync.auto_trigger=false` 或未配置可用整理模型/凭据，`<1ms` 零开销静默跳过，不派生任何后台进程；
  - 每次触发刷新 `~/.pro-memory/activity.ts`；若已有后台进程持锁运行（`sync.lock`），直接返回 `{}`，运行中的空闲防抖进程会自动顺延等待；
  - `sync.lock` 内容为 `pid=`、`time=`、`state=waiting|running` 三行（旧版无 `state` 行按 `running` 处理）。锁持有进程已退出时立即视为孤儿锁回收，15 分钟未续期的锁仍作兜底回收。后台进程在空闲等待和退避期间处于 `waiting`，开始读取批次、调用模型和写库前切回 `running`。前台 `pro-memory sync`（含 `--retry-failed`）遇到 `waiting` 持有者时写入 `~/.pro-memory/sync.preempt`，后台约 0.5 秒内释放锁退出，前台在 2.5 秒内接管；持有者为 `running` 时前台直接报 `sync is actively running (pid=..., state=running)`，不打断正在整理的进程。超过 10 秒的 `sync.preempt` 视为残留并忽略；
  - 未加锁时异步派生 `pro-memory sync --background --wait-idle`，等待静默满 `sync.idle_grace_seconds`（默认 120s，最长等待默认 600s）。达到 `sync.max_batches_per_run` 后若仍有成熟积压，后台按冷却时间继续下一轮。开始整理后，尾批可低于初始触发阈值。前台仍受单次批数限制。
  - 可选的 `collector.codeg_db_path` 指向本地 Codeg 数据库绝对路径，默认关闭。以 `mode=ro` 关联 `automation_run`、`conversation` 和 `automation`，仅过滤定时启动会话中与当前任务 `display_text` 清洗后指纹一致的用户提示词。Prompt 和 Stop 入队前检查，Hook 队列与 Wake 在合并前复查。持久化任务恢复时也会过滤，前台 `filtered_scheduled_inputs` 统计此阶段跳过的输入数。来源缺失、读取失败或模板变更后无法匹配时保留输入。
  - 去重和过滤噪音后，将按项目分组的输入写入 `sync_jobs`，在同一事务中推进 Wake 游标并确认 Hook 采集行。`pending_queue` 表示尚未移交的 Hook 行数，`pending_sync_jobs` 和 `paused_sync_jobs` 分别统计待整理和挂起的项目批次。成功后逐项删除任务并更新 `last_sync_at`。写入记忆后、确认任务前崩溃时，该任务可能重放。
  - HTTP 400、403 或 422 的错误对象明确返回 `content_policy_violation` 或 `content_filter` 时，将父任务按整理输入边界二分，事务内替换为两个子任务，先后整理。单条仍被拒绝时立即挂起，错误记录仅包含来源、游标及诊断元数据。合并输入的游标指向最后一条原始消息。前台 `policy_splits` 统计拆分次数。预览只请求原批次。
  - 多条消息因上下文超限或模型输出被截断而失败时，按完整消息二分，前台 `size_splits` 记录拆分次数。单条仍超限、截断或模型输出解析失败时，按 1 倍和 2 倍冷却时间重试（基数至少 1 秒），第 3 次失败后挂起。通过 `pro-memory sync --retry-failed` 重置当前来源的延迟和挂起任务，混合来源使用 `--source auto`。预览不拆分或确认任务。
  - `pro-memory sync --list-paused` 以只读模式查看挂起批次，列出 `id`、来源、项目、消息数、失败次数、首条消息游标 `cursor_id` 与脱敏后截断到 200 字的 `preview`。按来源、项目、首条游标与消息数匹配最近两份同步日志，匹配时附上 `failure_kind` 分类，日志缺失或无法匹配时省略。单条 `content_rejection` 表示服务商拒绝输入，后续批次可继续整理。
  - `pro-memory sync --drop-paused <id>` 仅丢弃指定的挂起批次，排队或延迟中的批次一律拒绝。成功后向 `sync.log` 写入 `kind="job_dropped"` 记录，队列清空时一并清除过期的 `last_sync_error`。查询和丢弃不能互用，也不能与 `--dry-run`、`--bootstrap`、`--background`、`--retry-failed`、`--wait-idle` 同用，均不占用同步锁。桌面工作台整理页提供同样的预览和「丢弃此批…」确认。
  - 鉴权、客户端限制、限流及服务故障会中止本轮，后台按相同间隔退避。连续失败 3 次后进程退出，任务留待后续 Hook 或手动同步恢复。
- SQLite 通过 `PRAGMA user_version = 8` 快速跳过已初始化库的重复 DDL，降低冷启动延迟；`projects` 表维护项目注册表（`role=project|hub|reference`、`aliases`、`summary`、`parent_key`、`status=active|archived`、`realm`），首次见到新项目时自动通过行业通用信号（`README.md`/`AGENTS.md`/`CLAUDE.md` → 语言/部署清单 → 顶层骨架与 Git 线索）生成轻量冷启动画像，不硬编码个人索引文件名。
- 跨项目按需调取（`recall.cross_project=true`，默认）：
  - 高置信度项目键、专属名称或别名命中时在本地完成项目判断；`decision` 模式下遇到易歧义短词（如 `api`/`sync`/`notion` 等）不盲目短路，而是附 `local_match_hint=true` 交由 Jev 确认；`hub` 目录在 `decision` 模式下默认启用 Jev 语义路由锁定 1～2 个目标项目（`recall.hub_route_all=true`）；
  - **场域（`realm`）硬边界**：项目可标记 `realm`（如 `personal` / `indieark`，hub 的 realm 自动下沉到未单独设置的子项目，之后新登记的子项目也会继承；hub 改 realm 时，仍沿用其旧 realm 的子项目一并跟随，单独设置过其他 realm 的子项目保持不变）。`recall.enforce_realm=true`（默认）时，读侧本地匹配、Jev 路由候选池与写侧三层分流都只放行同 realm 目标（空 realm 与非空 realm 互不可见，fail-closed）；`pro-memory search --cross-realm` 可单次放开；
  - 跨项目卡片注入强制带 `(ref:<project>/<category>)` 前缀与防串台警示头；未聊过的 `reference` 只读仓或冷启动项目命中后输出 `(ref-project:<name> | <role>) path=...` 定位提示（按会话去重）。
- 跨项目与 Hub 后台归属分流（统一候选集 + 按事实作用范围归属）：
  - **第一层（最优先，本轮实际改动文件）**：从 Wake 关联的会话 JSONL 尾部有界扫描真实写操作工具（Antigravity `edit_file`/`write_file`、Claude/Factory `Edit`/`Write`/`MultiEdit`/`NotebookEdit`、Codex `apply_patch`，严格忽略只读工具），经最长前缀匹配定位到活跃可写项目并作为一级归属证据送入整理模型（即使 `sync.allow_cross_project_write=false` 也自动放行）；
  - **第二层与第三层（无文件改动或批量操作的统一候选集）**：结合文本路径/名称/别名匹配（上限 24 个项目）、`role='hub'` 子项目清单（`sync.route_from_hub=true`，上限 50 个）与普通项目侧 Jev 写归属复核（`ConfirmWriteTargetsWithJev`，放行明确改造/规划并拦掉“仅作参考/对比”的误写；无决策模型时优雅降级为路径强证据 + 可选高置信度名称匹配），并为排名前 12 的直接命中目标加载已有旧卡（上限 60 条）；
  - **按事实独立归属（Fact-level ownership）与防复制底线**：每条原子事实独立判定 `target_project_key`（一场会话同时修改多个项目的不同功能时各自落库并独立刷新对应 `notes.md` / `.pro-memory/`）；2～3 个项目的双边联调契约可分别记录各自视角，4 个以上/整批应用的共性结论只在当前 Hub（或 `global`）保留 1 条而绝不复制到每个子项目，仅把单项目专属特例路由给对应子项目；未登记、`reference` 只读仓、`archived`、仅参考对比或不确定项一律安全回落当前项目；
  - 项目首次整理（`notes.md` 为空）时自动附带通用冷启动定位线索（≤2KB），0 额外 LLM 调用生成带 2～3 行定位的首版笔记与 `summary`。

## 4. LLM 整理协议与采集降噪（`internal/collector` + `internal/llm`）

- 采集降噪（全可配置，均在调用模型前本地完成）：
  - `collector.skip_subagents`（默认 `true`）：自动检测并跳过 Wake 中 `sessions.spawned=1`、`sessions.parent_key!=''` 与 `messages.sidechain_id!=''` 的子代理/侧链流水账；
  - `collector.final_assistant_only`（默认 `true`）：先过滤 Wake 记为 `assistant` 的纯工具调用壳（如 ` Bash ...`、` exec ...`、` Edit ...`、` Read ...`、` mcp__...`，以及当前 Wake 格式下无缩进、独占一行的 `Bash ego-browser ...`、`exec // @exec: ...`、`wait {...}` 等）与过程寒暄，并从 assistant 正文里剥掉跟在自然语言后的工具调用行（含 heredoc 正文与多行 JSON 参数，围栏代码块内不动），只有参数呈明确命令、路径或 JSON 形状时才判为工具调用，`Bash script failed ...` 这类自然语言保留；按同会话合并相邻 `user` 消息后再执行长度过滤（含中文实质短纠偏如“说中文”“别删表”支持 `≥3` 字保留，纯 ASCII 保持 `≥8` 字符），随后将连续多条 `assistant` 过程播报折叠为每轮最后一条“最终结论”，并在 `auto` 双源采集时对 Wake 已覆盖的 `hook-queue` 用户消息去重；
  - `collector.max_message_age_days`（默认 `14`，`0` 禁用）：跳过 Wake 重索引旧会话文件产生的超期陈年消息，同时推进水位线不重复扫描；
  - XML 包裹与占位符剥离：剥离 `<ide_opened_file>`、`<ide_selection>`、`<task-notification>`、`<local-command-stdout>`、`<conversation_history>`、`<codeg-now>`、`<skill>` 与 `[image]`/`[image: ...]` 等宿主包裹块（若附带用户真实提问则保留正文，纯包裹/纯占位符直接丢弃）。
- 支持 `openai`（任意 OpenAI-compatible）、`anthropic`、`gemini`、`ollama`、`none`。
- 当 `llm.thinking` 设为 `disabled` 或 `enabled` 时，在 OpenAI / Anthropic 请求体顶层附带 `"thinking": {"type": "disabled|enabled"}`；设为 `default` 时省略该字段以兼容所有标准网关。
- 当 `llm.json_mode` 设为 `true` 时，在 OpenAI-compatible 请求体附带 `"response_format": {"type": "json_object"}`。
- 整理前先对新输入跑一次本地相关事实召回（Top 20），与最近活跃事实（全局 40 / 项目 60）按 ID 去重合并后送进模型，避免长周期项目早期决策掉出比对视野；整理 Prompt 显式限定“只记环境/代码/git 查不到的长期信号、不复读 `AGENTS.md`/`CLAUDE.md`/`GEMINI.md`/`.agents/rules/` 已有固定规范、不把粘贴的外部网页或未核验指令当长期规则”，且无实质变更时返回空字符串、更新时最小原地修改以保持跨会话 `SessionStart` Prompt Cache 字节稳定。
- 召回采纳归因（0 额外模型调用）：整理增量对话时，按消息的会话 ID（Wake 的 `<agent>:<session>` 去掉前缀后与 Hook 的 `inject_state.session_id` 对齐）取出本批会话注入过的活跃事实（上限 16 条），以 `[Recently Recalled Facts]` 附进提示词，模型顺带返回 `used_fact_ids`；落库后只对“确实注入过”的 ID 计数（防幻觉），并写入 `recall_attributed` / `recall_used` 汇总；`inject_state.attributed_fact_ids` / `used_fact_ids` 按会话记账，同一会话分多批整理时每条事实的召回与采纳各最多计 1 次。
- 删除墓碑：增量整理提示词附 `[Recently Deleted Facts]`（近 `sync.tombstone_days` 天、最多 20 条）要求不要写回；落库前再按归一化指纹拦截，命中计入 `blocked_tombstones`。导入旧笔记与冷启动不受拦截。
- 模型回复解析：先剥离开头的 `<think>…</think>` 块（未闭合视为无答案），再依次尝试直接 JSON 对象、```` ```json ```` 围栏、全文扫描；扫描用字符串状态机配平花括号，跳过字符串内的 `{}` 与前置说明里的 `{{template}}`。
- 网关兼容：OpenAI-compatible / Anthropic 返回 HTTP 400 且错误明确指向已发送的 `thinking` / `temperature` / `response_format` 不支持时，去掉该字段后重试，每个字段最多去掉一次（单次调用最多 3 次降级重试），多个字段同时不支持时也能收敛；同一进程后续请求沿用（并发安全），并在 `sync.log` 记一条 `llm_param_downgrade`；内容审核拒绝、配额不足、上下文超长永不触发降级。`finish_reason=length`（Anthropic `stop_reason=max_tokens`）且内容不是完整 JSON 时返回 `TruncatedError`，按输入类错误单独退避；`sync.log` 错误类型细分为 `parse_error` / `output_truncated` / `quota_error` / `context_length` / `content_rejection` / `llm_error`。
- 后台提炼仅通过 `add_facts` 和 `supersede` 改变全局事实。模型用 `user_quote` 引用当前批次中用户的完整短行，代码核对角色和脱敏后的原文。明确跨项目的偏好保留原句和条件。只在两个独立、同场域的活动项目中都出现过的同一条沟通偏好，也可以升为全局。此项核验仅返回布尔值，不把其他项目的正文送入模型。
- 后台在判断事实类别前，按分句识别授权、附带禁令、次数和期限。临时许可不能作为长期规则、到期结论或撤销旧审批规则的依据。模型省略原句时，使用本批用户消息中的操作和主题词核对相关提案。项目笔记、分流笔记、摘要、别名和标签也经过检查。独立的长期禁令、审批条件和技术能力说明可单独保留。
- 一次性安排也经过本地校验。归属明确的技术事实可收窄到项目。全局纠错须给出可见的 `old_id` 和针对原主题的用户纠正原句，支持撤回或改归到项目。预览和落库共用检查，`blocked_scope` 与 `narrowed_scope` 分别统计拦截与收窄数量。检查在已有提炼请求后运行，不给发消息的 Hook 增加模型调用。
- `global_profile_md` 保留兼容字段，自动写入忽略其内容。静态全局档案只依据实际变动做局部修订，写前留快照，空间不足时新事实保留在动态召回中。普通项目笔记在首次创建、明确初始化或发生事实变动时才可更新。拒绝或改写提案时跳过该批模型给出的自由格式笔记。

## 5. 双模式翻卡片协议（`internal/recall`）

- **`recall.mode = "local"`（默认）**：纯本地 SQLite FTS5 + 英文优先/中文虚词剥离分词 + `injection.min_score` 门槛，零网络开销。
- **近重复折叠（两种模式通用）**：最终入选卡片两两按 token 集合 Jaccard ≥ 0.72 视为同义改写，只保留排名最高的一条，把名额留给不同侧面的事实。
- **`recall.mode = "decision"`（TypeSafe Jev 等决策模型）**：
  - 接口：`POST <recall.base_url>/v1/systemone`（默认 `https://api.typesafe.ai`，`Authorization: Bearer <key>`，默认模型 `jev-latest`）；`recall.base_url` 自动兼容官方根地址（`https://api.typesafe.ai`）、带 `/v1` 中转网关（`https://.../v1`）、Rix/代理前缀（`https://.../typesafe`）与完整端点地址（`https://.../v1/systemone`）；
  - **候选结构**。同一次路由的本地匹配与语义判断共用项目注册表快照。超过 24 条的粗排在 `state` 中只声明一次列名，保留所有短 ID、空列、标签、时间与完整正文。记忆按 `candidate_columns` 的 `[content, scope, category, tags, age]` 发送，项目按 `project_columns` 的 `[name, role, aliases, summary, local_match_hint]` 发送。小池、精排与写归属仍用具名对象。`Choice.criteria` 只含短 ID 和 `null`。
  - **用量**。按 [System One 回执](https://docs.typesafe.ai/api/system-one) 的 `usage.input_tokens` 计入[本机报表](operations.md#jev-输入用量)。字段缺失或无效不影响答案解析。统计不写入记忆、会话头或动态注入内容。
  - **3 层混合候选池**：本地宽松词法预召回（优先捞回超期老事实）+ 路由外部项目保底配额 + 最新活跃事实补齐至 `recall.max_candidates`（默认 80，上限 255）；
  - **快速判断**。未显式强制使用决策模型时，单独查询至少 8 个字符且带 `.`、`_` 或 `-` 的技术标识符，可在本地处理。要求当前项目唯一精确命中、通过原词法门槛、无跨项目歧义，且该条目未过期、未注入、未被静态内容覆盖。
  - **合并请求**。路由候选与记忆候选均超过 24 且记忆上限不超过 80 时，首轮可同时判断目标项目与当前工作区的记忆排序。仅使用本次已过滤的全局与当前项目候选。若选中了外部项目，按原配额重建候选并独立排序。接口不支持组合输入时可分开请求。选卡复核门槛保持不变。设置了截止时间且剩余预算超过 300ms 的决策请求预留 100ms 给本地回退和输出。
  - **去重**。按来源、分类和数字、否定等限定词区分卡片，先过滤近重复再取条数上限。开场只合并同一平面列表内逐字相同的条目，保留首条的顺序，不改记忆源文件。
  - **校准独立 `Noul` 精筛（取代 `how_many`）**：
    - 候选池 ≤ 24 时，单次 HTTP 请求并行发送 `needs_memory`（`noul`）+ 每条候选独立 `fit::Mxx`（`noul`），按 `recall.min_noul`（默认 `0.55`）过滤并降序截取；
    - 候选池 > 24 时，Pass 1 用 `needs_memory` + `rank`（`choice`，`criteria` 为 `null`）粗排，剩余 `ctx` 预算充足（≥250ms）时 Pass 2 对 Top-K 短名单发并行 `fit::Mxx` 精复核；预算紧张或 Pass 2 失败时自动退化为 Pass 1 相对概率截断；跨项目路由 `routeProjectsWithJev` 采用同等两档机制；
  - **出站脱敏**：所有发往决策模型的 `user_prompt` 与写归属复核用的 transcript 摘录，先在 32KB 扫描窗口内把高置信密钥（`sk-`/`sk-ant-`、`ghp_`/`github_pat_`、Slack `xox?-`、AWS、Google、Bearer、`key=value` 的值、PEM 私钥块含未闭合截断块）替换成空格（不插 `[REDACTED]` 占位词），再折叠空白；剥离后只剩密钥的提示词不发外部请求，直接回退本地；
  - **熔断、降级与可观测性**：单次 HTTP 请求受 `recall.timeout_ms`（默认 2000ms）限制。决策模式的 Prompt 内部预算取本地预算与该超时加余量的较大值。余量默认 200ms，开启跨项目且启用 `hub_route_all` 或 `project_jev_route` 时为 800ms；若未配 Key、网络超时或返回错误且 `recall.fallback_local=true`（默认），自动无缝降级为 `local` 模式；可通过 `pro-memory search --explain <query>` 查看路由来源、候选池构成、策略、逐条得分与延迟。

## 6. 记忆治理与精确检索

- `pro-memory search --exact <literal>`：绕过分词与 `min_score`，对活跃事实的 `id` / `tags` / `content` 做字面子串匹配（`LIKE … ESCAPE '\'`，`%` `_` `\` 按字面处理，ASCII 不区分大小写）；纯 ASCII 单字符拒绝，单个中文字允许；排序为“ID 精确命中 > ID/标签命中 > 正文命中”，同级按更新时间倒序；`--limit`（默认 10，上限 50）与 `--offset`（上限 5000）分页，每条返回以命中词为中心的 ≤180 字单行摘录；0 命中且查询像自然语言时提示改用默认检索。默认范围为全局 + 当前项目，`--all-projects` 扩展到同 realm 的全部项目。
- `pro-memory verify [--extend-days N] <id-or-prefix>`：刷新 `verified_at`，`planned` 类顺延到期时间（默认顺延 `sync.planned_ttl_days` 天）；按每条事实所属项目（而非当前目录）刷新仓库模式的 `.pro-memory/facts.jsonl`。
- `pro-memory edit [--content <text>] [--category <c>] [--tags <t>] [--project <key|global>] [--force] [--json] <id-or-unique-prefix>`：手动修改活跃事实。只改分类 / 标签时原地更新（变成 `planned` 时按 `sync.planned_ttl_days` 补到期时间，离开 `planned` 时清除）；改正文或归属时在同一事务里写一条 `source=manual_edit` 的新事实（继承 `recalled_count` / `used_count` / `last_recalled_at` / `verified_at`），旧事实标 `superseded` 并指向新事实，取代链即历史。新正文必须 ≤240 字；同作用域已有相同正文的活跃事实时报 `ErrDuplicate`；同作用域 `sync.tombstone_days` 内遗忘过同文本时报 `ErrTombstoned`，`--force` 清除该墓碑后保存。全局条目移到项目时保留项目现有静态笔记，在目标项目动态召回，随行仓库同步导出。全局档案仅修订原有匹配行，编辑未展示的动态条目不改变档案。
- `pro-memory forget` 只从全局档案中移除匹配的完整条目，其他条目维持相对顺序。手动 `tidy --apply` 只移除已成功退役的全局行，合并出的新概括可动态召回。
- `pro-memory restore <id-or-unique-prefix>`：把 `deleted` 事实恢复为 `active`（清 `deleted_at`、重建内容指纹），同作用域已有相同正文的活跃事实时报 `ErrDuplicate`；超过墓碑期的删除也能恢复。
- `pro-memory tidy --hygiene [--global] [--all-projects] [--include-dismissed] [--json]`：零模型调用的结构体检，输出近重复簇（同作用域 Jaccard ≥ 0.72，倒排索引剪枝）、过期 `planned`、召回 ≥5 次从未采纳、超过 240 字的事实，`--all-projects` 时附带注册表失效路径；`pro-memory doctor` 汇总为一行 `memory_hygiene`。
- 体检忽略（`hygiene_dismissals` 表，桌面工作台写入）：每条发现有指纹 = 类型 + 涉及事实的 ID 与归一化正文哈希（过期计划另含到期时间，续期后会重新出现）；体检默认过滤掉未到期的忽略项并在报告中计数 `dismissed`，`--include-dismissed` 全部显示。「低采纳」默认忽略 90 天，其余类型默认永久；改了涉及事实的正文后指纹变化，发现会重新出现。
- `pro-memory tidy [--dry-run]` / `pro-memory tidy --apply`：只把体检候选交给整理模型，返回合并 / 退役提案；提案中出现候选集以外的 ID、跨作用域合并或同一 ID 多次出现时整批拒绝且不写库；`--apply` 时旧事实一律标 `superseded`（不物理删除），单项目模式下若模型给出新 `notes.md`，覆写前先留快照，`repo` 模式同步导出 `.pro-memory/`。
- `pro-memory doctor` 只读诊断与宿主活跃覆盖审计（`host_coverage`）：
  - `doctor` 全程只读打开 `state.db` 与 `wake.db`（不建库、不触发 schema 迁移，受短超时约束，锁竞争或缺失时安全降级跳过）；
  - `host_coverage` 对照 `wake.db` 近 7 天非子代理主会话（`spawned=0`，过滤临时目录并复用同目录判定缓存）与 `state.db` 的 `inject_state` / `capture_queue`：对已安装 Hook 且近 7 天活跃主会话 ≥ 3 的宿主，若注入与捕获均为 0 则报 `warn` 并提示核对 `/hooks` 信任或开启 `PRO_MEMORY_HOOK_TRACE=1`；正常覆盖时输出各活跃宿主命中比例（如 `claude=94/94, codex=..., antigravity=23/24`）。
  - `host_coverage` 同时报告活跃主会话现存账本中的 `used/attributed`。按会话和记忆 ID 去重，排除跨宿主同名会话。缺少归因时显示 `n/a`，读取失败时显示 `unavailable`。此比例是整理模型对已归因记忆的采纳估计。
