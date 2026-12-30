# 上游源码复用清单 [partial]

[返回总览](./00-overview.md)

所有路径均相对于对应上游仓库根目录。下表保留选型时的判断。第一阶段已按源文件格式和边界条件独立实现 Go 解析、增量读取和测试，未引入上游程序。详见[实施与验证](./09-implementation-report.md)。[会话工作台和新增来源](./11-finish.md)已参考 Wake 的客户端适配器、列表与命中导航，结合 MemoDock 的本地会话清单和数据库读取边界实现。上游的提炼器、模型流程、外部数据库及运行时均不引入。

## Wake

[iAmCorey/Wake](https://github.com/iAmCorey/Wake/tree/9b618299401a4f4abb1281166284df633e1d5653) · `v0.10.4` · `9b618299401a4f4abb1281166284df633e1d5653` · [MIT](https://github.com/iAmCorey/Wake/blob/v0.10.4/LICENSE)

| 上游文件 | 参考点 | 本项目处理 |
|---|---|---|
| `crates/wake-core/src/adapters/mod.rs` | `memory_sources`、`list_memories`、`memory_docs_with_tree` | 在 Go 采集层分开处理来源发现、会话和记忆文档。按客户端实际能力注册 |
| `crates/wake-core/src/adapters/codex.rs` | `parse_rollout`、`read_thread_memories`、`memory_sources` | 移植 Markdown 和线程库来源识别，区分用户规则。会话解析与下表 Go 实现交叉验证，只维护一套解析器 |
| `crates/wake-core/src/adapters/claude.rs` | `parse_claude_jsonl`、`list_memories` | 移植项目自动记忆归属与自定义目录边界，用分支样例校验会话解析 |
| `crates/wake-core/src/adapters/sqlite_ro.rs` | `open_sqlite_ro` | 参考只读打开及可读性探测。首版遇锁退避，避免复制完整私有库 |
| `crates/wake-core/src/watcher.rs` | `SessionWatcher`、`resolve_watch_agent`、800 ms 事件合并窗口 | 参考监听根目录归属、事件合并与注销。窗口时长先做对照，独立于模型整理冷却。仅文件监听和补扫共用原生读取进度 |
| `crates/wake-core/src/scanner.rs` | `ScanEvents::on_rescan_needed`、`scan_files`、`sync_memories` | 参考通知丢失后的增量补扫与按来源隔离失败的逻辑。失败保留旧记录并标记，主动撤权立即隐藏 |
| `crates/wake-core/src/db.rs` | `CJK_DDL`、`messages_cjk` | 参考中文短词补充索引。先测已有 FTS5 与精确搜索，按收益决定是否移植 |
| `crates/wake/src/workbench.rs` | `render_session_list`、`perform_search`、`open_palette_hit`、`load_visible_transcript` | 第二阶段参考列表筛选、搜索命中跳转与会话详情的衔接。用本机已收录消息展示，复测归档筛选和来源不可用提示 |
| `crates/wake/src/workbench/memory.rs` | `select_memory` | 参考原生记忆选中与详情展示，区分客户端原件和共享事实。沿用自有工作台，不引入 GPUI |

## MemoDock

[Evvvvvvvan/MemoDock](https://github.com/Evvvvvvvan/MemoDock/tree/f2d3284c26e9386354abf40a47ef573d6eee62a5) · `v0.0.29` · `f2d3284c26e9386354abf40a47ef573d6eee62a5` · [Apache-2.0](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.29/LICENSE) · [NOTICE](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.29/NOTICE)

| 上游文件 | 优先复用点 | 需要适配 |
|---|---|---|
| `packages/desktop/viva/backend/collect_codex.go` | 提取 `codexGroups`、`codexEvents` 和事件字段选择 | 隔离分卷与扫描逻辑。压缩读取另核解码器许可和资源上限，不引入上游 Store |
| `packages/desktop/viva/backend/collect_text.go` | 提取 `codexLines`、`claude` 中的角色识别、消息 ID 与侧链过滤 | 改用本项目消息结构，去掉媒体、推理和工具内容，保留来源引用 |
| `packages/desktop/viva/backend/collect_test.go`、`packages/desktop/viva/backend/collect_additional_test.go` | 参考 `TestCodexStream`、`TestCodexVolumeChain` | 转成隔离日志样例，验证截断、追加、分卷和重放 |
| `packages/extension/src/content/adapters/types.ts`、`packages/extension/src/content/adapters/base.ts` | 提取 `PlatformAdapter` 的必要字段、`normalizeExplicitId`、`filterOutNestedElements` | 使用本地最小消息类型，剥离图片下载与无关转换依赖 |
| `packages/extension/src/content/adapters/chatgpt.ts`、`packages/extension/src/content/adapters/claude.ts` | 复用站点匹配、消息选择器和流式结束判断 | 逐站验证页面和权限，默认选段保存，角色不确定时提示核对 |
| `packages/extension/src/content/composer.ts` | 提取 `insertTextIntoAiComposer` 的输入框处理 | 回填前检查目标与原草稿，禁止自动发送 |
| `packages/desktop/viva/backend/store_upsert.go` | 移植 `mergeStoreWeb` 的消息定位与流式片段合并 | 与自有来源身份、版本和脱敏策略对齐，不继承其数据库结构 |
| `packages/desktop/viva/backend/memory.go` | 参考 `ProposeProjectMemory` 的证据核对和重复提交处理 | 沿用现有全局准入、项目隔离、取代和遗忘逻辑，不引入上游 MCP |

## 代码进入产品前

1. 每个候选先以虚构样例跑最小验证，记录依赖、行为差异和包体影响。可独立验证的函数优先提取。若需拉入上游应用、服务、运行时或私有数据库，缩小到算法和测试输入。保持现有纯 Go 核心与独立扩展构建。
2. 实际复用时在派生文件记录上游路径、提交、许可和改动。按项目 [NOTICE](../../NOTICE) 的既有方式登记归属，保留 Wake 的 MIT 版权与许可。复用 MemoDock 时按 [Apache-2.0 第 4 条](https://www.apache.org/licenses/LICENSE-2.0#redistribution)随相应分发物提供许可、适用声明和变更说明。第三方解码器、素材和依赖分别核验。
3. 构建与验收只依赖项目声明的源码和构建工具。删除测试环境中的上游源码路径依赖，验证干净环境可构建，并按[总览验收表](./00-overview.md)验证运行时独立性。
