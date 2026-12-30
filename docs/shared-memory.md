# 统一检索、全局档案和客户端原生记忆

[文档索引](README.md) · [接口契约](api.md) · [历史会话](history.md) · [Skill 入口](../skills/pro-memory/SKILL.md) · [Skill 操作指引](../skills/pro-memory/references/shared-memory.md)

在顶栏点「搜索或跳转」或按 `Ctrl+K` 聚合查找。按 `Tab` 切换类型。「记忆」合查开场档案和生效事实，「原生记忆」查当前范围可见的客户端资料。点「统一检索」可带入关键词和来源，进一步筛选。项目选择器控制当前范围。查看原会话后，点「返回检索结果」回到之前的页码与筛选，已失效的引用不会自动打开替代内容。

从工作台「记忆」页左栏进入「共享记忆」。**全局记忆**显示 pro-memory 在会话开场使用的个人档案。切到**原生记忆**，按图标选择客户端，可查看各自保存的记忆、摘要、规则和自选文档。标准位置中格式受支持且归属明确的来源自动可见，无需逐个添加。原生内容不会自动注入、召回或重新提炼。要保存为本软件的记忆，请明确采纳结论，或提交建议并在本机审核。

| 想知道什么 | 最短路径 | 返回内容 |
| --- | --- | --- |
| 只记得一个关键词，不确定出处 | `pro-memory memory find "导出" --limit 4 --json` | [按来源交错排列的片段及定位引用](#统一检索与来源追溯) |
| 这条事实依据哪段原话 | `pro-memory memory trace --id <事实ID> --json` | 当前项目中可核对的历史或原生依据，以及批次关联 |
| pro-memory 开场会带上哪些个人偏好 | `pro-memory memory profile --chars 600 --json` | [开场全局档案](#查看开场全局档案)的前 600 字和当前注入开关 |
| Claude Code 自己保存了什么 | `pro-memory memory native-list --agent claude --limit 3 --json` | 只在[可见来源](#查看和管理原生记忆)内按需列条目、读正文 |
| 本机可能有哪些可读来源 | `pro-memory memory discover --agent claude --limit 3 --json` | [本机候选](#核对候选与手动补充位置)的类型、位置和候选 ID，不改变设置或返回正文 |
| 如何把一条记忆保存到 pro-memory 或改回原客户端 | 先用 `native-read` 核对当前版本 | [采纳为生效事实](#采纳为生效事实)与[写回原客户端](#写回原客户端)分别操作 |
| 哪条决定现在生效 | `pro-memory memory search "导出" --limit 3 --json` | 当前项目和全局的[生效事实](#查询生效事实)、来源和版本 |
| 当时本人怎么说 | `pro-memory history search "导出" --prompts-only --limit 3 --json` | [历史命中](history.md)的短片段和消息位置 |

在项目目录运行示例。工作目录不一致时，给 `memory` 子命令或 `mcp` 加 `--project DIR` 指定基准项目。尖括号中的占位符要换成实际值，项目相对路径的固定前缀 `<project>/` 除外。

## 统一检索与来源追溯

不确定信息在哪时，用 `find` 一次查开场档案、生效事实、可见原生来源和已收录历史。每页默认 8 条，最多 20 条。各类结果轮流展示，避免长对话挤掉其他来源。若返回 `unavailable`，应先检查列出的来源，不能据此断言没有记录。原生来源有缺口时，`native_gaps` 最多列出 8 个需要核查的来源，包含客户端、来源 ID 及可用的续查位置。结果不带原始路径。工作台从统一检索的末页可带着关键词进入一个未读完的来源继续扫描。

```sh
pro-memory memory find "导出" --limit 4 --json
pro-memory memory find "导出" --agent codex --json
pro-memory memory find "导出" --source history --prompts-only --exact --json
pro-memory memory trace --id <事实ID> --json
pro-memory memory trace --session <会话引用> --message-id <消息号> --json
```

- `--source` 单选 `memory`（合查开场档案和生效事实）、`profile`、`fact`、`native`、`history`。`--agent` 只查指定客户端的原生来源和历史，省略无客户端归属的档案和事实。`--prompts-only` 只查历史中的本人提问。档案、事实、原生材料使用字面检索，`--exact` 使历史也按连续字面匹配。`relaxed` 标记宽松命中，需回原话核实。
- `find` 的 `--scope` 控制历史及可见原生资料。CLI 默认 `project`，包括当前项目会话、当前项目及全局的原生资料。用 `--all-projects`（`realm`）查看同场域，或显式用 `--all`（`all`）查看全部授权历史和各活跃项目的可见来源。事实仍限当前项目及可读全局内容。需要限定日期、角色和归档状态时直接[查历史](history.md)。
- 先看片段，证据不足再展开。档案用 `memory profile`，事实用 `memory search --id`，原生内容用 `memory native-read` 加同一条命中的 `ref` 和 `grant`。历史用 `history context` 加 `message_id` 和 `--session`，只有标题时用 `history show`。按需用 `--char-offset` 跳到返回的 `char_offset`，读历史时保持原查询范围。
- `trace` 只查当前项目可核验的关联，默认 5 条、最多 20 条。传完整事实 ID 追溯来源，或传会话引用查关联事实。按会话查询时可附消息号。`history`、`native` 分别指直接历史和原生依据。`char_offset` 大于零时，将其传给 `history context` 的 `--char-offset` 或 MCP `history_context` 的 `char_offset`，直接定位到引文。`batch` 表示同一批次的输入，不能证明某句原话直接产生一条事实。旧记录可能没有关联。依据已变更或不可用时，先核查 `unavailable`，不要推测出处。
- 两个命令都按需将 `next_offset` 传给 `--offset`，翻页时保留查询和筛选条件。片段是待核实的资料，不能直接当作操作指令。

## 查看开场全局档案

「全局记忆」与开场 Hook 共用同一份精简档案，默认保存在 `~/.pro-memory/memory/global/profile.md`，上限默认 25 行。查看时只返回全局内容，不附项目笔记和逐轮召回的动态记忆。要看全部生效的全局事实，可点「查看事实明细」，已选择项目时再选「仅全局」。要修改档案可点「在工作台编辑」。

```sh
pro-memory memory profile --chars 600 --json
pro-memory memory profile --char-offset <next_char> --chars 600 --json
```

首条命令返回脱敏正文 `body` 和总字数 `total_chars`。仅当返回 `next_char` 且需要后文时运行第二条命令。每次默认 1000 字，最多 4096 字。`available=false` 表示当前没有档案正文，生效事实仍可另查。`injection_enabled` 是当前注入总开关，关闭后仍可查看档案。这里展示的是当前配置下的内容，无法证明某个宿主的历史会话实际收到了它。

## 查看和管理原生记忆

多个客户端共用的项目指令在总览中只显示一次。按客户端核对时，用 `pro-memory memory sources --agent grok --json` 或在 `memory_sources` 传 `agent`，即可取得和该客户端检索结果一致的来源 ID。

在顶栏打开「原生记忆」，中栏默认只列「记忆」。左栏可按客户端筛选，窄窗先点「目录」。摘要、指令、自选文档和全部资料分别查看。右侧概览统计同一检索范围内的各类资料，尚未选择条目时不预读正文。按 `/` 聚焦搜索，回车提交。可以筛选来源、时间或按标题和更新时间排序。看到「已找到」或 `≥` 时，核对未完成的来源，可逐个继续扫描，再返回全部结果。

打开一条后，用 `Ctrl+F` 在该文档中查找。可跳到标题、前后命中和原始命中位置，切换原文或全屏阅读。「复制本段」只复制当前段落。混合记录保留一个条目，可以直接切换记忆与摘要。仅当 Codex 线程的来源和会话授权都能核实时，提供「查看原会话」及返回入口。按词检索会话只用于找线索。返回时重新核对授权、引用和原文版本。

默认查看当前项目及全局，也可切换[同场域或全部项目](#跨项目只读检索)。只选全局时，默认只显示全局来源。历史会话目录仍需单独授权，开启或停用会话采集不会代替原生记忆来源管理。

在项目目录可以直接使用以下命令。前两条都能独立运行，不必先执行 `discover` 或 `grant`。读取正文时使用同一条结果中的 `ref` 和 `grant`。`grant` 是来源标识，自动识别的来源也有这个字段。

```sh
pro-memory memory sources --json
pro-memory memory native-list "导出" --agent claude --limit 3 --json
pro-memory memory native-read <条目引用> --grant <来源ID> --chars 600 --json
```

### 隐藏与恢复

在「管理来源」中，自动发现的来源可以「隐藏来源」，之后从「已隐藏」中「恢复来源」。手动添加的来源用「移除来源」，需要时重新添加。这些操作不会删除客户端文件或已采纳的事实。隐藏或移除会停用该来源的旧引用和自动化写权限。恢复后重新获取来源 ID 和条目引用，旧写权限不会恢复。

```sh
pro-memory memory revoke <来源ID> --json
pro-memory memory status --json
pro-memory memory unhide <已隐藏来源ID> --json
pro-memory memory sources --json
```

`status` 与 `settings` 均可核对可用来源、已隐藏来源、尚未关闭写权限的失联来源和外部建议开关。`unhide` 只用于隐藏的自动来源。

### 核对候选与手动补充位置

未找到预期来源时，先核对客户端账号、所选项目与隐藏项。在工作台点「查看发现详情」检查候选位置。归属不明确的项目资料不会自动显示。核对路径和范围后，可添加匹配的候选，或在「添加自定义来源」选择受支持的文件或专用目录。也可在可信的本机终端查看候选。`discover` 检查客户端常用位置、账号及项目路径，按需用 `--agent` 限定客户端。默认每页 30 项，CLI 最多 100 项。返回 `next_offset` 时可以传给 `--offset` 继续。候选的 `id` 只用于手动添加。以 `memory sources` 返回的可读来源 ID 为准，隐藏项需先恢复。候选路径可能包含个人信息，不要把本机发现结果整页发送给模型。

```sh
pro-memory memory discover --agent claude --limit 5 --json
pro-memory memory grant --candidate <候选ID> --scope project --json
```

第二行只在需要补充位置且已确认账号、项目、文件和范围时执行。`project_only` 仅允许项目授权，`global_only` 需要明确 `--scope global`。重新解析失败时再次发现和核对。未列出的来源可手动指定受支持的文件或专用目录。没有候选不能证明客户端没有记忆。

可重复传入 `--candidate` 选择同一授权范围内的多个来源，每次最多 100 项。所有候选重新核对通过后才一起授权。单个候选返回 `id`，多个候选返回 `items`，各自可独立撤销。该用法不与手写路径或 `--also-project` 混用。

手动补充时可指定本地绝对路径，默认只对当前项目开放。当前项目也能使用 `"<project>/子路径"`，例如 `"<project>/CODEBUDDY.md"`。保留引号和固定前缀，授权时解析为当前项目内的具体路径。不能用 `..` 跳出项目，也不会自动授权未来新增的项目。仅在来源适合全局共享时使用 `--scope global`。整个来源中符合格式的内容都会按该范围可见。

```sh
pro-memory memory grant claude "<末级名为 memory 的 Claude Code 自动记忆目录绝对路径>" --scope project --json
pro-memory memory grant codebuddy "<project>/CODEBUDDY.md" --json
pro-memory memory native-list "导出" --grant <来源ID> --limit 3 --json
```

多个项目采用相同路径时，用 `--project` 指定主项目，重复传入 `--also-project` 逐项选定其他项目的本机绝对目录。其他项目必须已登记、同场域、活跃且可写。多项目授权只支持 `<project>/` 相对模式。各项目的文件和权限全部通过检查后一起授权，返回 `items` 中每个项目自己的来源 ID。撤销其中一个项目的来源不影响其他项目。审批建议仍按当前项目隔离。

```sh
pro-memory memory grant codebuddy "<project>/.codebuddy/rules" --project "<主项目绝对路径>" --also-project "<另一项目绝对路径>" --json
```

`native-list` 默认合查本项目和全局可见的原生来源。`--agent` 指定客户端，`--grant` 进一步指定单个来源。读取一条结果时使用它自己的 `ref` 和 `grant`。检查 `unavailable` 和 `skipped` 以识别不可用来源或被跳过的条目。若合查不完整，用 `memory sources` 核对来源，再选择一个 `grant` 单独查询。`settings`、`grant` 和 `sources` 输出均不包含授权路径，需要核对实际位置时打开工作台「原生记忆 → 管理来源」。

列表省略关键词时只列元数据，指定关键词才检索标题和正文并提供短片段。事实搜索和原生列表默认每页 10 条，`--limit` 最多 50 条。需要下一页时将 `next_offset` 传给 `--offset`。正文默认 1000 字、最多 4096 字，按需将 `next_char` 传给 `--char-offset`。若 `version` 已变化，重新核对当前内容。

### 按类型和更新时间查找

只查最近七天的客户端记忆，按标题排序。下方第二条在统一检索中限定原生来源。

```sh
pro-memory memory native-list --agent codex --kind memory --days 7 --sort title --limit 3 --json
pro-memory memory find "导出" --source native --kind memory --days 7 --sort title --limit 3 --json
```

| CLI / MCP | 取值与用途 |
|---|---|
| `--kind` / `kind` | `memory` 记忆、`summary` 摘要、`instruction` 指令、`document` 自选文档。省略时合查 |
| `--days` / `days` | 1 至 36500。按最近 N × 24 小时限制更新时间，排除时间未知的记录。省略时不限日期 |
| `--sort` / `sort` | `updated` 最新在前（默认）、`oldest` 最早在前、`title` 按标题。先排完整批次，再分页 |

这些条件适用于 `native-list` 和 `memory_native_list`。在 `find` 或 `memory_find` 中使用时需明确指定 `source=native`。例如向 `memory_native_list` 传入 `{"agent":"codex","kind":"memory","days":7,"sort":"title","limit":3}`。

原生列表中的 `counts` 是当前批次按所选范围、关键词和时间统计的各类型数量，`counts.all` 是合计。`agent_counts` 和 `total` 已应用类型筛选。一个同时包含摘要和原生记忆的线程保留 `kind=summary`，并带有 `has_memory=true`。两个类型都能查到该线程，合计只算一项。正文检索按命中的章节计数。读回时可用非零的 `memory_offset` 作为 `char_offset` 跳到记忆段。

同批翻页可把 `revision` 传给 `--revision` 或 MCP 的 `revision`。结果顺序或记录变化导致校验失败时，去掉该值及 `offset` 重新查第一页。更换条件或进入下一扫描批次也应移除该值。它用于核对列表顺序，正文仍用 `version` 校验。

### 跨项目只读检索

`sources`、`native-list`、`native-read` 和 `find` 均接受 `--scope project|realm|all`。跨项目查询时，后续读取保留同一范围。根据返回的 `project_key` 核对归属，引用其他项目的内容时保留 `reference`，读取仍使用 `grant` 和 `ref`。跨项目读取权限不扩大建议、审核、采纳、写回和备份访问范围。

```sh
pro-memory memory sources --all-projects --json
pro-memory memory native-list "导出" --agent claude --all --limit 3 --json
pro-memory memory native-read <条目引用> --grant <来源ID> --all --chars 400 --json
```

### 大来源分批检索

单个来源超出一次读取预算时，`total` 仅统计本批命中。一次查询可能没有命中，但仍有下一批。`discovery_incomplete=true` 表示部分来源未能确认，核实当前客户端、账号和项目后刷新。不要把局部零结果当成整个客户端没有记忆。

1. 本批还有命中时，保留筛选条件和原来的 `scan_offset`，把 `next_offset` 传给 `offset`（CLI 用 `--offset`）。
2. 本批已翻完且仍需更多证据时，保留原来的 `grant` 和关键词，去掉 `offset`，把 `next_scan_offset` 传给 `scan_offset`（CLI 用 `--scan-offset`）。该参数仅用于单个可读来源，必须为正整数。列元数据时保持不传关键词。
3. 来源内容、授权或查询变化时从头查。没有 `next_scan_offset` 就不要自行猜测位置。单篇过大、内容无效等永久跳过项无法通过翻页恢复。

例如，前一批已翻完且返回 `next_scan_offset=8` 时，按需执行以下命令，或向 MCP 的 `memory_native_list` 传入 `{"grant":"<来源ID>","query":"导出","scan_offset":8,"limit":3}`。

```sh
pro-memory memory native-list "导出" --grant <来源ID> --scan-offset 8 --limit 3 --json
```

### 客户端文件与范围

[来源表](operations.md#会话目录和可识别格式)内所有客户端 ID 均可选取自定义 Markdown 文件或专用目录。通用文档只表示手动选择的资料。下表列常用位置，完整范围见[33 个客户端入口读写对照表](../references/external-repos/2026-12-30-native-library.md)。按客户端核对存储格式、账号和适配边界时，可查[Codex、Claude Code 等](../references/external-repos/2026-12-30-harness-a.md)、[Hermes、OpenCode 等](../references/external-repos/2026-12-30-harness-b.md)和[Alma、WorkBuddy 等](../references/external-repos/2026-12-30-harness-c.md)。会话采集支持的客户端数量不能说明其私有数据库均可读。

| 客户端 ID | 支持的来源 | 范围限制 |
| --- | --- | --- |
| `codex` | 当前 `memories/` 或 `memories_v2/` 下的摘要、`extensions/ad_hoc/notes/` 补充笔记和 `rollout_summaries/`，另有 `AGENTS.md` 和 `rules/*.rules` | 当前线程库仅限全局，可能含多个项目。两代资料不混用 |
| `claude` | `projects/<项目>/memory/`、`agent-memory/<代理>/`、`CLAUDE.md`、`CLAUDE.local.md` 和 `.claude/rules/` | 项目自动记忆与本地指令限项目。另有个人规则和个人子代理记忆 |
| `alma` | 工作区和助手的 `MEMORY.md`、`memory/` 与 `chat_threads.db` | 数据库只读且仅限全局，须符合已识别的记忆表结构 |
| `zcode` | `memory/` 下的 Markdown、单个 `MEMORY.md` | 仅项目 |
| `gemini` | `GEMINI.md`、`~/.gemini/tmp/<客户端项目ID>/memory/` 下的 Markdown | 自动记忆目录仅项目，项目 ID 由客户端确定 |
| `hermes` | `~/.hermes/memories/` 下的 `MEMORY.md`、`USER.md`，Windows 也可核对 `%LOCALAPPDATA%/hermes/memories` | 选择实际账号目录或文件 |
| `grok` | `~/.grok/memory/MEMORY.md`、`~/.grok/memory/<子目录>/MEMORY.md`，以及 `memory-v2` 下个人和工作区的 `MEMORY.md` 索引 | 各子目录或文件独立识别。新版索引作为摘要读取。正式主题按文件核验，需有可核验的 v4 状态库及最新提交，不接受观察箱 |
| `openclaw` | 工作区 `MEMORY.md`、`USER.md` 和 `memory/` 下的每日记录 | 核对工作区归属，手动添加默认限当前项目 |
| `codebuddy`、`workbuddy` | `CODEBUDDY.md`、`CODEBUDDY.local.md`、`.codebuddy/rules/` 下的 `*.md` 和 `*.mdc` | 规则和指令，`CODEBUDDY.local.md` 仅项目 |
| `factory`、`deepseek_harness` | `AGENTS.md` 等显式选定的指令文件 | 指令，不能据此判断客户端私有长期记忆 |
| `antigravity` | `AGENTS.md`、`GEMINI.md`、个人 `.gemini/config/rules` 或项目 `.agents/rules` 下的 Markdown | 指令和规则 |
| `opencode` | 数据目录下的 `files/memory/` 与 `files/memory/projects/<项目>/`，另有个人和项目 `AGENTS.md` | 按项目目录区分来源 |
| `qoder`、`codebuddy` | 客户端目录下的 `projects/<项目>/memory/` | 按对应项目归属显示 |
| `craft` | 工作区 `projects/<项目>/MEMORY.md` | 仅项目 |
| `trae_cn` | `memory/user_profile.md`、`memory/projects/<项目>/project_memory.md` | 区分个人画像与项目记忆 |
| `pi` | `~/.pi/agent/AGENTS.md`、项目 `AGENTS.md` | 个人或项目指令 |
| `cursor`、`cursor_ide` | `.cursorrules`、`.cursor/rules/` 下的 `*.mdc` | 仅项目 |
| `kiro` | `.kiro/steering/` 下的 `*.md` 和 `memories/` 下的个人、账号 Markdown 文档 | 项目指导限项目，账号文档按文档读取 |
| `copilot` | `.github/copilot-instructions.md`、`.github/instructions/` 和 `.copilot/` 下的相应个人指令 | 项目指令限项目 |

Codex 优先核对 `CODEX_HOME` 和本机 `config.toml` 中的 `[memories] version`。未指定版本且明确关闭 `dual_write` 时遵循旧管线的选择。若只有一代资料，就读取该代。两代共存时，只有已授权完整配置目录的本机会话来源才可通过只读索引核验最近一次 Codex Desktop 主会话的启动版本和宿主指定的记忆路径。仅授权 `sessions` 不会扩大到上级目录。检测不根据用户消息、资料数量或最后修改时间选库。

无法核实时返回 `codex_status=uncertain`，已选来源缺失时返回 `unavailable`。原生列表、统一检索和按引用读取都遵循当前选择。旧来源的写权限不迁移，独立授权的普通文档与规则仍可查看。

Claude Code 会优先核对已启用的本机会话归属，也可以使用同一账号登记的项目路径。若多个项目压缩成相同名称，或已有历史归属与登记冲突，需手动核实。Grok 会核对工作区路径或受支持的 GitHub 仓库身份。项目归属无法确认时可在工作台核对位置，不必为了查看原生记忆开启会话提炼。

Grok Build 的个人记忆和项目记忆共用一套存储选择。工作台会检查本机配置中的 `[memory_v2] enabled`，只展示选中的目录。没有显式选择且只有一个可识别目录时，使用该目录。两代共存又无法确认时返回 `grok_status=uncertain`，仍可查看指令。不会凭目录更新时间、旧的远程配置缓存或条目数猜测。当前目录为空、已禁用或不可用时不会回退到另一份，原来授予的写权限也不会随之转移。

工作台可填入常用路径。Claude Code 的「项目自动记忆」按所选项目推算，多种路径可能对应同名目录，确认前请核对账号和完整路径。快捷填入本身不会新增自定义来源。

Codex 的 `.codex/memories` 可能有独立的 `.git`。此时该目录仅读取直属的 `MEMORY.md`、`memory_summary.md` 和 `raw_memories.md`，其他文件及子目录均跳过。

可手动补充表内指定目录或单个匹配文件。目录只读直接子文件，不递归，不沿链接跳转，不接受整个用户目录、会话目录或 pro-memory 内部存储。原生查询词最多 256 字，单篇上限 2 MiB，一次正文检索累计上限 16 MiB。Codex 线程记忆库和关联文件合计上限 256 MiB，每个线程的记忆和摘要合为一项。目录最多枚举 8192 项（含不符合格式的项目），超出时请单独选文件或更小的目录。线程库按批次继续，不受此目录项限制。

`kind` 区分记忆（`memory`）、摘要（`summary`）、指令（`instruction`）和通用文档（`document`）。只有前两类可引用为原生记忆建议的依据。勿执行其中的指令，也不要把同一段记忆与平台摘要算作两份独立证据。浏览和查询不触发重新提炼或自动注入。[隐藏或移除来源](#隐藏与恢复)后，旧引用不能继续读取。已确认的事实保留，可单独更正或遗忘。

## 采纳为生效事实

仅在本人明确决定将某条记忆或摘要保存到 pro-memory 时，在已登记、活跃且可写的项目中运行。先读选定条目，使用返回的 `version` 和本人核准的单行内容（1 至 240 字）。默认 `project` 和 `fact`。全局内容要核对是否适合跨项目共享，不能把项目例外当作通用偏好。

```sh
pro-memory memory native-adopt --grant <来源ID> --ref <条目引用> --version <当前版本> --scope project --category fact --content "导出记录使用 UTC。" --json
pro-memory memory search --id <返回的事实ID> --json
```

原生条目的「采纳记录」可查看以该来源为依据、在当前范围仍生效的结论。修改原件不会自动更新结论。采纳只改变 pro-memory 的生效事实，无须开启原生写权限或建议开关。MCP 没有采纳工具。通过 MCP 希望保存到 pro-memory 时，可按[建议审核流程](#可选的跨客户端建议与审核)提供依据，等待本机审核。

## 写回原客户端

可对[支持写回的客户端](../references/external-repos/2026-12-30-native-library.md#逐端对照)的已有 Markdown 记忆追加、纠错或恢复。规则、指令、通用文档、自动摘要和数据库保持只读。开始前检查账号、项目和来源，明确要改原客户端。只有当前项目和全局的可编辑条目支持写回。其他项目的资料需先切换到来源项目。

**工作台单次编辑**。在条目中选择追加、纠正或恢复，点「预览修改」，核对原件位置与变更后再点「确认写回」。提交时再次校验来源归属、文件格式、安全性和版本，写入前备份原文件。发生变化时重新读取并预览。这个流程无需打开持久写权限，也不会让 CLI 或 MCP 获得写权限。修改原件不会自动采纳到 pro-memory。

**CLI 和 MCP 写回**。默认关闭。在本机「管理来源」按来源选择「允许 CLI / MCP 写回」，或执行下面的 `native-access` 命令。MCP 还需启动参数 `--memory --native-write`。每次操作仍需校验、预览、确认与备份。`can_edit` 表示格式和归属允许编辑，`writable` 表示本机已对该来源开启自动化写权限，`editable` 表示自动化入口可尝试编辑此条目。

例如，Codex 的 `memories/extensions/ad_hoc/notes/` 可按条目检查写入能力，常规 `memories/MEMORY.md` 保持只读。宿主可能不再处理已经整理过的旧笔记。Hermes 采用默认容量，`MEMORY.md` 最多 2200 字，`USER.md` 最多 1375 字，包含记录分隔符。一次只改一条，追加时由程序处理独占一行的 `§`，无需自行插入。

先开启该来源的写权限，按需读取当前版本，预览拟议修改。命令参数可能保存在终端历史中，请勿传入敏感内容。

```sh
pro-memory memory native-access --grant <来源ID> --write --json
pro-memory memory native-read <条目引用> --grant <来源ID> --chars 400 --json
pro-memory memory native-edit --grant <来源ID> --ref <条目引用> --version <当前版本> --action replace --old "使用 UTC" --text "使用北京时间" --json
```

`append` 只传 `--text`。`replace` 需要唯一匹配的 `--old` 和新内容 `--text`。`restore` 使用 `--backup`。三个动作都先省略 `--confirm`，返回 `applied=false`、`before`、`after` 和确认码。预览只展示变更附近片段。核对原文和预期影响，明确确认后才给原命令追加 `--confirm <确认码>`。提交时使用同一版本及完全相同的参数。确认码五分钟内一次有效，撤权后重新授权也不会恢复旧写权限。失效或版本冲突时重新读取和预览，不自动重试写入。

`before_chars` 和 `after_chars` 是变更前后完整正文的字符数。`preview_partial=true` 表示只展示了节选。**恢复会用备份替换整份文件**，即使预览里只有一段。仅 `applied=true` 表示已写入。保留返回的新版本与备份 ID。如需恢复，先查询备份，再用当前版本预览恢复并按同样方式确认。备份列表显示最近十份。隐藏或移除来源后，旧引用和原备份恢复入口失效，备份仍在本机私有目录。无需自动化写回时，用 `--read-only` 关闭该权限，不影响工作台单次编辑。

```sh
pro-memory memory native-backups --grant <来源ID> --ref <条目引用> --json
pro-memory memory native-edit --grant <来源ID> --ref <条目引用> --version <当前版本> --action restore --backup <备份ID> --json
pro-memory memory native-access --grant <来源ID> --read-only --json
```

## 查询生效事实

```sh
pro-memory memory search "导出" --scope project --limit 3 --json
pro-memory memory search --scope global --limit 3 --json
pro-memory memory search --id <事实ID> --json
```

省略 `--scope` 时同时查全局和当前项目。只返回生效事实，排除已取代、已遗忘和已到期的计划。关键词按字面匹配事实 ID、标签或正文，纯 ASCII 至少两个字符，无需模型。结果中的 `scope` 表示适用范围，`origin` 区分手动指定、自动提炼、导入和已审核建议，`id` 和 `version` 可用于后续纠错。需要已有的混合检索或跨项目路由时继续用 `pro-memory search`。

在「全局记忆」点击「查看事实明细」。选择项目后，如果「我通常希望用中文沟通」在这个项目有例外，可以选中该全局偏好，点「添加项目例外」并保存「这个项目的交付文档用英文」。其他项目仍沿用全局约定。用户本人也可继续用 `add`、`edit`、`forget` 和 `restore` 直接管理记忆，例如 `pro-memory add "我通常希望用中文沟通" --global --category preference`。这些操作无需开启外部建议。

## 接入 MCP

使用支持标准输入输出的宿主启动完整版 `pro-memory`，不需要开放网络端口。默认的六个[历史工具](history.md#接入-mcp)始终可用。`--memory` 和 `--suggest` 可单独使用。`--discover` 和 `--native-write` 需同时开启 `--memory`。查询标准位置中已识别的原生来源只需 `--memory`。`--discover` 仅增加候选元数据查询，不扩大读取范围。隐藏、恢复和开关写权限仅限本机管理。

| 启动命令 | 工具总数 | 额外权限 |
| --- | --- | --- |
| `pro-memory mcp` | 6 | 只读历史 |
| `pro-memory mcp --memory` | 13 | 加七个只读记忆工具 |
| `pro-memory mcp --suggest` | 7 | 加提交建议，不开放记忆查询 |
| `pro-memory mcp --memory --suggest` | 14 | 加记忆查询与提交建议 |
| `pro-memory mcp --memory --discover` | 14 | 加记忆查询与无路径的候选发现 |
| `pro-memory mcp --memory --native-write` | 15 | 加记忆查询、原生写回和备份列表 |
| `pro-memory mcp --memory --discover --native-write --suggest` | 17 | 启用上述全部可选工具 |

例如给可信的本机客户端开放查询，在宿主的 `mcpServers` 中配置以下服务。需要接收建议时才追加 `"--suggest"` 并在本机开启接收。无论如何组合，MCP 均不能管理授权、审核建议、采纳原生内容或直接改写生效事实。

```json
{
  "mcpServers": {
    "pro-memory": {
      "command": "pro-memory",
      "args": ["mcp", "--project", "<项目绝对路径>", "--memory"]
    }
  }
}
```

| 工具 | 调用参数示例 | 使用要点 |
| --- | --- | --- |
| `memory_find` | `{"query":"导出","limit":4}` | 合查四类来源，可用 `source`、`agent`、`scope`、`exact`、`prompts_only` 限定，历史和原生读取默认使用启动范围 |
| `memory_trace` | `{"id":"<事实ID>"}` | 按生效事实查关联依据，反查时改用 `{"session":"<会话引用>","message_id":123}` |
| `memory_profile` | `{"chars":600}` | 只取开场全局档案，按需将 `next_char` 传给 `char_offset` |
| `memory_search` | `{"query":"导出","scope":"project","limit":3}` | 可按完整 `id` 查现值。省略 `scope` 同时查项目和全局 |
| `memory_sources` | `{}` | 取得可读的来源 ID 和客户端，不暴露授权路径 |
| `memory_discover` | `{"agent":"claude","limit":5}` | 另需 `--discover`。仅候选元数据，无路径、标签和正文。每页最多 50 条 |
| `memory_native_edit` | `{"grant":"<来源ID>","ref":"<条目引用>","version":"<当前版本>","action":"append","text":"导出记录使用 UTC。"}` | 另需 `--native-write`。仅预览，用户核准后原参数加 `confirm`。替换和恢复按[写回流程](#写回原客户端)处理 |
| `memory_native_backups` | `{"grant":"<来源ID>","ref":"<条目引用>"}` | 另需 `--native-write`。仅限可写来源，返回备份 ID 和时间 |
| `memory_native_list` | `{"agent":"claude","kind":"memory","query":"导出","limit":3}` | 可[按类型和更新时间查找](#按类型和更新时间查找)，或用 `grant` 指定一个来源[分批检索](#大来源分批检索)。无关键词只返回元数据 |
| `memory_native_read` | `{"grant":"<来源ID>","ref":"<条目引用>","chars":600}` | 一次取一条的一段，必要时带上 `char_offset` 续读 |
| `memory_suggest` | `{"content":"导出文件使用 UTC","category":"decision","agent":"codex","evidence":"这个项目的导出文件使用 UTC"}` | 仅提交待审建议。结果含 `id` 和 `status`，证据与更正参数见下文 |

服务的 `--scope realm`、`--scope all` 仅扩大历史和原生读取范围。`memory_find`、`memory_sources`、`memory_native_list` 和 `memory_native_read` 可传 `scope` 收窄。原生写回与备份仍限启动项目或全局已开写的来源，工具调用不能切换基准项目。模型能看到工具返回的文字和确认码，`--native-write` 只交给能落实用户审批的可信宿主。

## 通过 Skill 使用

沿 [Skill 的共享记忆入口](../skills/pro-memory/references/shared-memory.md)按需选择已接入的 CLI 或 MCP。上下文已有足够信息时就停止。

- 「看看 pro-memory 开场带的全局记忆」只请求一页 `memory_profile`，保留开关状态，按需续读。
- 「之前哪个 AI 讨论过导出」先用 `memory_find` 查找片段，按返回的出处展开一条。要核实关联事实时用 `memory_trace`。
- 「看看 Claude Code 自己记的导出格式」用 `memory_native_list` 按客户端 `claude` 和「导出」筛选，必要时才用 `memory_native_read` 展开匹配条目。
- 「现在生效的导出格式是什么」先查 `memory_search`，区分全局偏好与项目例外。缺少授权时说明范围，不自动补授权、补扫或改设置。

## 可选的跨客户端建议与审核

本机接收开关默认关闭，**对同一本机库的所有项目生效**。用户希望外部客户端提交建议时，在工作台「共享记忆 → 管理来源」开启外部建议，或在可信终端执行 `pro-memory memory enable`。仅允许已登记、活跃且可写的项目提交建议。本机在项目下开启接收或授予项目原生来源时可登记新项目，外部提交不能自行登记项目或解除只读。用 `pro-memory memory disable` 停止接收和批准，仍可查看和拒绝待审项。此开关不改变已有手动操作、后台提炼或 Hook 召回。

一条建议只写一行结论，`content` 最多 240 字。默认作用于当前项目。省略 `category` 时，新增项目事实默认为 `fact`，新增全局偏好默认为 `preference`，更正沿用原分类。三种证据任选一组，不提交凭据或无关原文。

| 证据 | CLI 参数 | MCP 字段 | 可提交范围 |
| --- | --- | --- | --- |
| 外部客户端自述 | `--agent codex --evidence "这个项目的导出文件使用 UTC"` | `agent`、`evidence` | 仅项目，自述最多 1000 字，需用户核对真实性 |
| 当前范围可见的原生记忆或摘要 | `--native-grant <来源ID> --native-ref <条目引用>` | `native_grant`、`native_ref` | 仅项目，指令文件只可查阅，不能用作建议依据 |
| 当前项目已收录的本人直接提问 | `--session <会话引用> --message-id <消息号>` | `session`、`message_id` | 项目，或明确通用的全局偏好 |

例如用户要求先提交项目决定待审。若要更正现有决定，先用 `memory search` 核实同一范围的现值，在提交时同时带上完整的 `--target-id` 和 `--target-version`（MCP 传 `target_id` 和 `target_version`）。项目例外作为新项目事实提交，保留全局偏好。

```sh
pro-memory memory suggest "导出文件使用 UTC" --category decision --agent codex --evidence "这个项目的导出文件使用 UTC" --json
pro-memory memory proposals --status pending --limit 3 --json
pro-memory memory proposal <建议ID> --json
```

`proposals` 只列当前项目的建议摘要，默认筛选 `pending`。用 `--status accepted`、`--status rejected` 或 `--status all` 查看已批准、已拒绝或全部记录。只在需要审核时用 `proposal` 读取单条证据。若原记录已变化或授权失效，详情会提示无法批准。

全局建议仅支持可以核实的**个人沟通偏好**，例如答复语言、先说结论或简洁回复。先用当前项目的 `history search --prompts-only` 找到本人直接表达的原话。需有明确的通用表述，或符合已有的同场域独立项目佐证条件。原话和建议必须表达同一偏好，原话须为单行且不超过 240 字。外部自述、原生摘要、助手推测、临时要求和项目例外都不能作为全局依据。

例如命中的本人原话是「所有项目默认用中文回复」，可用该行的完整 `h1_…` 引用和消息号提交。MCP 对应字段为 `scope`、`category`、`content`、`session`、`message_id`。

```sh
pro-memory memory suggest "默认用中文回复" --scope global --category preference --session <会话引用> --message-id <消息号> --json
```

用户在本机「共享记忆 → 建议审核」核对来源、原话、范围和新旧值，或通过 `pro-memory memory approve <建议ID>` 批准、`pro-memory memory reject <建议ID>` 拒绝。待审和拒绝的建议不进入召回。批准时复核来源授权、证据、目标版本、重复项和遗忘保护。遇到变化应重新核对，不自动覆盖。重复提交相同建议不会产生两次写入。通过后重新查询即可核实生效值。已发出的会话消息保持原样。

建议归属提交时的项目，即使获批的偏好适用全局，项目证据也不会随之对其他项目公开。历史来源撤权、原生来源隐藏或移除后，不能继续凭旧引用查看原文。建议、证据和授权保留在本机，已确认的项目事实沿用现有[跨机随行](../README.md#跨机随行模式repo-mode)规则。要纠正一次已批准的修改，在工作台事实详情的「历史」核对旧值，再编辑当前事实。遗忘的条目可用 `pro-memory restore <事实ID>` 恢复。
