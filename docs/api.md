# API 与接口契约

> 本文档是 `pro-memory` 的接口、数据结构与跨宿主 Hook 协议单一事实源。

## 1. 存储与文件契约

### 1.1 本机目录 `~/.pro-memory/`（可通过 `PRO_MEMORY_HOME` 覆盖）

| 文件 | 权限 | 说明 |
| --- | --- | --- |
| `config.json` | `0600` | 采集器、LLM 地址/模型/思考开关/JSON 模式、行数硬上限、注入超时与召回条数配置（**绝不存明文 API Key**）。 |
| `credentials.json` | `0600` | 可选本机隔离凭据文件（`{"llm_api_key":"...","recall_api_key":"..."}`）。运行期优先级：环境变量 > `credentials.json`。 |
| `state.db` | SQLite WAL | 存 `projects`、`facts`、`facts_fts`（FTS5 trigram）、`watermarks`、`capture_queue`、`inject_state`、`synced_files`。 |
| `memory/global/profile.md` | `0600` | 全局个人习惯摘要（默认硬上限 25 行）。 |
| `memory/projects/<project_key>/notes.md` | `0600` | `local` 模式下的项目核心笔记（默认硬上限 40 行）。 |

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
  "category": "preference | decision | pitfall | workflow | fact",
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

所有 Hook 调用受 `injection.timeout_ms`（默认 150ms）硬超时保护，超时、出错或无内容一律输出 `{}`（fail-open）。

| 宿主 (`--host`) | 配置文件 | 映射事件 | 注入输出结构 |
| --- | --- | --- | --- |
| `claude` | `~/.claude/settings.json` | `SessionStart` / `UserPromptSubmit` / `Stop` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |
| `codex` | `~/.codex/hooks.json` | `SessionStart` / `UserPromptSubmit` / `Stop` | 同上 |
| `antigravity` | `~/.gemini/config/hooks.json` | `SessionStart` / `PreInvocation` / `Stop` | `{"injectSteps":[{"systemMessage":{"systemMessage":"<pro-memory-context>..."}}]}` |
| `gemini` | `~/.gemini/settings.json` | `SessionStart` / `BeforeAgent` / `SessionEnd` | `{"hookSpecificOutput":{"hookEventName":"...","additionalContext":"<pro-memory-context>..."}}` |

- `SessionStart`：仅注入静态头，并携带防重读声明（`mode=repo|local, sha256=...`），保证 Prompt Cache 前缀稳定。
- `Prompt / PreInvocation`：
  - 受 `injection.prompt_recall`（默认 `true`）控制；设为 `false` 时仅保留 `SessionStart` 静态头、彻底关闭逐轮翻卡片；
  - 检索分词按“英文/代码词优先 → 剥离中文口语虚词 → 2 字步长 1 滑窗”提取实词，避免长口语挤掉技术词或劈碎双字词；
  - 按 `session_id + sha256(prompt)` 去重，同一提问在多步工具循环中只跑一次；
  - 按 `injection.min_score`（默认 `2.2`）过滤低相关命中，跳过已存在于静态 `notes.md` 摘要中的内容，并记录 `inject_state.injected_fact_ids` 确保同一条记忆整场会话最多注入一次。
- `Stop`：
  - 若 `sync.auto_trigger=false` 或未配置可用整理模型/凭据，`<1ms` 零开销静默跳过，不派生任何后台进程；
  - 模型就绪、未持有 `sync.lock`、超过冷却期（默认 300s）且新消息达到阈值（默认 6 条）时，异步派生脱离终端的 `pro-memory sync --background`。
- SQLite 通过 `PRAGMA user_version = 2` 快速跳过已初始化库的重复 DDL，降低冷启动延迟。

## 4. LLM 整理协议（`internal/llm`）

- 支持 `openai`（任意 OpenAI-compatible）、`anthropic`、`gemini`、`ollama`、`none`。
- 当 `llm.thinking` 设为 `disabled` 或 `enabled` 时，在 OpenAI / Anthropic 请求体顶层附带 `"thinking": {"type": "disabled|enabled"}`；设为 `default` 时省略该字段以兼容所有标准网关。
- 当 `llm.json_mode` 设为 `true` 时，在 OpenAI-compatible 请求体附带 `"response_format": {"type": "json_object"}`。
- 整理器期望返回 JSON：`{"add_facts":[...],"supersede":[...],"global_profile_md":"...","project_notes_md":"..."}`。

## 5. 双模式翻卡片协议（`internal/recall`）

- **`recall.mode = "local"`（默认）**：纯本地 SQLite FTS5 + 英文优先/中文虚词剥离分词 + `injection.min_score` 门槛，零网络开销。
- **`recall.mode = "decision"`（TypeSafe Jev 等决策模型）**：
  - 接口：`POST <recall.base_url>/v1/systemone`（默认 `https://api.typesafe.ai`，`Authorization: Bearer <key>`，默认模型 `jev-latest`）；
  - 单次 HTTP 请求合并三问：`needs_memory`（`noul`，低于 `recall.min_noul` 默认 `0.45` 直接返回 0 条）+ `rank`（`choice`，全池最多 `recall.max_candidates` 默认 80 条相对排序，不放 `"none"` 选项）+ `how_many`（`score`，0..limit 有序截断）；
  - 熔断与降级：受 `recall.timeout_ms`（默认 `450ms`）超时限制；若未配 Key、网络超时或返回错误且 `recall.fallback_local=true`（默认），自动无缝降级为 `local` 模式。

