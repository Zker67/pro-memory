<div align="center">

# pro-memory

**本地优先、跨所有 Coding Agent 共享、可按需跨机随行的长期记忆系统**

`Go 单二进制` · `CLI + 极薄 Hook + Skill` · [MCP 默认只读](docs/history.md#接入-mcp) · `原生会话增量采集` · `硬上限 Markdown` · `跨机 .pro-memory/ 同步`

[核心特性](#核心特性) · [架构与存储](#架构与存储) · [快速开始](#快速开始) · [跨机同步](#跨机随行模式repo-mode) · [迁移旧目录](#迁移遗留的-ai_memory) · [桌面工作台](#桌面工作台) · [CLI 命令](#cli-命令速查)

</div>

> AI 接手前先读 [AGENTS.md](./AGENTS.md)；设计初衷见 [docs/architecture/design-principles.md](./docs/architecture/design-principles.md)，长期技术文档与接口契约见 [docs/README.md](./docs/README.md) 与 [docs/api.md](./docs/api.md)。

---

## 这是什么

`pro-memory` 是一套放在你自己电脑里的长期记忆引擎，让 Claude Code、Codex、Antigravity、Gemini CLI、Cursor、Factory Droid 共享对你的理解与项目经验：

- **项目记忆严格隔离**：每个项目拥有独立记忆空间，切换仓库绝不串台；个人通用习惯单独存于全局档案。
- **后台提炼 + 强制“断舍离”**：后台用你自配的低成本模型（OpenAI / Anthropic / Gemini / Ollama 或任意兼容接口）增量提炼；纠错立即把旧记忆标为 `superseded`；核心 Markdown 强制限行（全局默认 25 行、项目默认 40 行），逼迫合并精简、杜绝越攒越乱。
- **按需注入记忆**。会话启动时加载稳定的静态内容，每轮按需补充记忆，默认最多选取 3 条动态卡片。本地召回默认预算为 150ms，可选的 Jev 决策模式另有网络预算。详见 [Hook 与召回接口](docs/api.md)。
- **本机默认安全 + 按需跨机随行**：默认存在 `~/.pro-memory/` 不污染公开仓库；需要跨电脑共享项目记忆时，执行 `pro-memory repo enable` 即可将精简 `notes.md` 与行级合并友好的 `facts.jsonl` 纳入项目 `.pro-memory/` 随 Git 同步，且带 SHA-256 防重提与防重读机制。

---

## 核心特性

| 能力 | 实现 |
| --- | --- |
| **多宿主 Hook 自动注入** | 原生支持 6 个本地宿主：Claude Code、Codex、Antigravity、Gemini CLI、Cursor（开场注入 + 提交选卡、首次工具返回原子交付）、Factory Droid（原生逐轮注入 + 旧版 `hooks/hooks.json` 自动合并）；支持一键 `hooks install / uninstall / status`（改前自动 `.bak` 备份）。 |
| **空闲整理与积压续跑** | 桌面工作台驻留时，按空闲窗口和项目分批整理。遇到内容拒绝、上下文超限或输出截断时，按完整消息拆分多条输入。单条内容被拒绝后隔离，其他批次可继续。 |
| **双模式召回** | 默认本地检索。可选 [TypeSafe Jev](https://docs.typesafe.ai/api/system-one) 处理语义匹配。满足条件的唯一技术标识符可直接在本地命中。候选较多时，项目判断和当前工作区记忆粗排可共用一次请求，选中外部项目后重新排序。决策失败时默认回退到本地。 |
| **缓存与去重** | 保持开场前缀稳定，动态记忆只追加到当前轮。按会话去重，保留不同来源和关键约束。可通过 `injection.prompt_recall` 关闭逐轮召回。详见 [缓存与延迟核验](docs/operations.md#召回延迟与缓存核验)。 |
| **本地降噪省 Token** | 送进整理模型前自动跳过可识别的子代理/侧链流水账（`collector.skip_subagents`）、按会话把连续多条 `assistant` 过程播报折叠为每轮最终结论（`collector.final_assistant_only`）、剥离 IDE/宿主 XML 包裹块并保留用户正文、跳过陈年重索引回放（`collector.max_message_age_days`）、折叠长代码块为 `[code block omitted]`。 |
| **[按需查历史](docs/history.md)** | CLI、MCP 和 [Skill](skills/pro-memory/SKILL.md) 支持跨客户端查原话、只看本人提问，按需查看分支、工具摘要和来源状态。先看短片段，再读命中消息。另可[单独构建只读历史命令](docs/history.md#可选的独立历史命令)。 |
| **[共享记忆](docs/shared-memory.md)** | 一次检索开场全局档案、生效事实、可见的原生记忆与已收录的历史会话。从片段回到原文，核实一条记忆来自哪次讨论。支持的客户端记忆、摘要、指令和自选文档分别标注。 |
| **原生会话采集** | 只读扫描已授权的客户端会话目录。文件监听发现变化，启动和定期补扫追回遗漏。Hook 只负责记忆注入与召回。 |
| **跨机随行模式 (`repo`)** | 项目根目录存在 `.pro-memory/` 时自动识别；另一台机器 `git pull` 后按 SHA-256 增量合并进本机 FTS5，无变化 `<1ms` 跳过。 |
| **安全边界** | 写入前自动剥离注入块防递归放大，自动脱敏常见 API Key / Bearer / 私钥；凭据仅通过环境变量引用。 |
| **记忆治理** | 后台整理估计已注入记忆的采纳情况；`forget` 的内容 180 天内不会被后台整理写回；`planned` 默认 7 天到期，`verify` 续期；`tidy --hygiene` 本地秒出近重复 / 过期计划 / 只注入不采纳的清单，`tidy --apply` 再交给模型合并。超出 40 行笔记的事实在开场以 ≤6 行索引提示。 |
| **场域隔离与精确检索** | 项目可标 `realm`（如个人 / 公司），跨项目读写只在同一 realm 内进行；`search --exact` 按字面查 IP、端口、配置键、报错码。 |
| **遗留 `.ai_memory/` 迁移** | `pro-memory import-legacy` 只读扫描并提炼旧项目 `.ai_memory/`（带 SHA-256 防重复导入，绝不自动删除原目录）。 |

---

## 架构与存储

```text
~/.pro-memory/                     # 每台机器独立的本地引擎层（不进项目 Git）
├── config.json                    # 整理模型、采集降噪、空闲防抖、行数上限、超时熔断配置（不含明文 Key）
├── credentials.json               # 可选：0600 权限本机隔离凭据文件（优先级低于环境变量）
├── state.db                       # SQLite WAL + FTS5 索引、会话增量进度、整理队列、文件 SHA-256 指纹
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

### 1. 安装

Windows x64 使用 [v0.4.2 完整压缩包](https://github.com/Zker67/pro-memory/releases/tag/v0.4.2) 时，解压到固定位置后打开 `Pro Memory.exe`。同目录包含主 CLI、独立历史命令和 Skill。桌面安装程序只更新工作台，后台整理和宿主 Hook 还需要同版本主 CLI。详见[发布说明](docs/releases/v0.4.2.md)。

从源码构建命令行需要 Go 1.26.0 或更高版本。Windows 默认同时构建桌面版，需要 Go 1.27.4 或更高版本。仅安装命令行与 Skill 可用 `-SkipGui`。离线构建需提前备好对应工具链和依赖。

Windows（PowerShell）：
```powershell
.\install\install.ps1
```

升级前先退出桌面端和后台整理，暂停调用旧版的 Hook 和 MCP。Windows 安装脚本先构建并校验所选组件，检测到相关进程占用会停止。请按[升级与回退说明](docs/operations.md#升级与采集设置)保留匹配版本的程序和数据。

安装后可按[版本核对与日常召回验收](docs/operations.md#版本核对与日常召回验收)检查实际程序。默认离线测 1、2、4 路同时提问，多开另测 8、16 路，最高 16 路。测试不调用在线模型。

- **命令行**包含 `pro-memory.exe` 和独立只读的 `pro-memory-history.exe`，默认装到 `~/.local/bin`。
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
  --json-mode true

# 示例 B：通过环境变量提供 Key（不落盘 credentials.json）
pro-memory setup --provider openai --base-url "https://your-gateway/v1" --model "deepseek-v4.1-flash" --api-key-env DEEPSEEK_API_KEY --thinking disabled --json-mode true

# 示例 C：本地 Ollama（零 API 费用）
pro-memory setup --provider ollama --model qwen2.5:7b

# 可选开启 Jev 决策模式，用于召回和项目路由。召回失败时默认回退到本地。
pro-memory config set recall.mode decision
pro-memory config set recall.api_key "<your-typesafe-api-key>"

# 脱敏自检
pro-memory doctor
```

使用 Codeg 定时任务时，可运行 `pro-memory config set collector.codeg_db_path "<codeg.db 的绝对路径>"`。本机只读核对定时运行记录、会话 ID 和固定启动提示词，过滤匹配的自动化输入，保留普通对话和人工追问。

### 3. 管理会话来源与提炼

全新配置首次运行 `pro-memory setup` 或打开桌面工作台时，会启用本机能识别的标准会话目录。每个来源默认参与提炼，只整理启用后的新消息。升级时保留原选择。旧版从 Wake 切换时，可运行 `pro-memory setup --enable-local-sources` 一次添加本机识别到的来源。

在「会话 → 管理对话来源」关闭「参与提炼」仍可收录、浏览和搜索该来源。移除目录才停止收录。可用「查找本机来源」补充新客户端，自定义位置和其他账号可手动添加。完整清单与本机验证情况见[客户端核对表](plans/2026-12-29-cross-client-memory/12-client-coverage.md)。也可以通过 CLI 授权。以下以 Codex 的默认会话目录为例，使用自定义 `CODEX_HOME` 时请改为实际的 `sessions` 目录。

```powershell
pro-memory config set collector.mode native
pro-memory config set collector.root.codex "$HOME/.codex/sessions"
# 可选，关闭 Codex 提炼，恢复时将 false 改为 true
# pro-memory config set collector.extract.codex false
pro-memory sync --scan-only
pro-memory doctor
```

默认从授权时开始整理新消息。若希望首次接入就整理近期历史，请在设置目录**之前**运行 `pro-memory config set collector.history true`。已用旧版整理过的历史建议保留默认值，避免重复提炼。

`sync --scan-only` 只更新本地采集进度和记录，该命令本身不调用模型。若只想检查本地采集，请在授权前通过 `pro-memory config set sync.auto_trigger false` 关闭自动整理。运行 `pro-memory sync` 会先补扫再用已配置的模型整理，可能向模型服务发送过滤后的会话内容。自动监听和补扫需要桌面工作台驻留。仅用 CLI 时按需运行 `sync`。详见[升级与采集设置](docs/operations.md)。

### 4. 按需开启自动注入

新装时各宿主的注入与召回默认关闭，升级保留原开关。安装 Hook 和启用注入是两步。只开启需要的宿主，不影响会话采集与提炼。

想让某个工作文件夹在所有客户端中只保留历史或完全关闭自动记忆，可在「设置 → [排除目录](docs/operations.md#按工作目录控制记忆)」添加它。默认包含子目录，可为个别子目录恢复正常使用。

```bash
# 先预览目标路径
pro-memory hooks install --host all --dry-run

# 确认无误后安装（自动备份原配置）
pro-memory hooks install --host all
pro-memory hooks enable --host codex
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
- 已安装并启用 Hook 的会话会自动注入并提示 AI 不再重复读取 `.pro-memory/`；未安装 Hook 的环境直接阅读 40 行 `notes.md` 即可。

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

记忆页和会话页是「范围 / 列表 / 详情」三栏，整理页和项目页是「列表 / 详情」两栏（分隔线可拖动并记住宽度，窗口窄时记忆页和会话页的范围栏收进抽屉），分栏思路参考了 [kioku](https://github.com/lonelyman0108/kioku)，配色沿用原来的纸墨风格：

- **记忆**：左栏先选范围（全部记忆、全局、各项目，有场域时按场域分组），列表顶部固定该范围的开场笔记，分类和回收站用列表上方的标签切换；笔记就地编辑（分栏预览、`Ctrl+S`、后台改动先对比、快照还原）；事实编辑留版本历史，复核、遗忘（可撤销）、回收站恢复、多选批量处理。
- **[共享记忆](docs/shared-memory.md)** · 在「记忆 → 共享记忆」看开场全局档案。在顶栏点「原生记忆」，默认查当前项目和全局。程序核实本机正在使用的来源，优先显示记忆。摘要、指令和文档单独筛选。支持按客户端、时间和关键词查找，用目录和 `Ctrl+F` 读长文，核实来源后可回到对应的 Codex 会话。可补充自定义位置，或在「管理来源」隐藏、恢复。工作台编辑受支持的文件时逐次预览确认，写入前自动备份，无需开启 CLI 或 MCP 写权限。采纳到本软件的项目或全局记忆需另行确认。全局偏好有项目特例时，可在事实明细中单独添加例外。
- **整理**：列表上方三个页签。「待处理」按类型标签筛选体检发现，近似重复合并、超长条目拆分逐条核对，过期计划、低采纳、失效项目可多选批量处理，`A` 应用 / `E` 改写 / `D` 忽略；「后台整理」看队列数字、待整理捕获、整理批次和 `sync.log`；「瘦身提案」按项目生成、在 Diff 里审阅后应用。
- **项目**：用标签按角色、状态筛选，场域在列表上方切换；编辑角色、场域、别名、简介，扫描目录先预览再登记，启用跨机随行，清理失效项目。
- **会话** · `Ctrl+4` 打开本机已收录问答。按客户端、项目、时间和归档筛选，搜索原话跳到具体消息，或只看自己的提问。从命中处查看前后文、对应项目记忆和可用的续聊方式。可选来源、支持格式和限制见[来源目录表](docs/operations.md#会话目录和可识别格式)。浏览和搜索不触发提炼。
- **顶栏** · 「记忆、整理、项目」用于管理自己的记忆。分隔线右侧的「原生记忆、会话」用于查阅各客户端的资料。点「搜索或跳转」或按 `Ctrl+K`，默认聚合记忆、原生记忆、历史会话、项目和命令。按 `Tab` 切换类型，`Shift+Tab` 反向切换。`Ctrl+Shift+F` 直达完整检索。右侧可查看或取消后台整理。
- **设置 / 使用说明**（每页左下角，`Ctrl+,` / `F1`）：对话来源、模型与召回、密钥（只显示来源）、6 个宿主 Hook 先看 Diff 再写入、预算策略与健康诊断。

`install\install.ps1` 会一起装好桌面版；只想本地打包看看时：

```bash
go -C gui tool mygo build    # 产物：gui/build/windows-amd64/Pro Memory.exe 与安装包 pro-memory-setup-*.exe
```

「立即整理」和 Hook 安装会调用 `pro-memory` CLI（exe 同目录或 `PATH` 上）。

---

## CLI 命令速查

| 命令 | 用途 |
| --- | --- |
| `pro-memory setup` | 初始化 `~/.pro-memory/config.json` 和整理模型 |
| `pro-memory config list \| set <k> <v> \| unset <llm.api_key\|recall.api_key>` | 查看（脱敏）或修改配置与本机隔离凭据 |
| `pro-memory history` | [查看客户端、检索会话、定位原文或核实单项详情](docs/history.md)，可加 `--all` 查全部已授权历史 |
| `pro-memory memory find "导出" --limit 4` | [按来源交错展示命中片段](docs/shared-memory.md#统一检索与来源追溯)，可用 `--agent` 限定客户端 |
| `pro-memory memory trace --id <事实ID>` | 追溯可核实的依据。用 `--session <会话引用>` 可反查当前项目相关事实 |
| `pro-memory memory profile` | 只看当前[开场全局档案](docs/shared-memory.md#查看开场全局档案)，不附项目笔记 |
| `pro-memory history-clear --agent codex --preview` | [只预览本地可清理的浏览副本](docs/history.md#清理本地浏览副本)，不改客户端原件和长期记忆 |
| `pro-memory memory discover` | [核对候选位置](docs/shared-memory.md#核对候选与手动补充位置)，只列元数据。需要补充时可用 `memory grant --candidate` |
| `pro-memory memory sources` | [查看可读来源](docs/shared-memory.md#查看和管理原生记忆)，含自动识别和手动添加的位置。用 `native-list` 搜索，再按需 `native-read` |
| `pro-memory memory search` | [核对全局与当前项目的生效事实](docs/shared-memory.md#查询生效事实)，也可按版本提交纠错建议 |
| `pro-memory mcp` | [本机 stdio 服务](docs/history.md#接入-mcp)默认只读当前项目历史。[记忆查询、发现、写回、提交建议分别启用](docs/shared-memory.md#接入-mcp) |
| `pro-memory sync --scan-only` | 增量采集已授权的本机会话，不调用整理模型 |
| `pro-memory sync [--dry-run] [--wait-idle] [--idle-grace N] [--max-wait N]` | 补扫并整理，`--dry-run` 仅预览待处理任务，不补扫 |
| `pro-memory sync --retry-failed` | 恢复可重试的延迟及挂起批次并执行前台整理。结果不明或落库失败的批次保留待核对。先用 `pro-memory doctor` 查看挂起数量，用 `sync.log` 核对失败原因。 |
| `pro-memory sync --list-paused` / `--drop-paused <id>` | 只读列出挂起批次（脱敏预览、来源游标及可核实的失败分类）/ 丢弃指定的一批挂起批次，丢弃记入 `sync.log` |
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
| `pro-memory status` / `pro-memory doctor` | 查看记忆统计与健康自检，包括分宿主 Hook 活动覆盖和已归因记忆的采纳估计 |
| `pro-memory usage [--days 7] [--json]` | [核对 Jev 计费输入](docs/operations.md#jev-输入用量)，按模型和请求阶段汇总，单列合并请求和未上报用量 |

---

## 许可

[MIT](./LICENSE)。部分算法移植自 [lonelyman0108/kioku](https://github.com/lonelyman0108/kioku)（Apache-2.0），归属见 [NOTICE](./NOTICE)。
