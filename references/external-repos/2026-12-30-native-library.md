# 原生记忆的来源、读写范围与验收

[返回参考索引](README.md) · [使用方法](../../docs/shared-memory.md) · [本机结果](../../plans/2026-12-29-cross-client-memory/23-native-library.md)

2026-12-30 按[会话来源注册表](../../internal/config/sources.go)逐项核查了 33 个入口。同一客户端可能有多个入口。下表把可发现的本地记忆、只能读到的规则、没有可靠本地格式的产品分开。公开实现以本次核对的版本为准，闭源产品使用官方说明并标注不确定性。

## 参考项目和应用方式

再次比对 Git 远端默认分支与本地归档，提交一致。[Wake a728a58 的适配器](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L885-L1108)区分客户端、用户目录和项目目录，[工具层](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/mcp/tools.rs#L730-L777)保留会话与记忆的查询入口。[记忆坞 b7be0a0 的检索](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/work_search.go#L10-L121)把记忆、知识和对话分组，[审核](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/relay_write.go#L213-L285)区分建议与正式记录。两者的逐项代码入口见[上轮检索对照](2026-12-30-unified-search.md)。

pro-memory 独立做[来源识别](../../internal/nativememory/discovery_paths.go)、[按项目授权](../../internal/shared/discovery.go)和[分组检索](../../internal/shared/find.go)。发现只看元数据，读取、写回和采纳是三个独立操作。读原文时再检查权限，返回脱敏片段和回读位置。跨项目命中保留项目标记。Hook 和历史整理不读取原生库，授权、查询和改原件均不自动新增可注入事实。

## 逐端对照

每行的上游依据按组链接，含提交、具体源码行或官方说明。[A 组](2026-12-30-harness-a.md)包括 Codex 和 Claude Code，[B 组](2026-12-30-harness-b.md)包括 Hermes、OpenClaw 和 Grok，[C 组](2026-12-30-harness-c.md)包括 Alma、CodeBuddy 和千问办公。未找到公开源码时无法证实软件内部实现。表中写回限已存在且通过[编辑校验](../../internal/nativememory/edit.go)的文件。只读来源仍可在本机核实后手写结论，保存到 pro-memory。

| 来源 ID | 依据 | 可识别内容及边界 | 原件写回 |
| --- | --- | --- | --- |
| `codex` | A | 两代 Markdown、线程记忆库、会话摘要和补充笔记。数据库只开放全局授权，匹配时合并同 ID 同内容的迁移副本 | 仅已有的 ad hoc 笔记。修改旧文件不保证宿主重新消化 |
| `claude` | A | 按账户、项目和子代理区分自动记忆。个人与项目指令单列 | 记忆目录的 Markdown，保留头部 |
| `gemini` | A | 项目 memory 下的索引、旧格式及主题。个人和仓库 GEMINI.md 按指令显示 | 仅标准项目目录内的主题 Markdown |
| `cursor` | A | 项目和个人规则、旧版 .cursorrules | 只读指令 |
| `cursor_ide` | A | IDE 规则，未验证当前版本有可读的独立长期记忆库 | 只读指令 |
| `factory` | A | 个人与项目 AGENTS.md、兼容的 CLAUDE.md | 只读指令 |
| `antigravity` | A | 识别三个客户端的知识条目 artifacts 中的 Markdown，路径有第三方证据，未实机证实。个人和项目规则另列 | 只读 |
| `hermes` | B | 默认账号、Windows 本地目录及独立档案的 MEMORY.md、USER.md | 两文件，按原生分隔符、默认容量和单条记录校验 |
| `opencode` | B | home_memory 插件的个人与项目记忆，按项目逐目录授权 | 仅 files/memory 及其项目内的普通 Markdown |
| `kilo` | B | 项目、环境和纠正记录，旧版 memory-bank 视为规则 | 只读 |
| `kilocode` | B | 与 Kilo 共享的项目文件及旧规则，合并查询同一物理文件只展示一次 | 只读 |
| `copilot` | A | 个人与项目指令。GitHub 托管记忆未接入 | 只读指令 |
| `openclaw` | B | 多个工作区的长期记忆、用户偏好和每日文件，指令另列 | 受支持工作区和记忆目录的 Markdown |
| `pi` | B | 个人与项目指令，未确认独立长期库 | 只读指令 |
| `omp` | B | 项目 MEMORY.md、learned.md、摘要、原料和决策文件。不打开含凭据的通用数据库 | 只读 |
| `kimi` | B | AGENTS.md、SYSTEM.md 等 | 只读指令 |
| `deepseek_harness` | B | 客户端指令，外部记忆插件未接入 | 只读指令 |
| `workbuddy` | C | 兼容规则和项目指令。桌面自动记忆位置未证实 | 只读指令 |
| `codebuddy` | C | 新旧 CLI 项目、个人目录和 IDE Public/.memories 文件。未扩展到不明内部索引 | 仅已识别记忆 Markdown，排除规则和 mdc |
| `kiro` | A | 账号和个人 memories 下可选 Markdown 作为文档，steering 单列。未证实私有记录格式 | 只读文档、指令 |
| `alma` | C | 默认助手、Bot 文件、每日记忆、偏好。人物只允许单文件。数据库仅限全局的默认本地用户，排除隐身、已删除、已归档、过期和其他 Bot | 仅标准位置的个人或 Bot MEMORY.md |
| `finch` | B | 根据用户配置的 Finch Home 识别个人资料和日记。空间只允许项目逐文件选择，不猜个人 Home | 只读 |
| `qoder` | A | 区分个人、项目自动记忆和项目规则 | 记忆目录的 Markdown |
| `qwen_work` | C | awareness/main 的用户偏好、长期记忆和日记 | 只读 |
| `qwen_legacy` | C | 旧 QoderWork 的 awareness/main。国区旧版默认位置未证实 | 只读 |
| `grok` | B | 旧版个人和项目记忆，新版索引。新版主题逐文件核验，详见下文 | 仅旧版 MEMORY.md |
| `grok_bot` | C | 服务端记忆，没有可靠本地入口 | 无 |
| `zcode` | A | 项目终端记忆的索引与主题，按项目选择 | 只读 |
| `mimo` | C | 个人及项目的索引和分片。客户端的记忆总开关可能禁止写入 | 只读 |
| `devin` | C | 可确认个人与项目指令，云端知识未接入 | 只读指令 |
| `trae_cn` | C | 用户画像与项目记忆文件分开授权 | 指定的 user_profile.md 和 project_memory.md |
| `craft` | C | 工作区下每个项目的 MEMORY.md | 只读 |
| `doubao` | C | 未找到可核实的本地长期记忆格式 | 无 |

## 查询、纠错与恢复的验证边界

- [Codex 与 Alma 读取器](../../internal/nativememory/database.go)通过只读访问检查明确的表和字段。[Alma 专用查询](../../internal/nativememory/database_alma.go)检查记录本身及链接会话可见性。列表不加载全部正文，数据库占位标题和展示用分节标题不能单独构成搜索证据。
- Grok v2 按[普通整理](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-memory/src/v2_consolidation.rs#L993-L1007)和[批量整理](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-memory/src/batch_dream_commit.rs#L378-L388)的落盘依据[复核最新提交](../../internal/nativememory/grok_v2_visibility.go)。仅接受对应作用域内可核实的 v4 状态库和正式主题，排除删除、隐藏、隔离、待处理或无法确认的内容。发现阶段不枚举其私有标题。未接入观察箱和无可核验提交的手写主题。
- 用户在本机按来源开写后，才能对已有文件追加、唯一原文替换或整份恢复。MCP 另需启动开关。确认凭证绑定原文版本、请求内容和写授权，五分钟内一次有效。撤权后重新授权不恢复旧凭证。宿主数据库、生成摘要、规则与任意选取的普通文档均不可写。
- [写入前复核](../../internal/nativememory/edit_commit.go)涵盖备份、权限、原件身份与版本。最终替换与本软件撤权串行。其他应用若不遵守文件锁，仍可能在最后校验和替换之间改写原件。备份保存在本机私有目录，列表只展示最近十份，不自动删除既有备份。
- [本机采纳](../../internal/shared/adopt.go)只保存主动填写的简短结论和依据引用，复用生效事实与档案刷新。MCP 建议沿用审核队列。跨项目只读不会改变事实、审核和写回权限。
