<div align="center">

# pro-memory

**本地优先、跨所有 Coding Agent 共享、可按需跨机随行的长期记忆系统**

`Go 单二进制` · `CLI + 极薄 Hook + Skill` · `零 MCP 开销` · `Wake / Hook 双采集` · `硬上限 Markdown` · `跨机 .pro-memory/ 同步`

[核心特性](#核心特性) · [架构与存储](#架构与存储) · [快速开始](#快速开始) · [跨机同步](#跨机随行模式repo-mode) · [迁移旧目录](#迁移遗留的-ai_memory) · [桌面工作台](#桌面工作台) · [CLI 命令](#cli-命令速查)

</div>

> AI 接手前先读 [AGENTS.md](./AGENTS.md)；设计初衷见 [docs/architecture/design-principles.md](./docs/architecture/design-principles.md)，长期技术文档与接口契约见 [docs/README.md](./docs/README.md) 与 [docs/api.md](./docs/api.md)。

---

## 这是什么

`pro-memory` 是一套放在你自己电脑里的长期记忆引擎，让 Claude Code、Codex、Antigravity、Gemini CLI、Cursor、Factory Droid 共享对你的理解与项目经验：

- **项目记忆严格隔离**：每个项目拥有独立记忆空间，切换仓库绝不串台；个人通用习惯单独存于全局档案。
- **后台提炼 + 强制“断舍离”**：后台用你自配的低成本模型（OpenAI / Anthropic / Gemini / Ollama 或任意兼容接口）增量提炼；纠错立即把旧记忆标为 `superseded`；核心 Markdown 强制限行（全局默认 25 行、项目默认 40 行），逼迫合并精简、杜绝越攒越乱。
- **毫秒级无感自动注入（无 MCP）**：通过 `CLI + 极薄 Hook` 自动在会话启动注入静态头（保 Prompt Cache），发消息前按本地 SQLite FTS5 召回最相关 2～3 条，并设 150ms 硬超时熔断，绝不拖慢对话。
- **本机默认安全 + 按需跨机随行**：默认存在 `~/.pro-memory/` 不污染公开仓库；需要跨电脑共享项目记忆时，执行 `pro-memory repo enable` 即可将精简 `notes.md` 与行级合并友好的 `facts.jsonl` 纳入项目 `.pro-memory/` 随 Git 同步，且带 SHA-256 防重提与防重读机制。

---

## 核心特性

| 能力 | 实现 |
| --- | --- |
| **多宿主 Hook 自动注入** | 原生支持 6 个本地宿主：Claude Code、Codex、Antigravity、Gemini CLI、Cursor（开场注入 + 提交选卡、首次工具返回原子交付）、Factory Droid（原生逐轮注入 + 旧版 `hooks/hooks.json` 自动合并）；支持一键 `hooks install / uninstall / status`（改前自动 `.bak` 备份）。 |
| **空闲整理与积压续跑** | 停聊满 `sync.idle_grace_seconds`（默认 120s）后，后台按项目整理，跨轮消化成熟积压。长会话由 `sync.max_wait_seconds`（默认 600s）兜底，异常退出后由后续 Hook 补扫。内容审核拒绝时按消息边界二分，单独提交仍被拒绝的输入会挂起，来源和游标见 `sync.log`。 |
| **双模式翻卡片（程序化 + Jev 决策模型）** | 默认 `local` 纯本地程序化翻卡片（零隐私出境、零费用）；可选开启 `decision` 模式接入 [TypeSafe Jev](https://docs.typesafe.ai/api/system-one)（结构化 JSON + 短 ID、独立 `noul` 相关性精筛 / 大池两阶段 `choice + noul` 复核、3 层混合候选池与 `search --explain`），解决同义词召回盲区，超时/断网自动无缝降级回 `local`。 |
| **保缓存 & 防重读** | `SessionStart` 仅注入静态头；`Prompt/PreInvocation` 支持 `injection.prompt_recall` 一键开关、英文技术词优先 + 中文虚词剥离分词、相关性门槛与会话级 `fact_id` 去重；注入块显式声明禁止重复手读 `.pro-memory/` 或 `.ai_memory/`。 |
| **本地降噪省 Token** | 送进整理模型前自动跳过 Wake 子代理/侧链流水账（`collector.skip_subagents`）、按会话把连续多条 `assistant` 过程播报折叠为每轮最终结论（`collector.final_assistant_only`）、剥离 IDE/宿主 XML 包裹块并保留用户正文、跳过陈年重索引回放（`collector.max_message_age_days`）、折叠长代码块为 `[code block omitted]`。 |
| **双采集源（开源友好）** | 自动检测本机 `Wake` (`wake.db`) 只读增量采集；无 Wake 环境自动使用 `Stop/SessionEnd` Hook 队列兜底。 |
| **跨机随行模式 (`repo`)** | 项目根目录存在 `.pro-memory/` 时自动识别；另一台机器 `git pull` 后按 SHA-256 增量合并进本机 FTS5，无变化 `<1ms` 跳过。 |
| **安全边界** | 写入前自动剥离注入块防递归放大，自动脱敏常见 API Key / Bearer / 私钥；凭据仅通过环境变量引用。 |
| **记忆治理（零额外调用）** | 后台整理顺带统计“注入过 vs 真正用上”；`forget` 的内容 180 天内不会被后台整理写回；`planned` 默认 7 天到期，`verify` 续期；`tidy --hygiene` 本地秒出近重复 / 过期计划 / 只注入不采纳的清单，`tidy --apply` 再交给模型合并。超出 40 行笔记的事实在开场以 ≤6 行索引提示。 |
| **场域隔离与精确检索** | 项目可标 `realm`（如个人 / 公司），跨项目读写只在同一 realm 内进行；`search --exact` 按字面查 IP、端口、配置键、报错码。 |
| **遗留 `.ai_memory/` 迁移** | `pro-memory import-legacy` 只读扫描并提炼旧项目 `.ai_memory/`（带 SHA-256 防重复导入，绝不自动删除原目录）。 |

---

## 架构与存储

```text
~/.pro-memory/                     # 每台机器独立的本地引擎层（不进项目 Git）
├── config.json                    # 整理模型、采集降噪、空闲防抖、行数上限、超时熔断配置（不含明文 Key）
├── credentials.json               # 可选：0600 权限本机隔离凭据文件（优先级低于环境变量）
├── state.db                       # SQLite WAL + FTS5 索引、水位线、Hook 队列、文件 SHA-256 指纹
├── activity.ts                    # 轻量活跃时间戳（用于 Prompt/Stop 空闲防抖，无 SQLite 锁竞争）
├── snapshots/                     # 后台整理覆写 Markdown 前自动留存的滚动备份（每类保留最近 5 份）
└── memory/
    ├── global/profile.md          # 全局个人习惯（硬上限 25 行）
    └── projects/<key>/notes.md    # local 模式下的项目核心笔记（硬上限 40 行）

<project-root>/.pro-memory/        # 可选：repo 模式（跨机随行，适合进 Git）
├── notes.md                       # ≤40 行核心笔记（首行带防重读注释）
└── facts.jsonl                    # 按 ID 排序的原子记忆（行级 JSONL，Git 合并冲突极低）
```

---

## 快速开始

### 1. 安装（需要 Go 1.26+，纯 Go 零 CGO）

Windows（PowerShell）：
```powershell
.\install\install.ps1
```

一条命令装好三样东西：

- **命令行**：`pro-memory.exe` 装到 `~/.local/bin`。正在运行的旧版（后台整理、Hook）不影响替换，旧文件等进程退出后，下次安装时删掉。
- **桌面版 Pro Memory**：装到 `%LOCALAPPDATA%\Programs\Pro Memory`，开始菜单里有快捷方式，再装会覆盖旧版。不要桌面版加 `-SkipGui`。
- **Skill**：装到 `~/.codex/skills`。如果那里已经是指向共享 skill 库的链接，就跳过，到链接指向的地方更新；不要 skill 加 `-SkipSkill`。

macOS / Linux：
```bash
bash install/install.sh
```

### 2. 初始化配置与健康检查

支持任意 OpenAI-compatible、Anthropic、Gemini 或本地 Ollama 接口，可自定义地址（`--base-url`）、模型号（`--model`）、API Key（环境变量 `--api-key-env` 或直接存入本机隔离 `credentials.json` 的 `--api-key`）、思考开关（`--thinking`）与 JSON 模式（`--json-mode`）：

```bash
# 示例 A：DeepSeek 官方或第三方兼容接口（默认推荐 deepseek-v4.1-flash，关闭 thinking 并开启 json-mode 以兼顾速度与 JSON 稳定性）
pro-memory setup \
  --provider openai \
  --base-url "https://api.deepseek.com/v1" \
  --model "deepseek-v4.1-flash" \
  --api-key "<your-api-key>" \
  --thinking disabled \
  --json-mode true \
  --bootstrap-wake

# 示例 B：通过环境变量提供 Key（不落盘 credentials.json）
pro-memory setup --provider openai --base-url "https://your-gateway/v1" --model "deepseek-v4.1-flash" --api-key-env DEEPSEEK_API_KEY --thinking disabled --json-mode true --bootstrap-wake

# 示例 C：本地 Ollama（零 API 费用）
pro-memory setup --provider ollama --model qwen2.5:7b

# 可选：开启 Jev 决策模型翻卡片（仅影响 Prompt 召回，超时自动降级回本地程序化模式）
pro-memory config set recall.mode decision
pro-memory config set recall.api_key "<your-typesafe-api-key>"

# 脱敏自检
pro-memory doctor
```

使用 Codeg 定时任务时，可运行 `pro-memory config set collector.codeg_db_path "<codeg.db 的绝对路径>"`。本机只读核对定时运行记录、会话 ID 和固定启动提示词，过滤匹配的自动化输入，保留普通对话和人工追问。

### 3. 安装多宿主自动注入 Hook

```bash
# 先预览目标路径
pro-memory hooks install --host all --dry-run

# 确认无误后安装（自动备份原配置）
pro-memory hooks install --host all
```

---

## 跨机随行模式（`repo` mode）

默认情况下所有项目处于 `local` 模式，不会在项目仓库内创建任何文件。需要让某个私有项目跟着 Git 跨电脑共享记忆时：

```bash
cd /path/to/your-project
pro-memory repo enable
```

- 本机写入项目记忆时会自动同步更新 `.pro-memory/notes.md` 与 `.pro-memory/facts.jsonl`。
- 换一台电脑 `git clone` / `git pull` 后，无需额外配置：`pro-memory` 检测到 `.pro-memory/` 自动识别为 `repo` 模式，并按 SHA-256 指纹把变更同步进新机器的本地 FTS5。
- 已安装 Hook 的会话会自动注入并提示 AI 不再重复读取 `.pro-memory/`；未安装 Hook 的环境直接阅读 40 行 `notes.md` 即可。

---

## 迁移遗留的 `.ai_memory/`

如果历史项目里还留有旧版手工维护的 `.ai_memory/` 文件夹：

```bash
# 预览单个项目
pro-memory import-legacy . --dry-run

# 提炼单个项目（配了模型走 LLM 提炼，未配或加 --no-llm 走确定性提取）
pro-memory import-legacy .

# 批量扫描整个工作区父目录
pro-memory import-legacy /path/to/workspace --recursive --dry-run
```

> 安全约定：`import-legacy` 全程只读，**不会删除**原 `.ai_memory/` 文件夹，并记录内容 SHA-256 防止重复提炼；确认导入结果满意后再自行清理旧目录即可。

---

## 桌面工作台

不想记命令时，可以用原生桌面应用 `Pro Memory` 管理同一份记忆（独立子模块 [`gui/`](./gui/README.md)，MyGo 原生绘制，不含 WebView、不需要 Node）：

记忆页是「范围 / 列表 / 详情」三栏，整理页和项目页是「列表 / 详情」两栏（分隔线可拖动并记住宽度，窗口窄时记忆页的范围栏收进抽屉），分栏思路参考了 [kioku](https://github.com/lonelyman0108/kioku)，配色沿用原来的纸墨风格：

- **记忆**：左栏先选范围（全部记忆、全局、各项目，有场域时按场域分组），列表顶部固定该范围的开场笔记，分类和回收站用列表上方的标签切换；笔记就地编辑（分栏预览、`Ctrl+S`、后台改动先对比、快照还原）；事实编辑留版本历史，复核、遗忘（可撤销）、回收站恢复、多选批量处理。
- **整理**：列表上方三个页签。「待处理」按类型标签筛选体检发现，近似重复合并、超长条目拆分逐条核对，过期计划、低采纳、失效项目可多选批量处理，`A` 应用 / `E` 改写 / `D` 忽略；「后台整理」看队列数字、待整理捕获、整理批次和 `sync.log`；「瘦身提案」按项目生成、在 Diff 里审阅后应用。
- **项目**：用标签按角色、状态筛选，场域在列表上方切换；编辑角色、场域、别名、简介，扫描目录先预览再登记，启用跨机随行，清理失效项目。
- **顶栏**：页签（整理页签显示待处理数）、居中的「搜索或跳转」（`Ctrl+K`，可搜记忆全文）、后台整理进度与取消。
- **设置 / 使用说明**（每页左下角，`Ctrl+,` / `F1`）：模型与召回、密钥（只显示来源）、6 个宿主 Hook 先看 Diff 再写入、预算策略与健康诊断。

`install\install.ps1` 会一起装好桌面版；只想本地打包看看时：

```bash
go -C gui tool mygo build    # 产物：gui/build/windows-amd64/Pro Memory.exe 与安装包 pro-memory-setup-*.exe
```

「立即整理」和 Hook 安装会调用 `pro-memory` CLI（exe 同目录或 `PATH` 上）。

---

## CLI 命令速查

| 命令 | 用途 |
| --- | --- |
| `pro-memory setup` | 初始化 `~/.pro-memory/config.json`，支持 `--bootstrap-wake` |
| `pro-memory config list \| set <k> <v> \| unset <llm.api_key\|recall.api_key>` | 查看（脱敏）或修改配置与本机隔离凭据 |
| `pro-memory sync [--dry-run] [--bootstrap] [--wait-idle] [--idle-grace N] [--max-wait N]` | 增量读取 Wake / Hook 队列并用自配模型整理 |
| `pro-memory sync --retry-failed` | 恢复延迟及挂起的项目批次并执行前台整理。先用 `pro-memory doctor` 查看挂起数量，用 `sync.log` 核对失败原因。 |
| `pro-memory sync --list-paused` / `--drop-paused <id>` | 只读列出挂起批次（脱敏预览与来源游标）/ 丢弃指定的一批挂起批次，丢弃记入 `sync.log` |
| `pro-memory add "<text>" [--global] [--category preference\|decision\|pitfall\|workflow\|planned\|fact]` | 手动记录一条记忆并立即刷新硬上限 Markdown |
| `pro-memory search "<query>" [--mode local\|decision] [--cross-project true\|false] [--limit 5] [--cross-realm]` | 检索记忆（支持指定模式与跨项目路由开关） |
| `pro-memory search --exact "<literal>" [--offset N] [--all-projects]` | 字面子串检索（IP、端口、配置键、报错码），带命中摘录与分页 |
| `pro-memory projects list \| set \| scan \| bootstrap` | 管理项目注册表（`project`/`hub`/`reference`）、通用冷启动画像与总目录扫描；`set/scan --realm <slug>` 设置隔离场域 |
| `pro-memory list [--global] [--status active]` | 列出当前记忆条目与 ID |
| `pro-memory forget <id-prefix>` | 将过时/错误记忆标记删除并刷新笔记（180 天内后台不会再写回） |
| `pro-memory verify <id-prefix> [--extend-days N]` | 标记已核实；`planned` 类顺延到期时间 |
| `pro-memory edit <id-prefix> [--content <text>] [--category <c>] [--tags <t>] [--project <key\|global>] [--force]` | 修改一条记忆：只改分类 / 标签时原地更新；改正文或归属时写一条新记忆取代旧的（保留历史与召回统计）；命中 180 天内遗忘过的同文本时拒绝，`--force` 仍然保存 |
| `pro-memory restore <id-prefix>` | 把遗忘的记忆恢复为活跃并刷新笔记 |
| `pro-memory tidy --hygiene [--all-projects] [--include-dismissed]` / `pro-memory tidy [--apply]` | 零模型体检（默认隐藏在桌面工作台里忽略过的发现）；默认只预览模型合并提案，`--apply` 才写入（旧条目标为 superseded） |
| `pro-memory show` | 查看当前的全局 `profile.md` 和项目 `notes.md` |
| `pro-memory repo enable \| sync \| status \| disable` | 管理项目级跨机随行 `.pro-memory/` |
| `pro-memory import-legacy [path] [--recursive]` | 提炼迁移旧 `.ai_memory/` 目录 |
| `pro-memory service status \| start \| stop` | 查看、启动或关闭全局记忆服务（关闭时自动停止后台整理进程） |
| `pro-memory hooks status \| install \| uninstall \| enable \| disable` | 管理 6 个宿主的 Hook 安装与按宿主单独启停 |
| `pro-memory status` / `pro-memory doctor` | 查看记忆统计与健康自检 |

---

## 许可

[MIT](./LICENSE)。部分算法移植自 [lonelyman0108/kioku](https://github.com/lonelyman0108/kioku)（Apache-2.0），归属见 [NOTICE](./NOTICE)。
