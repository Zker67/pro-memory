# Wake v0.10.4 到 v0.11.8 的参考差异

> 以下保留实施前的差异记录。当前适配范围和验证结果见[第一阶段新版适配与质量验收](../../../plans/2026-12-29-cross-client-memory/18-upstream-coverage.md)。

[返回 Wake 对照](README.md) · [旧版本逐来源验收](../../../plans/2026-12-29-cross-client-memory/12-client-coverage.md) · [历史接口](../../../docs/history.md)

2026-12-29 核对 pro-memory 工作区和上游源码。优先检查新版 OpenCode 的助手回复、Claude 项目会话中谁说了什么，以及 Droid 分支是否重复。另有三个缺少入口的来源。源码能确认读取规则有差异，尚不能据此计算本机丢失了多少条消息、产生了多少次重复提炼。

## 上次参考少看了哪些版本

- 原依据为 [v0.10.4](https://github.com/iAmCorey/Wake/tree/9b618299401a4f4abb1281166284df633e1d5653)，当前正式版为 [v0.11.8](https://github.com/iAmCorey/Wake/tree/faaaeee05df9ad38605d4cd4d15205e93fb4d427)。[两版差异](https://github.com/iAmCorey/Wake/compare/v0.10.4...v0.11.8)共 67 次提交、266 个变更文件。其中 `crates/wake-core/src/` 下 50 个，含 29 个适配器目录文件，`crates/wake-core/tests/` 下 25 个，`crates/wake/src/` 下 26 个。
- [默认分支较正式版](https://github.com/iAmCorey/Wake/compare/faaaeee05df9ad38605d4cd4d15205e93fb4d427...a728a5841b181d6869ebcbf44b7525bada86e594)多一次官网构建提交。下文统一用正式版链接。
- 逐版统计[更新日志](https://github.com/iAmCorey/Wake/blob/v0.11.8/CHANGELOG.md)一级条目。10 次发布共 41 条，含年报、分享、统计及样式，不能按条目数推断缺失功能数。下表重点按使用影响归并。

| 版本 | 新增 | 更新 | 修复 | 对照重点 |
| --- | ---: | ---: | ---: | --- |
| 0.10.5 | 3 | 1 | 1 | Alma、Alma 与 Codex 镜像、Droid、启动端标识、Linux 数据库副本权限 |
| 0.11.0 | 5 | 4 | 0 | 工作台布局、组合筛选、只看提问、工具摘要、原客户端续聊、空白页和年报 |
| 0.11.1 | 1 | 0 | 1 | 分享年报、弹窗与提示层级 |
| 0.11.2 | 5 | 1 | 1 | Kiro 3 和 IDE 及子代理、续聊入口、独立生成年报和提示图标 |
| 0.11.3 | 1 | 0 | 2 | Finch、Antigravity 长文、续聊按钮悬停 |
| 0.11.4 | 1 | 0 | 0 | Claude Code 本地会话过期提醒 |
| 0.11.5 | 0 | 0 | 1 | OpenCode 助手回复分表 |
| 0.11.6 | 0 | 1 | 2 | Codex 提问判定、Claude 多行回复计数、缓存用量 |
| 0.11.7 | 1 | 6 | 1 | 按日期和模型归属用量、归档及删除后的统计、长 Codex 会话 |
| 0.11.8 | 0 | 0 | 2 | Claude 项目标题、真人触发消息和协调器转发 |
| **合计** | **17** | **13** | **11** | |

## 客户端和适配器分别计数

[旧注册表](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/adapters/mod.rs#L402-L437)有 26 款客户端、29 个适配器。[新注册表](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/mod.rs#L410-L445)有 33 个适配器，[客户端标识](https://github.com/iAmCorey/Wake/blob/v0.11.8/docs/cli.md#L435-L437)共 29 个。Cursor、Kilo、千问办公和 Kiro 各有两个适配器。新增的四个入口中，Droid 已在 pro-memory 单独实现，Kiro 3 与 IDE 共用一种新格式。

以下保留改造前的统计，[后续实现和验证情况](../../../plans/2026-12-29-cross-client-memory/19-source-and-workbench-parity.md)单列。

[当时 pro-memory 的 31 个来源](../../../internal/config/sources.go#L12-L45)中，原有 29 个对应旧注册表，另有 Factory Droid 和仅接收交接文件的 Trae CN。按名称合并后，可对应 Wake 的 **27 / 29 款客户端**。按读取入口可对应 **30 / 33 个适配器**。这两个数字只核对映射，实际读取范围还取决于授权、文件格式和消息过滤。

| 新入口 | 当前情况 | 需要对照的行为 |
| --- | --- | --- |
| [Alma](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/alma.rs#L1-L35) | 缺少 | `chat_threads.db` 只读必要表，跳过隐身线程，按 `activePath` 选取编辑和重生成后的有效版本，区分后台任务。按上游注释，Windows 默认目录仍需真机核实。库内还含敏感配置，不应整库复制。 |
| [Finch](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/finch.rs#L12-L30) | 缺少 | `~/.finch/pi/sessions` 的一行可含单个事件或数组，只取已提交条目。由当前分支末端沿父 ID 回溯，排除被改写的旧回答、流式帧和重复的分叉前缀。 |
| [Kiro 3 / IDE](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/kiro_v3.rs#L11-L25) | [已有 Kiro 旧版入口](../../../pkg/app/source_locations.go#L108)，缺新版 | `sessions/cli` 与 `sessions/<工作区>/<会话>/` 结构不同。新版要关联 `session.json`、`messages.jsonl` 和 `sub-executions`，用父会话派发事件恢复子任务归属，区分公开回答、思考和压缩摘要。同 ID 迁移副本只计一次。 |
| [Factory Droid](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/droid.rs#L15-L38) | [已有普通问答](../../../internal/native/extra.go#L287-L320)，分支处理不完整 | 读取 `callingSessionId`、`callingToolUseId`、Mission worker、`parent` 和 `forkedAtMessageId`，关联子代理、分叉与 `/btw` 旁问。排除仅给模型的上下文。上游部分回复和工具格式也只有合成样例。 |

## P0 · 优先排查已有来源的正文和归属

1. **OpenCode 可能只看到提问。** [新版读法](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/opencode.rs#L532-L565)按会话和消息 ID 关联 `session_part`，按 `ordinal` 还原块。新版 `session_message.data.content` 可能为空。[当前实现](../../../internal/native/extension_db_opencode.go#L68-L110)能读内联内容及老式 `message/part`，未关联新版 `session_part`。应分别验证旧表、内联、分表、仅块变化、两种格式共存和读取中断，避免半条回答被当成完整内容。
   **本机核查。** 2026-12-29 按隔离验收配置中已授权的 OpenCode 根目录，只读查询唯一匹配的数据库和现有 WAL。未发现 `session_part` 表。`session_message` 的 2 行都不属于用户或助手。旧式 `message + part` 按会话 ID、消息 ID 归并非空文本块，得到 93 场含文本的会话、801 条助手消息、354 条用户消息。这是原库计数，未应用采集起始时间、脱敏或正文过滤。本机此库不受上述分表问题影响。该结果不能证明其他版本与所有会话均无漏采。

2. **Claude 项目转发可能被归给用户。** 上游[识别完整项目包装](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/parse_utils.rs#L1854-L1905)，只提取由真人触发的正文，协调器转发不计为本人提问。[桌面占位标题](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/claude_desktop.rs#L15-L20)回退到有效标题或首问。[当前过滤器](../../../internal/native/parse_primary.go#L261-L300)和[元数据读取](../../../internal/native/parse_primary_metadata.go#L66-L87)已处理部分注入与标题，未见上述项目包装专门分支。需要同时验证附件前缀、多条转发、只有机器事件及用户粘贴不完整标签的情形。
3. **同一内容可能经多个来源进入提炼。** Droid 的分叉前缀需在有可靠父链且原件仍有授权时折叠，父会话缺失时保留唯一副本。接入 Alma 时还要核对[跨客户端镜像归属](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/scanner.rs#L761)。Alma 派发给 Codex 的任务在两端都可能落盘。[当前同源归并](../../../internal/store/native_slots.go)不能直接证明已覆盖这种关系。验收要检查首次导入、重复补扫、父源撤权后仍授权副本可见，并核对实际新增提炼任务数。不能只凭文本相同合并独立提问。

## P1 · 补入口、消息筛选和桌面操作

- **采集与筛选。** 补上表三个缺失入口，沿用文件监听、增量补扫和原提炼流程。Codex 要用[上游的注入判定](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/parse_utils.rs#L1944-L1990)复核命令回显、客户端标记及含有真正用户正文的混合记录。上游更新日志中有些修改仅影响提问计数，不直接证明本地历史遗漏。[Antigravity 长文](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/antigravity.rs)已有[对应恢复逻辑](../../../internal/native/extra_antigravity.go#L298)，需要区分可见问答和工具输出。历史检索仍只提供授权范围内的脱敏问答。
- **会话阅读。** [现有侧栏](../../../gui/views/history/sidebar.go)、[会话列表](../../../gui/views/history/list.go)和[阅读器](../../../gui/views/history/reader.go)已有图标、项目与客户端筛选、收藏置顶、命中定位、按需读和复制。新版可以对照[可移除筛选标签](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake/src/workbench/filter_bar.rs)、[只看我的提问](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake/src/workbench/prompts.rs)和[工具执行摘要](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake/src/workbench/tools.rs)。终端和 MCP 已可按角色搜索，桌面端仍缺在整场会话内只看本人提问的等价操作。工具摘要涉及路径、命令和错误信息，需要单独界定授权及脱敏范围。
- **来源状态。** [按启动端续聊](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake/src/workbench/open_in.rs)区分桌面、终端和 IDE。[过期提醒](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/retention.rs#L1-L24)按转录修改时间、清理配置和桌面豁免估算未来七天可能清理的范围。仅授权转录目录时不能顺带读取上级配置。外部启动和改写客户端设置均超出本次对照范围。

## CLI、MCP 和原生记忆

[新版 CLI](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/bin/wake_cli.rs#L35-L105)与旧版一样，在解析命令后按需打开只读索引，普通查询和 [MCP 共用工具处理](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/mcp/tools.rs#L104-L110)。`wrapped` 新增年度统计路径，可以在没有持久索引时单独统计。未发现普通搜索改用常驻 GUI 转发或临时重建索引的依据。旧版 [CLI 对照数据](../../../plans/2026-12-29-cross-client-memory/16-history-followup.md)仍标记为 0.10.4。新版启动延迟和高并发召回见[同机验收](../../../plans/2026-12-29-cross-client-memory/17-startup-and-contention.md)。

Wake 的[原生记忆与指令文件](https://github.com/iAmCorey/Wake/blob/v0.11.8/docs/cli.md#L106-L115)在[旧版](https://github.com/iAmCorey/Wake/blob/v0.10.4/docs/cli.md)已有只读入口，包括 Claude Code、Codex、ZCode 的记忆文件以及项目指令。新增会话来源不能推导出同等的记忆读写能力。pro-memory 的 [4 个历史查询工具](../../../docs/history.md)按需读取标题、片段和选定消息。跨客户端原生记忆授权与[共享记忆方案](../../../plans/2026-12-29-cross-client-memory/03-shared-memory.md)另行核对。

## P2 · 与本阶段目标关系较小

[年度回顾](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake/src/workbench/year_review.rs)、[首页用量](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake/src/workbench/home.rs)、社交分享、按日期和模型归属用量、删除后保留汇总数字等功能可独立评估。统计需要自行定义撤权后的保留政策。这里没有为这些功能增加产品依赖、读取范围或额外提炼。
