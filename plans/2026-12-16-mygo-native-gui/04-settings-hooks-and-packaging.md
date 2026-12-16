# Phase 4：设置中心、多宿主 Hook 管理、打包交付与实机验收

- **状态**：`[partial]`（实现、测试、打包、CUA 实机检查完成；待用户最终验收）
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

1. 完成「设置与接入」页：把模型配置、6 个宿主 Hook 的预览安装/卸载、策略与预算配置、`doctor` 健康诊断全部可视化。
2. 完成 Windows 原生可执行文件打包（独立于 `pro-memory.exe` CLI），补全文档与双模块全量自动化测试。
3. 在本机实机运行打包后的原生 exe，按 `zker67-ui-way` 自检清单与 CUA 截图完成亮/暗双主题、收窄布局与关键交互闭环验收。

## 2. 涉及文件与模块

- `gui/views/settings/view.go`：设置页容器（顶部/左侧 4 个分 Tab：`模型与召回`、`宿主 Hook`、`预算与策略`、`健康与诊断`）。
- `gui/views/settings/models_tab.go`：
  - **整理模型（LLM）**：Provider（`openai` / `anthropic` / `gemini` / `ollama` / `none`）、Base URL、Model、Thinking（`default` / `enabled` / `disabled`）、JSON Mode 开关、超时秒数；
  - **API Key 安全控件**：只显示当前凭据来源徽标（`环境变量 DEEPSEEK_API_KEY` / `本机隔离 credentials.json` / `未配置`），绝不回显明文；提供密码输入框「写入本机隔离凭据」与「清除本机凭据」；
  - **翻卡片召回（Recall）**：模式切换（`local` / `decision` Jev）、Base URL、Model、`min_noul`、`max_candidates`、`fallback_local` 与 Jev API Key 安全写入；
  - 两个区块各自配备「测试连通性」按钮（后台异步发最小探活/自检，返回延迟与可读状态）。
- `gui/views/settings/hooks_tab.go`：
  - 6 个宿主（Claude Code、Codex、Antigravity、Gemini CLI、Cursor、Factory Droid）卡片/表格：显示宿主名、配置文件路径、当前安装状态（`已安装` / `未安装` / `配置需更新` / `未检测到宿主目录`）；
  - 操作按钮：「预览安装」「预览卸载」——**绝不跳过预览直接改写宿主配置**；点击后打开预览弹窗，用 `editor.DiffView` 展示修改前后的真实宿主配置文件差异（标明将自动生成 `.bak` 备份），用户点「确认写入配置」后才执行落盘。
- `gui/views/settings/policy_tab.go`：
  - 集中管理预算与开关：`global_profile_max_lines`（25）、`project_notes_max_lines`（40）、`project_index_max_lines`（6，填 0 关闭）、`planned_ttl_days`（30）、`tombstone_days`（180）、`prompt_recall` 开关、`enforce_realm` 开关、`auto_trigger` 开关、`idle_grace_seconds`（120）、`max_wait_seconds`（600）与采集降噪开关（`skip_subagents` / `final_assistant_only` / `codeg_db_path` 目录选择）。
- `gui/views/settings/doctor_tab.go`：
  - 运行 `doctor.Run` 展示完整健康诊断（数据库 schema 版本、Wake / Hook 采集状态、模型就绪状态、Hook 安装汇总、Hygiene 汇总、挂起任务数）与「复制脱敏诊断信息」按钮。
- `gui/views/settings/settings_test.go`：基于 `ui.Tester` 的无头测试（验证凭据永不回显明文、宿主 Hook 预览 Diff 弹窗不提前写文件、确认后写入并保留 `.bak`）。
- `gui/resources/icon.png`（及打包脚本/文档）：应用图标；在 `docs/operations.md`、`docs/architecture/project-structure.md`、`README.md` 补充 `gui/` 构建与运行说明。

## 3. 具体实施步骤

1. **实现设置页 4 个分 Tab**：
   - 所有配置修改写回经 `pkg/app` → `config.Save`（保证 `config.json` 绝不写明文 Key、保持 `0600` 权限）。
   - 宿主 Hook 预览与安装严格复用 `internal/hook/installer.go` 的目标路径解析与 `.bak` 备份机制，任何改写前先弹出 `editor.DiffView`。
2. **完成双模块全量自动化验证**：
   - 根模块：`git diff go.mod` 确认为空；执行 `go vet ./...`、`go test -timeout 60s ./...`、`go build -trimpath -o ./bin/pro-memory ./cmd/pro-memory`。
   - GUI 模块：执行 `go -C gui vet ./...`、`go -C gui test -timeout 60s ./...`（含全部 `ui.Tester` 测试与亮/暗双主题渲染校验）。
3. **打包原生 Windows 可执行文件**：
   - 执行 `go -C gui tool mygo build` 生成独立原生桌面应用（如 `gui/build/windows-amd64/ProMemory.exe`），确认无需 Node/WebView2 即可运行，并核对 `bin/pro-memory.exe` CLI 体积无膨胀。
4. **实机运行与视觉验收**：
   - 在本机主屏启动打包后的 `ProMemory.exe`，按 `zker67-ui-way` 自检清单逐项检查并配合 CUA 截图验证：
     - 顶栏固定、长列表与编辑器内部滚动、每列铺到底不露空；
     - 亮/暗两套纸墨主题对比度清晰，选中态用底色与字重表达、无左竖线与多余装饰；
     - 窗口缩至最小尺寸（`920x600`）逐级收窄、短文字不折行、切 Tab 不抖动；
     - 关闭窗口进程彻底退出，无残留后台进程。
5. **文档收口**：
   - 同步更新 `docs/architecture/project-structure.md`、`docs/operations.md`、`README.md`、`plans/README.md`，并在本目录创建 `09-implementation-report.md` 记录实际验证证据。

## 4. 成功标准

- 根模块与 `gui/` 子模块静态检查、单元测试、双二进制构建全部通过，根 `go.mod` 零新增 GUI 依赖。
- 6 宿主 Hook 修改前均经 `editor.DiffView` 预览确认，且不泄露任何 API Key 明文。
- 打包后的 `ProMemory.exe` 本机实机验收通过亮/暗主题、关键交互流与无僵尸进程检查。

## 5. 失败分支与回滚点

- 若某个宿主配置解析异常，Hook 页单卡片标红展示错误详情且禁用一键安装，不阻断其他宿主与其余设置项保存。
- 打包产物完全独立于 CLI，出现问题可随时删除 `gui/build/` 而不影响日常 CLI 与 6 个宿主的 Hook 运行。

## 6. 待确认问题

- **应用显示名与安装方式**：计划默认窗口中文/英文标题为 `Pro Memory`（产物 `ProMemory.exe`），首期提供便携版 exe 与 `go -C gui tool mygo build` 构建；是否需要顺手加 Windows NSIS 安装包（`installer.nsh`）或托盘常驻，可在 Phase 4 实施前决定。
