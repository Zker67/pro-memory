# pkg/app — 给图形界面用的引擎门面

`pkg/app` 把 `internal/` 下的引擎包成一个 `Service`，供 `gui/` 子模块调用（Go 不允许其他模块直接引用 `internal/`）。它只做编排，规则仍在 `internal/`：写 Markdown 一律走 `store.WriteBoundedMarkdown`，文本落盘前过 `redact`，快照放在 `~/.pro-memory/snapshots/`，不写进项目 Git 目录。不引入任何新依赖。

`app.Open(app.Options{})` 打开默认数据目录（`$PRO_MEMORY_HOME` 或 `~/.pro-memory/`）；测试可以传 `Home`、`HooksHome`、`CLIPath` 做隔离。

| 文件 | 内容 |
| --- | --- |
| `service.go` | `Open` / `Close`、配置读取、类型别名（`Fact`、`ProjectRecord`、`TidyReport` 等）、`Fingerprint`（SQLite `data_version` 加数据库、`sync.log`、配置、全局档案的修改指纹，界面据此刷新）、`CLIPath` |
| `memories.go` | 笔记读写：`Notes`、`SaveNotes`（基于 SHA-256 的冲突检测，返回 `*ConflictError`）、`MeasureNotes`（与写入器同一套截断规则）、快照列表 / 读取 / 还原、`BootIndex`；事实：`Facts`、`AddFact`、`VerifyFact`、`ForgetFact`、`ExactSearch`、`Recall` |
| `tidy_sync.go` | `Inspect`（零模型体检）、`PlanTidy` / `ApplyTidy`、`SyncStatus`、`SyncLog`、`RunSync`（以子进程运行 `pro-memory sync`，不弹黑框） |
| `projects.go` | `RealmImpact`、`UpdateProject`、`ScanProjects`、`PruneProjects`、`BootstrapProject`、`RepoEnable` / `RepoSync` / `RepoDisable` |
| `settings.go` | `SetConfig` / `SetConfigs`（与 `pro-memory config set` 同样校验，批量时要么全写要么不写）、密钥写入 / 清除（只进 `credentials.json`，`KeyStatus` 只报来源）、连通测试、`Doctor`、宿主 Hook 的 `PreviewHook` / `ApplyHook` |
| `proc_*.go` | Windows 上子进程加 `CREATE_NO_WINDOW` |
| `service_test.go` | 集成测试：冲突与快照、预算与脱敏、跨机随行、精确搜索 / 遗忘 / 复核、密钥不落 `config.json`、Hook 预览不写盘且与实际写入一致、Hub 场域级联、体检与日志、指纹 |

CLI 与门面共用的业务逻辑放在 [`internal/ops`](../../internal/ops/README.md)。
