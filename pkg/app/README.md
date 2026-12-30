# pkg/app — 给图形界面用的引擎门面

`pkg/app` 把 `internal/` 下的引擎包成一个 `Service`，供 `gui/` 子模块调用（Go 不允许其他模块直接引用 `internal/`）。它只做编排，规则仍在 `internal/`：写 Markdown 一律走 `store.WriteBoundedMarkdown`，文本落盘前过 `redact`，快照放在 `~/.pro-memory/snapshots/`，不写进项目 Git 目录。不引入任何新依赖。

`app.Open(app.Options{})` 打开默认数据目录（`$PRO_MEMORY_HOME` 或 `~/.pro-memory/`）；测试可以传 `Home`、`HooksHome`、`CLIPath` 做隔离。

| 文件 | 内容 |
| --- | --- |
| `service.go` | `Open` / `Close`、配置读取、类型别名（`Fact`、`ProjectRecord`、`TidyReport` 等）、`Fingerprint`（SQLite `data_version` 加数据库、`sync.log`、配置、全局档案的修改指纹，界面据此刷新）、`CLIPath` |
| `memories.go` | 笔记读写：`Notes`、`SaveNotes`（基于 SHA-256 的冲突检测，返回 `*ConflictError`）、`MeasureNotes`（与写入器同一套截断规则）、快照列表 / 读取 / 还原、`BootIndex`；事实：`Facts`、`AddFact`、`VerifyFact`、`ForgetFact`、`ExactSearch`、`Recall` |
| `facts_query.go` | 列表与详情：`QueryFacts`（跨作用域分页：视图 all / recall / trash、项目含 `GlobalKey`、realm、分类、标记、字面子串、白名单排序）、`NavCounts`、`EditFact`（取代式编辑，错误 `ErrTombstoned` / `ErrDuplicate` 带 ID，`ErrFactNotActive`）、`RestoreFact`、`FactLineage`、批量 `VerifyFacts` / `ForgetFacts` / `RestoreFacts`；体检忽略 `FindingFingerprint` / `RegistryFingerprint` / `DismissFinding` / `UndismissFinding` |
| `fact.go` | `Fact(id)`：按 ID 读一条事实（任意状态） |
| `facts_merge.go` | `MergeFacts`（选定保留哪条与合并后正文，其余标为已取代）、`SplitFact`（第一段取代原条，其余新增，归属 / 分类 / 标签不变）；实现在 `internal/ops/merge.go` |
| `shared_find.go` | [统一检索与追溯](../../docs/shared-memory.md#统一检索与来源追溯)的请求与响应类型、客户端选择和会话引用定位 |
| `shared.go` | `Shared(dir)` 对接[全局与原生记忆](../../docs/shared-memory.md)。空选择仅允许全局视图，选择项目后先核对 `ProjectKey()` 与登记项一致。候选发现、授权、跨项目只读、写回、恢复、采纳、证据和审核策略由 `internal/shared` 统一维护 |
| `history.go` | `History` 和 `Transcript` 用独立连接按授权读取会话和命中位置，返回前复核授权。`SetHistoryFlags` 仅更新当前授权会话在本机的收藏和置顶 |
| `sources.go` | `Sources`、各目录采集状态、`RescanSource` 单来源补扫、`RefreshSources` 当前或全部授权来源的进度和取消 |
| `native_watch.go` | 工作台运行期间持续监听和补扫，按已有策略安排整理 |
| `queues.go` | `PendingCaptures` / `SyncJobs`（只读：待整理捕获、排队与挂起批次及其脱敏首条预览与游标，整理页列出它们）、`DropPausedSyncJob`（丢弃一批挂起批次，实现在 `internal/ops/syncjobs.go`） |
| `tidy_sync.go` | `Inspect`（零模型体检，`TidyScope.IncludeDismissed` 显示已忽略项）、`PlanTidy` / `ApplyTidy`、`SyncStatus`、`SyncLog`、`RunSync`（以子进程运行 `pro-memory sync`，不弹黑框） |
| `projects.go` | `RealmImpact`、`UpdateProject`、`ScanProjects`、`PruneProjects`、`BootstrapProject`、`RepoEnable` / `RepoSync` / `RepoDisable` |
| `settings.go` | `SetConfig` / `SetConfigs`（与 `pro-memory config set` 同样校验，批量时要么全写要么不写）、密钥写入 / 清除（只进 `credentials.json`，`KeyStatus` 只报来源）、连通测试、`Doctor`、宿主 Hook 的 `PreviewHook` / `ApplyHook` |
| `proc_*.go` | Windows 上子进程加 `CREATE_NO_WINDOW` |
| `facts_merge_test.go` | 集成测试：合并保留选中项并取代其余、合并后正文与另一条相同时保留那条、拆分写出多条且原条被取代、空段拒绝 |
| `facts_query_test.go` | 集成测试：跨项目移动后两边笔记刷新、取代链、类型化错误、批量遗忘 / 恢复 / 复核与回滚、查询与计数、忽略的默认时长 |
| `service_test.go` | 集成测试：冲突与快照、预算与脱敏、跨机随行、精确搜索 / 遗忘 / 复核、密钥不落 `config.json`、Hook 预览不写盘且与实际写入一致、Hub 场域级联、体检与日志、指纹 |

CLI 与门面共用的业务逻辑放在 [`internal/ops`](../../internal/ops/README.md)。
