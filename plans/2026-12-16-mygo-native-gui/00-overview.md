# pro-memory MyGo 原生 UI 图形化工作台实施计划

- **状态**：`[partial]`
- **创建日期**：`2026-12-16`
- **适用仓库**：`pro-memory`
- **UI 技术栈**：最新 `github.com/egoist/mygo` 原生 `ui` 包（当前最新 tag `v1.0.0-beta.13`，开工时按 `go list -m -versions github.com/egoist/mygo` 取最新稳定/beta 版；纯 Go 零 CGO，GPU 渲染，零 Node/Bun/WebView）

## 1. 背景、合理性与目标

`pro-memory` 已经完成多宿主 Hook 自动注入、Wake/Hook 双采集、跨项目与 `realm` 硬隔离、召回采纳归因、180 天防复活墓碑、零 LLM 体检与 LLM 瘦身（`tidy`）、精确字面检索（`--exact`）等核心引擎能力。但在日常使用中，翻看和微调笔记、查看快照回滚、审校 `tidy --dry-run` 合并提案、排查 `sync.log` 挂起批次、管理 6 个宿主 Hook 和多项目 `realm` 归属，全靠命令行门槛偏高、不够直观。

### 为什么选择 MyGo 原生 UI（而非 WebView/React 或内嵌 Web 服务）
1. **零前端工具链与零常驻服务**：纯 Go 编写视图与逻辑，无 HTML/JS/Node/Bun/WebView2，无本地 HTTP 端口与 CSRF/DNS Rebinding 攻击面；D3D11/Metal/OpenGL GPU 渲染，瞬间打开、内存极低。
2. **原生控件与 `pro-memory` 场景高度契合**：MyGo `v1.0.0-beta.13` 原生 `ui` 包已内置 `sidebar`、`split`、`tabs`、`tree`、`table`、`virtual`、`search-field`、`command-palette`、`markdown`、`editor.DiffView`（左右分栏/合并 Diff + 实时编辑，天然适配快照回滚、tidy 提案审校与宿主 Hook 配置预览）、`toast`、`dialog`、`popover` 以及无头测试器 `ui.Tester`。
3. **绕开历史 npm 缺包坑**：原生 UI 模式完全不依赖 npm `mygo-cli` 与前端绑定生成，直接通过 Go 1.27 的 `tool github.com/egoist/mygo/cmd/mygo` 与最新 Go 模块运行，可放心跟进最新 MyGo 版本。
4. **严格保护 CLI 毫秒级冷启动**：通过**独立子 Go 模块 `gui/`** 与根模块隔离依赖，CLI 二进制 `pro-memory` 零新增依赖、零体积增长、零启动延迟影响。

## 2. 范围与非目标

### 范围（In Scope）
- 根模块导出极薄门面 `pkg/app`（仅代理 `internal/` 已有业务能力，**不向根 `go.mod` 引入任何第三方依赖**）。
- 仓库内新增独立子模块 `gui/`（自带 `gui/go.mod` + `gui/mygo.json`，产物 `ProMemory.exe` / 跨平台独立二进制）。
- 4 个核心视图（记忆、体检与整理、项目与场域、设置与接入）+ 全局命令面板（`Ctrl+K`）+ 浅/深纸墨双主题。
- 基于 MyGo `ui.Tester` 的无头交互与主题测试，以及打包后的本机实机 CUA 截图验收。

### 非目标（Out of Scope）
- **不做托管凭据库（Vault）**：凭据管理仍由外部成熟工具或既有方案承担，`pro-memory` 坚持只保存脱敏后的记忆与本机模型配置凭据（`credentials.json`）。
- **不改动 `pro-memory` CLI 既有命令、Hook 协议与 SQLite Schema**：不升 `user_version`（保持 v7），所有读写与 CLI 完全一致。
- **不做常驻后台守护进程或远端服务端**：GUI 打开即读本地 `~/.pro-memory/`，关闭窗口即退出（暂不做托盘常驻或自动更新，后续确有需要再另起计划）。

## 3. 当前事实与不变量

1. **根模块依赖红线**：`pro-memory` 根 `go.mod` 当前为 `go 1.26.0`，仅依赖 `github.com/google/uuid` 与 `modernc.org/sqlite`。**严禁**将 `github.com/egoist/mygo` 引入根 `go.mod`；GUI 必须位于独立 `gui/go.mod`（`go 1.27.4` 或 MyGo 所需最低版本），通过 `replace github.com/Zker67/pro-memory => ..` 引用根模块 `pkg/app`。
2. **单一事实来源不变量**：GUI 严禁直接操作 SQLite 文件或自行读写 Markdown；所有查询、编辑、快照、脱敏、`repo` 导出、Hook 安装、体检与同步必须经 `pkg/app` 复用既有 `internal/*` 实现。
3. **安全与预览红线**：
   - API Key 永远不回显明文到界面（只展示脱敏状态与来源 `env` / `credentials.json` / 未配置），修改密钥仅写 `0600` 的 `credentials.json`；
   - 安装/卸载 6 个宿主（`~/.claude`、`~/.codex`、`~/.gemini`、`~/.cursor`、`~/.factory`）Hook 前，界面必须先展示 `dry-run` 真实配置 Diff 并由用户显式确认；
   - 覆写任意 Markdown 笔记或应用 `tidy` 前，必须经 `store.SnapshotFile` 留存滚动快照。
4. **界面体验与设计红线（对齐 `zker67-ui-way`）**：
   - 桌面端顶栏固定，长内容在各自区块内部滚动，每列铺到底不露空、加载态与空态占满；
   - 亮/暗两套纸墨主题并重，选中态用底色与字重表达（不用左竖线），不堆砌冗余解释文字与内部 ID/表名黑话；
   - 耗时操作（LLM 瘦身、模型连通测试、`sync`、`projects scan`）一律在后台 goroutine 执行并展示真实进度，绝不卡死 UI 主线程；
   - 提示统一走顶部居中 Toast，危险操作确认弹窗主按钮直述动词+宾语。

## 4. 假设与风险

| 风险 | 影响 | 缓解措施 |
| --- | --- | --- |
| Go 不允许独立子模块 `gui/` 直接导入父模块 `internal/` | 无法直接调用 `internal/store` 等包 | Phase 1 在根模块建立极薄 `pkg/app` 门面（只暴露结构体与方法，核心逻辑仍在 `internal/`），零代码复制且保持 CLI 依赖洁净 |
| GUI 窗口打开期间，后台 Hook/sync 同时写入 `state.db` 或 `notes.md` | 界面看到过期数据或 SQLite 锁竞争 | 每次写操作按需短事务，复用既有 `WAL + busy_timeout=300`；界面监听文件 mtime / 提供轻刷新并在保存笔记前做内容哈希冲突检测（防覆盖刚同步的新笔记） |
| MyGo `v1.0.0-beta.13` 某些新控件 API 与 `beta.10` 文档有微调 | 编译报错或行为差异 | Phase 1 锁版本后先用 `go doc github.com/egoist/mygo/ui` 与 `ui/editor` 核对实际签名，所有关键视图补齐 `ui.Tester` 单测 |
| 沙箱命令行拉起的 GUI 窗口不可见于用户主屏 | 无法仅靠代码盲验收视觉 | 打包后由用户本机启动或按实机约定用 CUA 截图核对亮暗双主题与布局对齐 |

## 5. 阶段索引

| 阶段 | 文档 | 核心交付 | 状态 |
| --- | --- | --- | --- |
| Phase 1 | [01-engine-facade-and-shell.md](./01-engine-facade-and-shell.md) | 根模块 `pkg/app` 薄门面、`gui/` 独立 MyGo 原生子模块、纸墨双主题壳、四页导航与 `Ctrl+K` 命令面板 | `[done]` |
| Phase 2 | [02-memories-and-snapshots.md](./02-memories-and-snapshots.md) | 记忆页：按 `realm`/`hub`/项目树浏览、笔记编辑与水位、开场索引预览、`DiffView` 快照还原、双模式搜索与事实操作 | `[done]` |
| Phase 3 | [03-tidy-sync-and-projects.md](./03-tidy-sync-and-projects.md) | 体检与整理页（零 LLM 体检、LLM 提案 `DiffView` 审校、`sync.log` 与重试）+ 项目与场域页（`realm` 联动、扫描、`repo` 同步、清理） | `[done]` |
| Phase 4 | [04-settings-hooks-and-packaging.md](./04-settings-hooks-and-packaging.md) | 设置与接入页（模型连通测试、6 宿主 Hook Diff 预览安装、策略预算、`doctor`）+ Windows 打包、全量测试与实机验收 | `[partial]` |

## 6. 验证标准

- **根模块回归（守住 CLI 纯净）**：
  - `git diff go.mod` 确认未引入 `mygo`；
  - `go vet ./...`、`go test -timeout 60s ./...`、`go build -trimpath -o ./bin/pro-memory ./cmd/pro-memory` 全部通过。
- **GUI 子模块自动化门禁**：
  - `go -C gui vet ./...` 与 `go -C gui test -timeout 60s ./...` 全部通过（含 MyGo `ui.Tester` 无头交互测试、亮/暗主题渲染测试与笔记冲突保存测试）。
- **构建与实机验收**：
  - 成功构建独立原生可执行文件 `gui/build/.../ProMemory.exe`；
  - 本机实机运行，验证冷启动速度、亮/暗双主题、窄窗口分级收窄、长列表滚动、快照 Diff 还原、LLM 体检异步不卡顿与宿主 Hook 预览安装。

## 7. 回滚方案

- GUI 位于完全独立的 `gui/` 子模块与新增 `pkg/app` 包，对现有 CLI 命令、Hook、SQLite Schema 零侵入；任何阶段如需放弃或回退，仅移除 `gui/` 与 `pkg/app/` 即可 100% 恢复原状。

## 8. 当前状态

- `[partial]`（2026-12-16）：4 个阶段的代码、自动化测试、Windows 打包、文档与 CUA 实机检查已完成，待用户最终验收。实施记录与验证证据见 [09-implementation-report.md](./09-implementation-report.md)。
