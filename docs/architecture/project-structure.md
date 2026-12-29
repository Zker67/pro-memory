# Project Structure

```text
pro-memory/
├── cmd/pro-memory/
│   ├── sync_batch.go             # 读取双源、分组移交、检查下一轮积压
│   ├── sync_worker.go            # 单个项目批次的整理、确认与失败处理
│   ├── tidy_cmd.go               # tidy 子命令（--hygiene 零模型体检 / 预览 / --apply / --include-dismissed）
│   ├── edit_cmd.go               # edit（取代式编辑）与 restore（从遗忘恢复）子命令
│   └── main.go                   # CLI 子命令路由（setup/config/sync/add/forget/verify/edit/restore/search/show/repo/import-legacy/hook/hooks/status/doctor/tidy）
├── internal/
│   ├── config/config.go          # ~/.pro-memory/config.json 读写、默认值、参数校验、脱敏视图
│   ├── project/project.go        # 路径归一化、Git root 解析与稳定 project_key 计算
│   ├── redact/
│   │   ├── redact.go             # <pro-memory-context> 注入块剥离 + 常见密钥/token 脱敏（落盘用 [REDACTED]）
│   │   └── query.go              # 出站查询密钥剥离（替换为空格、不插占位词，含未闭合 PEM）
│   ├── store/
│   │   ├── sync_jobs.go          # 持久化项目批次、来源进度与重试状态
│   │   ├── store.go              # SQLite WAL + FTS5 trigram 索引、facts/watermarks/queue/inject_state/synced_files、中英文混合检索、v6/v7/v8 迁移、召回归因（按会话记账）/删除墓碑/核实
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
│   │   ├── filter.go             # 本地噪音预过滤（跳过 tool/寒暄、丢弃并剥离 Wake 工具调用壳、剥离 IDE/宿主 XML 包裹块、折叠长代码块）
│   │   ├── wake.go               # Wake SQLite 严格只读增量适配器（水位线、静默期窗口、子代理/侧链跳过与陈年重索引防护）
│   │   ├── hookqueue.go          # 无 Wake 环境下的 Hook 队列适配器（支持静默期过滤）
│   │   └── legacy.go             # 遗留 .ai_memory/ 扫描、空模板过滤与只读提炼
│   ├── llm/
│   │   ├── client.go             # 零外部 SDK 多厂商客户端（OpenAI-compatible / Anthropic / Gemini / Ollama），参数不兼容单次降级与截断识别
│   │   ├── compat.go             # 网关兼容正则与错误分类（配额 / 上下文超长 / 输出截断）
│   │   ├── json_extract.go       # <think> 剥离 + 字符串状态机括号配平 JSON 提取
│   │   ├── scope_guard.go        # 后台核对用户证据、作用域、临时安排和跨范围纠错
│   │   ├── permissions.go        # 识别一次性授权、附带限制和期限，保护已有审批规则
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
│   │   ├── activity.go           # ~/.pro-memory/activity.ts 轻量活跃时间戳（零 SQLite 锁竞争）
│   │   ├── wait.go               # 脱离式空闲防抖等待循环（idle_grace_seconds / max_wait_seconds / cooldown）
│   │   ├── lock.go               # ~/.pro-memory/sync.lock 原子防重入文件锁（Touch 续期、PID 存活校验回收孤儿锁、waiting/running 状态与前台让锁）
│   │   ├── pid_windows.go        # Windows 进程存活探测（OpenProcess + GetExitCodeProcess）
│   │   ├── pid_unix.go           # macOS / Linux 进程存活探测（kill 0）
│   │   ├── spawn_windows.go      # Windows 无黑框脱离终端后台派生（CREATE_NO_WINDOW | DETACHED_PROCESS）
│   │   └── spawn_unix.go         # macOS / Linux 脱离会话后台派生（Setsid）
│   ├── hook/
│   │   ├── runtime.go            # Hook 事件处理、超时、召回计时与开场补扫
│   │   ├── injection_dedup.go    # 静态笔记列表去重及挂载内容比较
│   │   ├── hub.go                # role=hub 轻静态头与提问时子项目按需挂载（会话去重、realm 硬边界、有界预算）
│   │   └── installer.go          # 多宿主 Hook 安装与卸载（自动备份）
│   ├── ops/                      # CLI 与 pkg/app 共用的操作（新增/编辑/遗忘/恢复/复核及其批量版、精确检索、项目编辑/扫描/画像/随行），见目录内 README.md
│   └── doctor/                   # 脱敏健康检查、宿主覆盖与采纳估计
├── pkg/app/                      # 给 gui/ 用的引擎门面（笔记冲突检测与快照、事实、体检整理、项目、设置与 Hook 预览），见目录内 README.md
├── gui/                          # 独立 Go 子模块：MyGo 原生 ui 桌面工作台（零 WebView / Node），见目录内 README.md
│   ├── main.go                   # 单实例、建窗口
│   ├── shell/                    # 标题栏、侧栏、命令面板、快捷键
│   ├── model/                    # 全局状态、磁盘指纹轮询、界面偏好
│   ├── views/                    # 记忆 / 体检与整理 / 项目 三个页面 + 设置、使用说明弹窗
│   ├── kit/ theme/ icons/        # 共用控件、纸墨双主题、Lucide 图标
│   └── uitest/                   # 页面测试夹具（临时数据目录）
├── scripts/codex_cache_report.py # 只读统计 Codex Desktop 主会话注入与缓存用量
├── skills/pro-memory/SKILL.md    # 随仓分发的显式交互 Skill
└── install/
    ├── install.ps1               # Windows 编译安装脚本
    └── install.sh                # macOS / Linux 编译安装脚本
```
