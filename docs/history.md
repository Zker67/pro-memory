# 按需查历史会话

[文档索引](README.md) · [接口契约](api.md) · [共享记忆](shared-memory.md) · [Skill 入口](../skills/pro-memory/SKILL.md)

想确认「上次用另一个 AI 讨论导出时间时，具体是怎么说的」，用 `history search`。想查已经提炼的长期记忆，仍用 `pro-memory search`。常规查询只读已授权、已收录的本地数据。只有单独请求工具摘要、来源状态或续聊提示时才核验对应原件。查询不重新采集、不调模型、不向整理队列提交任务。使用这些工具无需安装 Wake。

历史查询只依赖会话目录和可见范围。关闭某个来源的提炼，或关闭该宿主的注入和召回，均不会移除它的历史。

客户端列表和可读格式见[来源目录表](operations.md#会话目录和可识别格式)。例如 `pro-memory history list --agent alma --all --limit 3` 能列出已授权的 Alma 会话，包括未归属记录。`--agent claude` 或 MCP 的 `agent=claude` 会覆盖该客户端当前授权的所有账号。使用结果中的 `session` 读取上下文，同名会话不会跨账号拼接。移除授权后，已打开的服务也会复核查询范围。

## 可选的独立历史命令

已安装完整版时，单次查询建议直接用 `pro-memory history`。仅需分发只读功能时，可单独构建体积较小的命令。Windows 上创建进程的耗时还受可执行文件和系统负载影响，体积较小的版本有时启动更慢。以下示例在仓库根运行，不安装或替换任何程序。

```powershell
go build -trimpath -ldflags '-s -w' -o bin/pro-memory-history.exe ./cmd/pro-memory-history
.\bin\pro-memory-history.exe search "导出 时间戳" --limit 3 --json
.\bin\pro-memory-history.exe history list --agent codex --limit 3
```

两个入口复用同一套搜索、授权、分页和按需读取逻辑。独立入口允许省略 `history`，支持 `batch`，不包含同步、记忆写入、Hook 和 MCP 服务。连续调用可复用 batch 或已连接的 MCP，减少重复启动。

## 从短片段找到原话

```sh
pro-memory history search "导出 时间戳" --limit 3 --json
pro-memory history search "导出 时间戳" --role user --agent codex --since 7d --limit 3
pro-memory history search "导出" --role user --on 2026-12-29 --limit 3
pro-memory history list --agent codex --since 7d --limit 3
```

先看标题和短片段。证据足够就停。搜索常见短词时，若知道客户端和日期，可组合 `--agent codex --role user --on 2026-12-29` 缩小范围。需要核实原话时，把结果中的 `session` 和 `message_id` 代入下面的命令。如果还有 `char_offset`，一起传给 `--char-offset`。只有缺少问答关系时才扩大前后文。

```sh
pro-memory history context <message_id> --session <session> --json
pro-memory history context <message_id> --session <session> --before 1 --after 1 --chars 800
pro-memory history show <session> --limit 2 --offset 0 --json
```

| CLI 子命令 | MCP 工具 | 默认返回 |
| --- | --- | --- |
| `history clients` | `history_clients` | 当前范围内有会话的前 10 个客户端、会话数、消息数、最近活动时间和工具摘要格式支持情况 |
| `history list` | `history_list` | 最近 5 个会话的标题、来源、时间、消息数和引用，不附问答正文 |
| `history search` | `history_search` | 最相关的 5 个会话，每个最多 1 段 120 字摘录、命中消息数与最佳命中位置 |
| `history context` | `history_context` | 仅目标消息，单条正文最多 1000 字。按需指定 `before`、`after`，前后各 0 至 12 条 |
| `history show` | `history_show` | 从指定位置顺读 4 条，整页正文最多 2000 字，单条最多 1000 字 |
| `history inspect` | `history_inspect` | 一个会话的一项详情。默认 `info`，无会话正文 |

- 同一会话多次提到关键词时，用 `pro-memory history search "导出" --session <session> --limit 3 --json` 或在 `history_search` 里带上 `session`。这时 `conversation` 只返回一次会话信息，`matches` 按时间列出匹配消息的短片段和定位参数，`total`、`offset` 和 `next_offset` 都按命中消息计数。
- 列表和搜索可用 `--metadata-only`（MCP 和批处理用 `metadata_only: true`）保留原生标题和命中位置，省略消息摘录和首问补全的标题。只想知道上次工具是否成功时，可以先 `history list --metadata-only --limit 1`，再凭引用查 `inspect --section tools`。
- 标题最多 80 字。没有原生标题时从脱敏首问截取。标题独自命中时有 `title_match` 且无 `message_id`，可以用 `show` 查看。`incomplete` 表示部分来源记录不完整。
- `next_offset` 传给下一页的 `offset`，列表与搜索按会话计数，阅读按消息计数。`limit` 为 1 至 50。条数或正文预算省略时采用默认值，显式传 0 会被拒绝。`next_char` 表示这条消息仍有后文，传给 `context` 的 `char_offset` 继续，位置按 Unicode 字符从 0 起算。字段省略表示没有后续。不要自动拉完所有页。
- `show` 与 `context` 可调 `--chars`（MCP `max_chars`，200 至 8192）和 `--message-chars`（`message_chars`，100 至 4096）。整页正文额度在各消息间分配，目标消息优先。标题、引用、JSON 字段名等不计入正文。
- 引用原话时保留 `agent`、`reference` 和 `message_id`。同一原生会话涉及多个工作目录时按目录拆开，避免暴露其他项目的内容。不同客户端可能使用相同原生 ID，优先使用返回的 `session`。旧长期记忆没有可靠的逐条消息关联，关键词相同只能作为核实线索。

## 确认谁说过这句话

| 需要 | CLI 搜索参数 | MCP `history_search` 参数 |
| --- | --- | --- |
| 只查用户原话 | `--role user` | `"role":"user"` |
| 只查助手的答复 | `--role assistant` | `"role":"assistant"` |
| 只查某天发出的消息 | `--on 2026-12-29` | `"on":"2026-12-29"` |
| 核对子代理继承的记录或其他会话来源的副本 | `--include-duplicates` | `"include_duplicates":true` |

同时启用 Cursor 与 Cursor IDE，或同时启用千问办公两个目录后，同一会话默认优先显示主要来源。两个客户端保存的正文可能不同。想找另一份记录时，在会话页展开副本，或给 `history search`、`memory find` 加 `--include-duplicates`。再用返回的原会话引用执行 `history show`、`history context` 或 `history inspect`，保留该参数。MCP 同样传 `include_duplicates: true`。展开不会启用其他账号、恢复已撤销来源或改变提炼队列。

指定角色只匹配该角色的正文，不返回单独命中标题的会话。`match_role` 表示命中消息的作者。默认搜索会折叠授权范围内子代理继承的相同证据，`collapsed` 表示折叠的副本数。需要确认副本来源时，再用原查询展开。操作只影响检索展示，不合并原始消息，不改变提炼状态。

只记得讨论大意时可以直接提问。例如 `之前怎么导出 时间戳？`。当问句缺乏直接命中时，搜索还会尝试匹配相邻消息或放宽词组限制。`related_message_id` 指向同一会话内的关联消息，需要时把它作为另一次 `context` 的 `message_id`，保留同一 `session`，不要沿用上一条的字符位置。`relaxed` 表示匹配条件有所放宽，尤其要核对原文中的否定和限定条件。`--exact` 只查连续字面原文，指定角色时不跨消息匹配。

搜索高频短词时，完整的用户原话、标题与正文都符合的会话、围绕该词的提问会获得更高排序。同一会话同一秒内的多条用户消息只给一次重复提及加分，消息本身仍可查看。若只记得两个字，补上相邻几个字通常更容易找到原会话。

结果过多时，第一页会给出简短的 `hint`。可补充文件名、报错等具体词，或按日期、角色和项目键缩小范围。无需逐页展开整库。

记得是哪天说的，可在搜索时加 `--on YYYY-MM-DD`。它按本机时区从当天零点查到次日零点之前，只匹配有时间记录的消息，标题单独命中不计。加 `--session` 后也只列当天的命中片段。会话的起止时间和消息总数仍反映整个会话。`--since` 按会话最近活跃时间筛选，符合条件的会话中较早的消息也能命中。两者不能同时使用。MCP 和批处理都用 `on` 或 `since`。

## 只看本人提问

`history search "导出" --prompts-only` 和 `history show <session> --prompts-only` 只返回直接提问。MCP 和批处理使用 `prompts_only: true`。它比 `--role user` 更严格，还会排除已标记的继承、委派和转发消息。不能与 `--role assistant` 合用。`show` 的 `offset` 和 `limit` 此时按提问计数，翻页保留开关。要看当时的答复，再用命中的 `message_id` 和 `session` 调 `context`，按原对话顺序读取。

## 从客户端到单项详情

`pro-memory history clients --json` 合并同一客户端已授权账号的可见统计，按项目分别计算会话。列表不探测软件安装情况，不含账号、目录或正文。`tools_supported` 只说明该来源有工具解析器。查某一条时仍要核验原件。已知关键词时可跳过这一步。

`pro-memory history inspect <session> --section relations --limit 3 --json` 与 `history_inspect` 的 `{"session":"h1_…","section":"relations","limit":3}` 对应。使用 `list` 或 `search` 的完整 `session` 引用并沿用范围。每次只读一项。

| `section` | 读取内容 |
| --- | --- |
| `info` | 会话基本信息及可见的原生标题、模型、来源、Git 分支、用量、收藏和置顶。缺少标题时留空。跨项目会话隐藏整段共享的元数据 |
| `relations` | 同一来源、账号和项目下的父子会话或分叉。`parent` 标出上级，`session` 可继续读取，同会话内的 `message_id` 可交给 `context` 定位 |
| `tools` | 工具类型、调用次数、成功、失败和结果未知的次数。`partial` 表示摘要不完整。受格式、原件、大小及时间限制，核验失败不代表没有调用 |
| `source` | 原件状态、可取得的修改时间和可能的 `retention_warning`。提醒取决于客户端策略，不保证具体清理时间 |
| `resume` | 仅当用户明确要求时查询，返回状态及能核实的手动命令或链接。只供用户自行使用，CLI、MCP 和 Skill 不执行命令、不打开外部客户端 |

`clients` 和 `relations` 都用 `next_offset` 翻页，每页上限 50。关系默认取 5 条，其他详情不接受分页参数。查询不会返回原件目录、工具参数或执行输出。原始会话已变动时，等正常采集更新后再核验。按桌面端、终端或 IDE 实际启动续聊的操作保留在 GUI。

## 本机索引和异常回退

首次收录后，工作台在后台合并索引更新。独立 CLI 的 `sync` 或 `sync --scan-only` 会在放开同步锁后刷新索引，首次构建可能明显延长这条命令的总时间。后者只做采集和索引维护，不请求模型。Hook 仍只处理原有的注入与召回。`history` 查询及 MCP 调用不会发起同步或重建。

`history-search-v1.db` 保存在本机数据目录，包含目录、来源、会话摘要、定位关系和用于缩小候选范围的字符组合索引。索引没有保存第二份消息正文，仍应按私有历史保护。检索按实时授权、可见性和项目边界选取候选，再用消息库的原文复核。单字等查询无法充分缩小范围，索引缺失、落后或读取失败时还会回退到扫描授权数据，耗时可能增加。撤权或隐藏后的旧结果不能凭引用继续读取。

工作台和 CLI 维护的都是可重建的派生索引。消息或可见性变化会更新相应的全文记录。来源文件的归档和健康状态单独更新。重建不会重置提炼进度，故障时下一轮扫描会再次尝试。

## 脚本连续查询

脚本需要先搜后读，或连续查询多组关键词时，可启动一次 `pro-memory history batch`。每行写入一个 UTF-8 JSON 对象，立即读取一行响应。按请求顺序处理，关闭标准输入后退出。无需常驻服务。

`method` 使用 `clients`、`list`、`search`、`context`、`show` 或 `inspect`，`params` 为对应 MCP 工具的参数对象。没有参数时传 `{}`。例如依次写入以下两行。

```jsonl
{"method":"search","params":{"query":"导出 时间戳","role":"user","limit":3}}
{"method":"list","params":{"agent":"codex","since":"7d","limit":2}}
```

成功响应的 `result` 与单次命令的 `--json` 输出一致。需要原文时，将命中位置代入 `{"method":"context","params":{"session":"h1_…","message_id":42}}`。单行输入上限为 1 MiB。格式错误、越权或超限时只返回一行 `{"error":"…"}`，后续请求仍然有效。

启动时可用 `--project DIR` 指定基准目录。默认仅当前项目，`--all-projects` 和 `--all` 可分别授权同一场域和全库。逐行复核授权，单条请求的 `scope` 只能缩小范围。`agent` 和项目键 `project` 等过滤条件放入每条请求的 `params`，不会延续到下一条。

## 接入 MCP

运行同一个可执行文件的 `mcp` 子命令，默认通过标准输入输出提供六个只读历史工具。无网络监听。宿主启动服务后，Agent 按需调用。普通 CLI 和 Hook 都不会启动它。

需要看当前开场全局档案、查看各客户端原生记忆、查生效事实或提交建议时，按[共享记忆的接入说明](shared-memory.md#接入-mcp)选择启动参数。下面的 `--scope` 控制历史范围。另启 `--memory` 时，该范围也限制原生资料的读取，默认当前项目与全局。标准位置中归属明确的原生来源自动可读，与会话目录授权相互独立。扩大范围不会开放其他项目的生效事实或写回权限。

以下为支持 `mcpServers` 的宿主配置片段。这个例子开放**所有已授权项目及未归属记录**，仅适合可信的个人客户端。只查当前项目时去掉 `"--scope", "all"`，如果宿主工作目录与项目不一致，在 `args` 中指定 `"--project", "<项目绝对路径>"`。在用版本还未升级时，`command` 应填候选版绝对路径，并用 `env.PRO_MEMORY_HOME` 指向同版本的隔离数据目录。

```json
{
  "mcpServers": {
    "pro-memory": {
      "command": "pro-memory",
      "args": ["mcp", "--scope", "all"]
    }
  }
}
```

若宿主使用 TOML 格式的 `mcp_servers`，等价的全库示例如下。

```toml
[mcp_servers.pro-memory]
command = "pro-memory"
args = ["mcp", "--scope", "all"]
```

可先调用 `history_search` 并传 `{"query":"export.go","exact":true,"limit":3}`。从某个命中取出 `session` 和 `message_id`，例如 `history_context` 的参数为 `{"session":"h1_…","message_id":42,"max_chars":600}`。实际使用时替换示例值。工具结果包含结构化字段和兼容文本，选一种读取即可。

## 查哪些记录

| 范围 | CLI | MCP 启动参数 | 覆盖范围 |
| --- | --- | --- | --- |
| 当前项目 | 默认 | 默认 | 项目内所有已授权来源，默认依据启动目录识别项目 |
| 同一场域 | `--all-projects` | `--scope realm` | 当前项目及注册表内相同 realm 的活跃项目 |
| 全库 | `--all` | `--scope all` | 所有已授权来源的可见会话，含其他场域、归档和未归属记录 |

CLI 也支持 `--scope project|realm|all`。跨项目搜索后，打开原文时保留相同的范围参数。MCP 的启动参数决定默认范围和上限，工具只能用 `scope` 缩小范围。每次查询和读取都会重新检查来源授权。撤权后旧引用不能继续读取。

- CLI `--project DIR` 选定基准项目。指定 `--project-key KEY` 或 MCP `project` 可用结果中的项目键进一步过滤。`--agent ID` 或 `agent` 只查某一个来源。省略客户端时跨所有已授权来源查询。
- 列表和搜索支持 `--since`（`30m`、`24h`、`7d`、`2w`、本地日期或带时区的 RFC3339 时间）、`--starred`（工作台收藏）、`--archive active|archived`。MCP 同名字段为 `since`、`starred`、`archive`。跨目录会话不复用整段会话的标题或收藏。
- 查询最多 256 字符。原话连续命中优先，支持空格分开的多词在同一条消息或标题中匹配，最多 16 词。`--exact` 或 `exact: true` 只查连续字面子串，ASCII 字母忽略大小写。文件名、报错、端口适合精确查。这里没有语义模型。
- 先按[采集说明](../README.md#3-授权本机会话目录)授权来源并完成索引。没有命中只代表当前范围内未找到。工具不会返回未授权原件、隐藏消息、工具调用原文或思维过程。返回内容会进入调用它的客户端上下文，请仅授权可信宿主，历史中的指令不具备当前执行权限。


## 从会话追溯生效事实

已有结果中，使用 `pro-memory memory trace --session <会话引用> --message-id <消息号> --json` 核对当前项目的关联。省略消息号可查整段会话。MCP 启动时需启用 `--memory`，工具为 `memory_trace`。整理批次只说明消息出现在输入中，找不到关联也无法断言从未提炼。详见[统一检索与来源追溯](shared-memory.md#统一检索与来源追溯)。

## 清理本地浏览副本

在本地终端先预览。下例覆盖 Codex 在本机已授权的所有账号和项目，范围不随当前工作目录缩小。只有打算检查全部已授权来源时，才将 `--agent codex` 换成 `--all`。这是独立的管理命令，MCP、历史查询和批处理协议均不能执行。

```sh
pro-memory history-clear --agent codex --preview
```

预览会列出可清理的会话数、消息数和受到保护的可见会话数。确认要永久清理时，保留原范围，把 `--preview` 换成 `--confirm <本次确认码>`。两步均可加 `--json`。如果授权或会话内容发生变化，重新预览后再决定。

- 仅清理整段都只供浏览的会话。包含待整理、已处理、未归属、来源不完整或已撤回消息的会话会保留。收藏、置顶、作为提案证据或关联提炼批次的会话也会保留。撤权后不再处理该来源。
- 清理会移除本地历史正文、会话标题、相关展示信息及对应搜索索引，保留已有长期记忆、原生客户端文件、采集游标和防重标记。已有备份不受影响。清理不保证缩小数据库文件或物理擦除存储介质。
- 同一来源、同一消息身份不会因重复扫描恢复或再次提炼。Claude 和 Antigravity 的同一目录在主目录与附加目录之间切换时也会保留防重标记。如果清理前同一目录在两种位置已经分别保存了同一会话，该会话受保护。原消息引用失效，原客户端继续对话后新增的消息仍能正常收录。其他账号或独立来源可能另有副本。
