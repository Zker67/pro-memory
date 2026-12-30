# Project Structure

```text
pro-memory/
├── cmd/pro-memory/
│   ├── mcp.go                    # stdio 服务、历史工具与进程授权上限
│   ├── mcp_memory.go             # 可选记忆读取和建议工具
│   ├── memory_cmd.go             # memory 子命令与本机管理入口
│   ├── memory_output.go          # 按需阅读和审核结果展示
│   ├── sync_batch.go             # 读取双源、分组移交、检查下一轮积压
│   ├── sync_worker.go            # 单个项目批次的整理、确认与失败处理
│   ├── tidy_cmd.go               # tidy 子命令（--hygiene 零模型体检 / 预览 / --apply / --include-dismissed）
│   ├── edit_cmd.go               # edit（取代式编辑）与 restore（从遗忘恢复）子命令
│   └── main.go                   # CLI 子命令路由（setup/config/sync/add/forget/verify/edit/restore/search/show/repo/import-legacy/hook/hooks/status/doctor/tidy/history/memory/mcp）
├── cmd/pro-memory-history/       # 可独立构建的轻量历史 CLI
├── internal/
│   ├── shared/                   # 工作台、CLI 与 MCP 共用的记忆服务，绑定项目，统一检索、依据追溯与审批分开
│   ├── nativememory/             # 发现客户端来源、按需读取文件与已知库、受控编辑和备份原生文档
│   ├── localdb/                  # 会话与原生记忆共用的本地只读 SQLite 访问
│   ├── history/                  # 实时授权、查询范围、按需阅读和返回字数限制
│   ├── historycli/               # 完整和独立历史命令共用参数及展示
│   ├── historysource/            # GUI 与查询接口共用原件核验、工具摘要及续聊提示
│   ├── historymatch/             # 标题与单条消息的关键词匹配、排序和摘录
│   ├── config/config.go          # ~/.pro-memory/config.json 读写、默认值、参数校验、脱敏视图
│   ├── config/sources.go         # 会话来源、名称和目录提示，独立于 Hook 宿主
│   ├── config/native.go          # 迁移和目录授权边界
│   ├── config/source_grants.go   # 多账号授权、路径校验和稳定目录标识
│   ├── project/project.go        # 路径归一化、Git root 解析与稳定 project_key 计算
│   ├── redact/
│   │   ├── redact.go             # <pro-memory-context> 注入块剥离 + 常见密钥/token 脱敏（落盘用 [REDACTED]）
│   │   └── query.go              # 出站查询密钥剥离（替换为空格、不插占位词，含未闭合 PEM）
│   ├── store/
│   │   ├── fact_evidence.go      # 本机事实与消息关联，区分直接引文与整理批次
│   │   ├── history_clear.go      # 清理浏览副本，保护已处理、待整理和已引用的消息
│   │   ├── project_grants.go     # 同场域多项目授权的事务复核
│   │   ├── opening_profile.go    # 开场 Hook 与全局记忆预览共用的档案读取和列表去重
│   │   ├── shared.go             # 本机审核记录和事实版本
│   │   ├── shared_policy.go      # 来源授权、接收开关和事务内复核
│   │   ├── shared_review.go      # 建议防重、审批与事实变更的事务
│   │   ├── native.go             # 原生会话、进度、旧队列匹配和整理归属
│   │   ├── native_commit.go      # 原子提交消息、文件进度和可见性
│   │   ├── native_mirrors.go     # 多账号及跨客户端副本的提炼认领
│   │   ├── native_visibility.go  # 撤回与可见来源，独立于任务归属
│   │   ├── history_grants.go     # 客户端和单一授权目录的查询边界
│   │   ├── history.go            # 已授权会话的筛选、搜索与片段
│   │   ├── history_access.go     # 只读连接与授权所需的项目记录
│   │   ├── open_slot_windows.go  # Windows 并发开库调度，召回和历史查询分别计数
│   │   ├── history_agent.go      # 按项目分隔会话、快照校验与无索引回退
│   │   ├── history_agent_window.go # 同一快照内的可见消息和标题
│   │   ├── history_agent_inspect.go # 按授权和项目核实元数据及关系
│   │   ├── history_client_counts.go # 可见会话与消息计数
│   │   ├── history_catalog.go    # 按授权目录读取摘要和分页
│   │   ├── history_rank.go       # 原文核验、证据排序和会话内分页
│   │   ├── history_copies.go     # 核验父子会话中重复的证据再折叠
│   │   ├── history_related.go    # 仅在严格命中不足时补查相邻问答
│   │   ├── history_changes.go    # 消息与文件状态的增量变更记录
│   │   ├── history_index.go      # 可重建的本地会话摘要和全文索引
│   │   ├── history_terms.go      # 字符组合编码和候选查询
│   │   ├── history_transcript.go # 分页读取、命中与父消息定位
│   │   ├── prompt.go             # 会话去重、投递确认和写锁冲突恢复
│   │   ├── backup.go             # 升级前备份本地库与档案
│   │   ├── sync_jobs.go          # 持久化项目批次、来源进度与重试状态
│   │   ├── store.go              # SQLite WAL + FTS5 trigram 索引、facts/watermarks/queue/inject_state/synced_files、中英文混合检索、数据库迁移、召回归因（按会话记账）/删除墓碑/核实
│   │   ├── query.go              # 跨作用域分页查询（视图 / 项目 / realm / 分类 / 标记 / 字面子串 / 白名单排序）与导航计数
│   │   ├── edit.go               # 取代式编辑、恢复、批量复核 / 遗忘 / 恢复、ID 前缀解析与取代链
│   │   ├── dismissals.go         # 体检忽略（hygiene_dismissals，v8）
│   │   ├── exact_search.go       # search --exact 字面检索、LIKE 转义、居中摘录与分页
│   │   ├── dedup.go              # 近重复判定（token 集合 + Jaccard），召回折叠与体检共用
│   │   ├── projects.go           # 项目注册表、realm 归一化与跨项目边界判定
│   │   ├── markdown.go           # 双层硬上限 Markdown（global/profile.md & project notes.md）原子写入、滚动快照、确定性渲染与开场索引槽
│   │   ├── profile_remove.go     # 全局档案按条目增删与原位更正，预览和实际写入共用预算
│   │   ├── preference_evidence.go # 只返回跨项目沟通偏好是否重复，隔离场域和项目角色
│   │   └── reposync.go           # 跨机随行模式（.pro-memory/notes.md + facts.jsonl）、SHA-256 指纹增量同步
│   ├── collector/
│   │   ├── collector.go          # 统一 Message 模型、按会话折叠连续 assistant 与按项目分组
│   │   ├── filter.go             # 本地噪音预过滤（跳过 tool/寒暄、丢弃并剥离工具调用壳、剥离 IDE/宿主 XML 包裹块、折叠长代码块）
│   │   └── legacy.go             # 遗留 .ai_memory/ 扫描、空模板过滤与只读提炼
│   ├── native/                   # 原生会话文件解析与增量扫描
│   │   ├── scan_source.go        # 文件通知和单个来源的补扫
│   │   ├── scan_read.go          # 文件快照、分段续读和提交
│   │   ├── primary_upgrade.go    # 旧版消息筛选规则的按来源迁移
│   │   └── tool_summary.go       # 用户主动请求的工具计数
│   │   ├── scan.go               # 授权、补扫调度与消息归属
│   │   ├── scan_source.go        # 按来源发现文件和登记检查结果
│   │   ├── scan_read.go          # 文件版本、游标、分段读取与提交
│   │   └── extension_*.go        # 扩展客户端的数据库、日志、导出与工作区格式
│   ├── nativewatch/               # 桌面工作台会话目录监听与补扫调度
│   ├── llm/
│   │   ├── client.go             # 零外部 SDK 多厂商客户端（OpenAI-compatible / Anthropic / Gemini / Ollama），参数不兼容单次降级与截断识别
│   │   ├── compat.go             # 网关兼容正则与错误分类（配额 / 上下文超长 / 输出截断）
│   │   ├── json_extract.go       # <think> 剥离 + 字符串状态机括号配平 JSON 提取
│   │   ├── scope_guard.go        # 后台核对用户证据、作用域、临时安排和跨范围纠错
│   │   ├── permissions.go        # 识别一次性授权、附带限制和期限，保护已有审批规则
│   │   ├── transcript_budget.go  # 超长批次按对话顺序分配单轮提炼预算
│   │   └── consolidator.go       # 后台提炼、相关旧事实召回、召回归因、纠错与写入
│   ├── recall/
│   │   ├── jev.go                # 本地和 Jev 召回、候选复核与回退
│   │   ├── batch.go              # 本轮路由与候选粗排共用请求
│   │   ├── identifier.go         # 唯一技术标识符的本地查询
│   │   ├── dedup.go              # 按来源与关键约束过滤重复候选
│   │   ├── router.go             # 跨项目路由与写归属复核（受 realm 边界约束）
│   │   └── outbound.go           # 发往决策模型前的出站脱敏入口
│   ├── tidy/                     # 记忆治理：零模型体检（hygiene.go）与模型合并/退役提案（tidy.go），见目录内 README.md
│   ├── syncer/
│   │   ├── wait.go               # 脱离式空闲防抖等待循环（idle_grace_seconds / max_wait_seconds / cooldown）
│   │   ├── lock.go               # ~/.pro-memory/sync.lock 原子防重入文件锁（Touch 续期、PID 存活校验回收孤儿锁、waiting/running 状态与前台让锁）
│   │   ├── pid_windows.go        # Windows 进程存活探测（OpenProcess + GetExitCodeProcess）
│   │   ├── pid_unix.go           # macOS / Linux 进程存活探测（kill 0）
│   │   ├── spawn_windows.go      # Windows 无黑框脱离终端后台派生（CREATE_NO_WINDOW | DETACHED_PROCESS）
│   │   └── spawn_unix.go         # macOS / Linux 脱离会话后台派生（Setsid）
│   ├── hook/
│   │   ├── runtime.go            # Hook 事件处理、超时与召回计时
│   │   ├── injection_dedup.go    # 挂载内容与召回条目的比较
│   │   ├── hub.go                # role=hub 轻静态头与提问时子项目按需挂载（会话去重、realm 硬边界、有界预算）
│   │   └── installer.go          # 多宿主 Hook 安装与卸载（自动备份）
│   ├── ops/                      # CLI 与 pkg/app 共用的操作（新增/编辑/遗忘/恢复/复核及其批量版、精确检索、项目编辑/扫描/画像/随行），见目录内 README.md
│   └── doctor/                   # 脱敏健康检查、宿主覆盖与采纳估计
├── pkg/app/                      # 给 gui/ 用的引擎门面（笔记冲突检测与快照、事实、体检整理、项目、会话、全局与原生记忆、来源、设置与 Hook 预览），见目录内 README.md
├── gui/                          # 独立 Go 子模块：MyGo 原生 ui 桌面工作台（零 WebView / Node），见目录内 README.md
│   ├── main.go                   # 单实例、建窗口
│   ├── shell/                    # 标题栏、侧栏、命令面板、快捷键
│   ├── model/                    # 全局状态、磁盘指纹轮询、界面偏好
│   ├── views/                    # 记忆、会话、体检与整理、项目，以及设置和使用说明
│   ├── kit/ theme/ icons/        # 共用控件、纸墨双主题、Lucide 图标
│   └── uitest/                   # 页面测试夹具（临时数据目录）
├── scripts/check_recall.py       # 分档离线验证实际 CLI 的动态召回、去重与回执
├── scripts/codex_cache_report.py # 只读统计 Codex Desktop 主会话注入与缓存用量
├── skills/pro-memory/
│   ├── SKILL.md                  # 显式操作长期记忆，按需展开历史与共享记忆说明
│   ├── references/history.md     # 历史查询场景、CLI 与 MCP 示例及权限边界
│   └── references/shared-memory.md # 全局档案、原生记忆和纠错入口
└── install/
    ├── install.ps1               # Windows 编译安装脚本
    └── install.sh                # macOS / Linux 编译安装脚本
```
