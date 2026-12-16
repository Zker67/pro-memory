# Phase 1：共享引擎门面 `pkg/app` 与 MyGo 原生应用骨架

- **状态**：`[done]`
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

1. 在 `pro-memory` 根模块建立极薄的公共引擎门面 `pkg/app`，统一暴露 GUI 所需的全部本地记忆/配置/体检/项目/Hook 操作，**不向根 `go.mod` 引入任何新依赖**，且与 CLI 保持单一事实来源。
2. 在 `gui/` 下建立独立的 Go 模块（`gui/go.mod`），接入最新 `github.com/egoist/mygo` 原生 `ui` 包（当前 `v1.0.0-beta.13`，开工时取最新 tag），跑通零 WebView、零 Node 的原生 GPU 窗口骨架。
3. 建立符合纸墨克制美学与 `zker67-ui-way` 约定的应用壳：自绘顶栏、亮/暗双主题色板、左侧 4 入口导航、全局命令面板（`Ctrl+K`）、顶部居中 Toast、单实例锁与 `ui.Tester` 无头基础测试。

## 2. 涉及文件与模块

### 根模块（仅新增 `pkg/app/`，不改根 `go.mod`）
- `pkg/app/service.go`：`Service` 构造（基于 `homeDir` / `PRO_MEMORY_HOME`）与基础元数据（版本、路径、`ReloadConfig`）。
- `pkg/app/memories.go`：
  - 项目树分组查询（按 `realm` → `hub` → `project`，附活跃/过期条数与 `local/repo` 模式）；
  - 读取/保存 `global/profile.md` 与项目 `notes.md`（带**保存前内容哈希比对**防覆盖后台刚同步的笔记；写入强制经 `store.SnapshotFile` + `WriteBoundedMarkdownWithBytes` + `repo` 导出）；
  - 读取开场索引槽预览（调用 `store.BuildBootIndexSection`）；
  - 列出与读取 `~/.pro-memory/snapshots/` 滚动快照、执行快照还原；
  - 事实列表、双模式搜索（`recall.Engine` 含 `DecisionTrace` + `store.ExactSearch`）、`AddFact` / `VerifyFact` / `ForgetMatchingFacts`（按归属项目刷新笔记与 `repo` 导出）。
- `pkg/app/tidy_sync.go`：封装 `tidy.Inspect`、`tidy.Plan`、`tidy.Apply`、同步队列统计、读取 `sync.log` 最近条目、触发后台/前台 `sync` 与 `--retry-failed`。
- `pkg/app/projects.go`：封装 `projects` 列表、编辑（`role`/`realm`/`aliases`/`summary`/`status` + 预先统计修改 Hub `realm` 将影响的继承子项目数）、`ScanSubprojects`、`PruneProjects`、`RepoEnable` / `RepoSync` / `RepoDisable`。
- `pkg/app/settings.go`：封装脱敏配置视图与更新、写入/清除 `credentials.json` 密钥（绝不返回明文）、LLM / Jev 连通性轻测试、`doctor.Run`、6 宿主 `hooks.Status` / `hooks.PreviewInstall`（返回修改前/后文本供 `DiffView` 展示）/ `hooks.ApplyInstall` / `hooks.Uninstall`。
- `pkg/app/service_test.go`：隔离 `t.TempDir()` 单元测试，验证保存冲突检测、脱敏不漏密、快照留痕与跨项目刷新。

### GUI 子模块（新增 `gui/`）
- `gui/go.mod`：独立模块 `github.com/Zker67/pro-memory/gui`，`go 1.27.4`，`require github.com/egoist/mygo v1.0.0-beta.13`（或开工时最新 tag）、`require github.com/Zker67/pro-memory v0.0.0` + `replace github.com/Zker67/pro-memory => ..`，`tool github.com/egoist/mygo/cmd/mygo`。
- `gui/mygo.json`：原生 UI 配置（应用名 `Pro Memory`、identifier `io.github.zker67.pro-memory`、无 `frontendDist`/`devCommand`）。
- `gui/main.go`：单实例锁（`mygo.App.RequestSingleInstanceLock()`）、窗口创建（默认 `1160x760`，最小 `920x600`，`Content: ui.View(...)`）。
- `gui/theme/palette.go`：纸墨（Paper & Ink）浅色与深色两套完整调色板、字体排布与共享 `style.Of` 令牌（高对比暖纸白 / 深炭墨背景、1px 细分割线、克制强调色用于告警与破坏性动作，选中态用底色与字重表达，不用左竖线）。
- `gui/shell/app.go`：根视图壳（顶栏固定、左轨 4 导航：`记忆` / `体检与整理` / `项目` / `设置` + 左下角主题切换与诊断状态微标、主工作区路由、全局 `Ctrl+K` 命令面板、顶部居中 Toast 管理器、跨进程实时同步监听器：通过 SQLite `PRAGMA data_version` 探测其他进程事务提交 + 监听 `~/.pro-memory/` 与当前 `repo` 笔记/`sync.log` 文件变更，AI 通过 CLI 或后台 `sync` 写入后 1 秒内自动无感刷新视图，编辑中的草稿不覆盖并提示查看 Diff）。
- `gui/shell/shell_test.go`：基于 MyGo `ui.Tester` 的无头测试（4 页切换、亮暗主题切换、命令面板打开/关闭、窗口收窄不崩溃）。

## 3. 具体实施步骤

1. **搭建 `pkg/app` 薄门面并补单测**：
   - 先核对 `internal/hook/installer.go` 是否需要补一个只读辅助方法以返回安装前/后配置文件内容（用于 GUI 的 `DiffView` 预览），保证 `hooks install --dry-run` 与 GUI 预览共用同一套逻辑。
   - 在 `pkg/app` 实现冲突安全的 Markdown 写回：`SaveMarkdown(target, content, expectedSHA256)`，若磁盘文件在用户编辑期间已被后台 `sync` 修改则返回 `ErrConflict`（同时返回最新磁盘内容供界面选择合并或覆盖）。
   - 跑根模块 `go test ./...` 并核对 `go.mod` 零变更。
2. **初始化 `gui/` 独立 MyGo 模块**：
   - 用 `go list -m -versions github.com/egoist/mygo` 核实开工时最新版本号并写入 `gui/go.mod`，用 `go -C gui doc github.com/egoist/mygo/ui` 核对当前版本关键 API 签名（`ui.View`、`ui.NewSignal`、`ui.NewMemo`、`ui.Sidebar`、`ui.Split`、`ui.Tabs`、`ui.Toast`、`ui.CommandPalette`、`editor.DiffView`、`ui.Tester`）。
3. **搭建纸墨主题与应用壳**：
   - 实现 `gui/theme/palette.go` 与 `gui/shell/app.go`，确保 4 个视图骨架可切换、顶部居中 Toast 与 `Ctrl+K` 快捷键可用、窗口最小宽度下布局不折行错位。
4. **编写 `ui.Tester` 骨架测试**：
   - 在 `gui/shell/shell_test.go` 用隔离临时 `PRO_MEMORY_HOME` 挂载根视图，断言初始渲染、页面切换、亮暗主题切换均正常。

## 4. 成功标准

- 根模块 `go.mod` 未引入任何 MyGo 依赖；根模块 `go vet ./...`、`go test -timeout 60s ./...` 全绿。
- `gui/` 下 `go -C gui vet ./...`、`go -C gui test -timeout 60s ./...`（含 `ui.Tester` 测试）全绿。
- `go -C gui run .` 可瞬间拉起原生窗口并流畅切换 4 个占位页面与亮/暗主题。

## 5. 失败分支与回滚点

- 若 `go.work` 在本机引起 IDE 或工具链干扰，默认不提交 `go.work`，保持 `gui/go.mod` 的 `replace github.com/Zker67/pro-memory => ..` 自包含即可。
- 若发现 MyGo 最新版个别实验性控件不稳定，第一时间通过 `ui.Tester` 暴露并回退为更稳的 `ui` 基础控件组合，不在计划外引入外部 UI 库。

## 6. 待确认问题

- 无阻断项；若后续希望 GUI 支持托盘常驻或全局快捷键呼出，可在 4 个阶段验收通过后再单独增补，避免首期引入常驻后台复杂度。
