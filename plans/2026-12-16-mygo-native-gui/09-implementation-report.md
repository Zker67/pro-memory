# 实施报告：MyGo 原生 UI 图形化工作台

- **日期**：2026-12-16
- **状态**：`[partial]`：代码、自动化测试、打包、文档与 CUA 实机检查已完成；待用户最终验收
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 交付内容

### 根模块（`go.mod` / `go.sum` 零变更）

| 位置 | 内容 |
| --- | --- |
| `internal/ops/`（新增） | 从 `cmd/pro-memory` 原样抽出的共用操作：`AddFact` / `Forget` / `Verify` / `ExactSearch`，`ResolveOrRegister` / `ApplyProjectEdit` / `ScanProjects` / `BootstrapProject` / `RepoEnable`。CLI 改为调用它们，输出不变 |
| `cmd/pro-memory/main.go`、`projects_cmd.go` | `add` / `forget` / `verify` / `search --exact` / `repo enable` / `projects set\|scan\|bootstrap` 改调 `internal/ops` |
| `internal/hook/installer.go` | 安装 / 卸载拆成「计划」与「落盘」两步，新增 `PreviewInstallAtHome` / `PreviewUninstallAtHome`（返回修改前后全文），预览与实际写入共用同一套计划逻辑与 JSON 编码 |
| `internal/store/markdown.go` | 抽出 `BoundMarkdown`（截断口径与写入器一致）、`MeasureMarkdown`、`ListSnapshots` / `SnapshotInfo` |
| `pkg/app/`（新增） | GUI 门面 `Service`，见 [pkg/app/README.md](../../pkg/app/README.md) |

### GUI 子模块 `gui/`（新增，见 [gui/README.md](../../gui/README.md)）

- MyGo `v1.0.0-beta.13` 原生 `ui`，`go.mod` 用 `replace github.com/Zker67/pro-memory => ..` 自包含，未提交 `go.work`。
- 外壳：自绘标题栏、侧栏（窄于 1060 只留图标；左下角是使用说明、设置和同步状态）、`Ctrl+K` 命令面板、`Ctrl+1..3`、`F1` 使用说明、`Ctrl+,` 设置、顶部居中提示、浅色 / 深色 / 跟随系统、单实例唤起、每秒磁盘指纹轮询。
- 三个页面（记忆、体检与整理、项目）+ 两个左下角弹窗（设置、使用说明），逐项对应 Phase 2–4 的清单。

## 2. 与计划的差异

| 计划 | 实际 | 原因 |
| --- | --- | --- |
| 跨进程刷新用 SQLite `PRAGMA data_version` + 文件监听 | 每秒在后台 goroutine 里取指纹：`PRAGMA data_version`（Store 单连接，其他进程每次提交都会变）+ `state.db`、`-wal`、`sync.log`、`config.json`、全局档案与当前作用域笔记（含 repo 模式 `.pro-memory/notes.md`）的修改时间和大小，结果回主线程比较 | 与计划一致；只看 WAL 文件在 Windows 上可能漏掉复用帧的提交（审查发现）。查询放到后台，避免唯一连接被后台读占用时卡住界面 |
| 文件名 `notes_pane.go` / `snapshots_modal.go` / `facts_pane.go` / `hygiene_pane.go` / `proposal_pane.go` / `sync_pane.go` / `scan_modal.go` / `models_tab.go` / `hooks_tab.go` / `policy_tab.go` / `doctor_tab.go` | `notes.go` / `snapshots.go` / `facts.go`，体检分组并入 `tidy/view.go`，`proposal.go` / `sync.go` / `scan.go`，设置页为 `view.go`（模型与策略）+ `form.go`（配置表单）+ `hooks.go`（Hook 与诊断） | 按实际代码量合并，职责划分不变 |
| 「立即同步」直接调引擎 | 以子进程运行 `pro-memory sync [--retry-failed]`（`CREATE_NO_WINDOW`，带取消） | 复用 CLI 的 `sync.lock` 防重入、退避与日志全流程，避免 GUI 进程内再实现一遍；找不到 CLI 时界面明确提示 |
| 产物名 `ProMemory.exe` | `Pro Memory.exe`（MyGo 按 `mygo.json` 的 `name` 命名），并自动生成 NSIS 安装包 `pro-memory-setup-0.1.0-amd64.exe` | MyGo 默认行为；计划第 6 节的「是否加 NSIS 安装包」由此自然得到 |
| 场域输入用下拉 | `ui.Autocomplete`（可选已有场域，也可输入新场域） | `Combobox` 不接受新值 |
| 配置的 `codeg_db_path` 用目录选择 | 文本输入（须为绝对路径） | 它是文件路径而非目录；粘贴路径比选择窗口更直接 |
| 「设置」是侧栏第 4 个整页 | 设置改为侧栏左下角的分标签弹窗（`Ctrl+,`），并新增使用说明弹窗（`F1`，在设置上面）；设置项说明收进悬停提示 | 用户在 CUA 验收时指出偏好「设置和使用说明都在左下角」，对应 `zker67-ui-way` controls.md「缺使用说明入口」 |
| `go build -trimpath -o ./bin/pro-memory ./cmd/pro-memory` | 构建到临时目录比较体积后删除 | 不覆盖 `bin/` 里现有的 CLI |

## 3. 验证证据

### 根模块

```text
git diff --quiet go.mod go.sum                → 无变更
go list -deps ./cmd/pro-memory | grep egoist/mygo → 0 行
go vet ./...                                  → 通过
go test -count=1 -timeout 300s ./...          → 全部 ok（cmd/pro-memory、collector、config、doctor、hook、llm、project、recall、redact、store、syncer、tidy、pkg/app）
go build -trimpath ./cmd/pro-memory           → 18,470,400 字节（bin/ 中 12-12 旧版 18,211,840 字节，差额来自 12-12 之后的 CLI 功能，GUI 依赖为 0）
```

`pkg/app/service_test.go` 的 9 个集成测试：保存冲突与快照还原、预算测量与写入器一致且脱敏、repo 模式隐藏托管头与 `RepoDisable`、精确搜索 / 遗忘 / 复核、密钥不进 `config.json`、Hook 预览不写盘且与实际写入一致并留 `.bak`、Hub 场域影响统计与级联、体检与 `sync.log`、指纹随写入变化。

### GUI 模块

```text
gofmt -l .                 → 无输出
go vet ./...               → 通过
go tool mygo vet ./...     → 通过
CGO_ENABLED=0 go test -count=1 ./...
  gui/icons                ok
  gui/shell                ok   页面切换、主题切换、命令面板、窗口收窄
  gui/views/memories       ok   保存留快照并还原、后台改动时冲突 Diff、切作用域保留草稿、精确搜索与遗忘、新建记忆
  gui/views/tidy           ok   无模型体检就地遗忘、本地假 OpenAI 服务出提案并应用、sync.log 展示与缺 CLI 报错
  gui/views/projects       ok   改别名、Hub 改场域先确认级联、扫描先预览再登记、清理失效项目
  gui/views/settings       ok   密钥写入后不出现在界面和 config.json、配置保存、Hook 先预览不写盘→确认写入并留 .bak→卸载、诊断与策略页
  gui/views/help           ok   六个标签都能渲染、关闭按钮生效
  （shell 另测：左下角打开设置 / 使用说明、Esc 关闭、F1 与 Ctrl+, 快捷键）
```

所有界面测试都在 `t.TempDir()` 里的数据目录和宿主目录上跑，没有碰真实 `~/.pro-memory/` 与宿主配置，也没有调用付费模型。

### 打包

```text
go -C gui tool mygo build
  gui/build/windows-amd64/Pro Memory.exe                     23.4 MB
  gui/build/windows-amd64/pro-memory-setup-0.1.0-amd64.exe    7.4 MB
```

## 4. CUA 实机验收（2026-12-16，用户授权）

用 `cua-driver` CLI 启动打包后的 `Pro Memory.exe`，连接真实 `~/.pro-memory/`，只切页面、切主题、调窗口大小、开关弹窗，没有保存、安装 Hook、整理或调用模型。截图存在 `%TEMP%\pm-cua\`，没有放进仓库。

| 发现 | 处理 |
| --- | --- |
| 侧栏和设置子标签的图标、文字居中，几行起点参差 | 左对齐；窄侧栏只剩图标时居中 |
| 深色主题下项目表格的选中行是刺眼的浅米色（MyGo 默认用强调色，纸墨主题的强调色是墨色），行内灰字看不清 | 表格选中行改用主题的柔和 `Selected` 底色 |
| 浅色主题下系统的最小化 / 最大化 / 关闭按钮还是深色模式的白色，几乎看不见 | 切换外观时同步调用 `mygo.Theme.SetSource`，系统按钮跟随 |
| 体检页摘要被挤成两行，且含「用时 xx ms」这类实现细节 | 去掉用时，摘要单行；窄窗口下控件换行而不是截断摘要 |
| 卡片副标题、字段下的提示、「只写入权限为 0600 的 credentials.json…」等说明文字 | 删掉实现细节；有用的说明收进悬停提示和使用说明 |
| 最小窗口 920×600 下笔记工具栏放不下，「已保存」掉到第二行 | 窄窗口下「快照历史」只显示图标 |
| 设置做成了整页 | 改成左下角弹窗，并新增使用说明（见第 2 节） |

复查通过：浅色 / 深色两套主题、最小尺寸（侧栏收成图标、短文字不折行）、三个页面、设置与使用说明弹窗（Esc 可关）。用 WM_CLOSE 关窗后进程退出，没有残留。

## 5. 提交前审查修复

| 问题 | 处理 |
| --- | --- |
| 瘦身提案审阅期间后台刷新会覆写体检报告，「应用提案」用新报告查候选，查不到时以零值写入合并结果 | 提案启动时固化作用域和报告（`planScope` / `planReport`），审阅、Diff、应用都读这份快照；回归测试 `TestApplyingUsesTheReportTheProposalWasMadeFor`（改回旧逻辑时失败） |
| 只看 `state.db-wal` 的大小和修改时间可能漏检其他进程的提交 | `store.DataVersion()` 拼进 `Service.Fingerprint()`；测试 `TestDataVersionMovesOnAnotherConnectionsCommit`、`TestFingerprintSeesAnotherProcessesCommit` |

| 设置表单逐项调用 `SetConfig`，中途一项被拒会留下前面已写入的配置 | 新增 `Service.SetConfigs`：在最新 `config.json` 上逐项校验、全部通过才保存一次，写入串行化；被拒时返回 `*ConfigKeyError` 指出是哪一项，什么都不写；测试 `TestSetConfigsIsAllOrNone` |
| 「原子事实」标签下按 Ctrl+S 会保存藏起来的笔记草稿 | 核实不成立：`TabPanels` 切走标签会销毁笔记面板，`Shortcut` 随组件一起注销；弹窗打开时主界面快捷键也被拦住。未改代码，加了 `TestCtrlSSavesOnlyTheNotesOnScreen` 防止以后改成隐藏挂载时退化 |

全量回归时 `internal/hook` 的 `TestCursorSkipsReadAndDeliversStaticHeaderFallbackOnce`（4 路并发去重）失败过 1 次，单独跑 10 次、整包跑 5 次都通过；它测的是没改动过的 `runtime.go`，判断为高负载下的偶发时序问题。

## 6. 未做 / 待定

- `zker67-ui-way` 桌面应用清单里的托盘、全局快捷键、开机自启、应用内更新不在本计划范围内（计划第 6 节把托盘留到验收后再定）。
- 应用名按计划保持 `Pro Memory`；清单建议中文应用名，要改请告知。
