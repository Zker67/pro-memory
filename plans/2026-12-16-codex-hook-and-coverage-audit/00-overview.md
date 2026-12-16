# Codex Hook 0 覆盖率排查修复与 `doctor` 真实覆盖率审计 `[done]`

## 背景与目标

基于 2026-12-16 对本机 `wake.db` 与 `state.db` 的交叉实测：

- 近 7 天非子代理主会话中，`claude-code` 触发 `pro-memory` 注入的覆盖率为 **93/93（100%）**，`antigravity` 为 **23/24（95.8%）**；
- 占近半会话的 **`codex` 实际注入覆盖率为 0/110（0.0%）**，`capture_queue` 中 `host=codex` 为 **0 条**；
- 但 `pro-memory doctor` 与 `pro-memory hooks status` 仅检查 `~/.codex/hooks.json` 静态文件存在且含期望事件，对 Codex 仍显示 `installed: true` 绿灯，形成“配置存在但运行沉默”的盲区。

本计划目标：

1. 彻底查明并修复 Windows + Codex（CLI 及 Codeg 托管会话）下 `pro-memory hook --host codex` 0 触发的根因，使 Codex 实际会话能够稳定触发 `SessionStart` / `UserPromptSubmit` / `Stop`；
2. 为 `pro-memory doctor` 新增 `host_coverage` 运行态审计：只读对照 `wake.db` 近 7 天活跃宿主与 `state.db` 注入/捕获记录，及时暴露“已安装但长期 0 触发”的宿主。

## 范围与非目标

**包含**：
- 实证排查 Codex Hook 0 触发的完整链路（`~/.codex/hooks.json`、`~/.codex/config.toml` 的 `[hooks.state]` 与 `trusted_hash`、Codeg 调起 Codex 时的配置/工作目录/环境变量、Codex Hook stdin/stdout JSON 协议）。
- 修复 `internal/hook/installer.go` 及必要时的 `internal/hook/runtime.go`（Codex 事件解析/输出适配与安装检测）。
- 在 `internal/collector/wake.go`、`internal/store/` 与 `internal/doctor/doctor.go` 新增只读 `host_coverage` 审计及单测。
- 同步更新 `docs/api.md` 与 `docs/operations.md` 中的 Codex Hook 说明与 `doctor` 检查项说明。

**不包含**：
- 不关闭 Codex 或 Claude Code 的原生记忆机制（用户明确保留多套记忆并行）。
- 不修改 Hub 静态头策略、提炼 Prompt 或同步锁/过滤逻辑（分别归属同期另两份独立计划）。
- 不在未经用户确认前修改本机 `~/.codex/config.toml` 或 `~/.codex/hooks.json`（变更宿主配置须先 `--dry-run` 预览或经用户确认）。

## 当前事实与不变量

1. **当前本机观测事实**：
   - `~/.codex/hooks.json` 已安装 `SessionStart`、`UserPromptSubmit`、`Stop` 三个命令（使用正斜杠路径 `C:/Users/Windows/.local/bin/pro-memory.exe hook --host codex --event ...`）。
   - `~/.codex/config.toml` 已包含 `[features] hooks = true` 以及 `[hooks.state]` 下的三条 `enabled = true` 与 `trusted_hash = "sha256:..."` 记录。
   - `internal/hook/runtime.go` 已内置 `PRO_MEMORY_HOOK_TRACE=1` / `~/.pro-memory/hook-trace.enabled` 追踪日志，可直接用于定位 Hook 是否被宿主拉起、stdin 载荷及返回内容。
2. **核心不变量**：
   - Hook 必须保持零卡顿与 fail-open（任何解析错误或超时输出 `{}`，绝不阻塞 Codex 对话）。
   - 读取 `wake.db` 必须严格只读（`mode=ro`，带短超时），且 `doctor` 不得因 `wake.db` 缺失或锁竞争而失败。
   - 修改 `~/.codex/*` 前须支持 `--dry-run` 预览并自动保留备份。

## 并行协作边界

本计划可与以下两份计划并行分派给不同 Agent 执行：
- [Hub 轻静态头与首轮子项目挂载 + 提炼写入收紧](../2026-12-16-hub-light-header-and-distill-tightening/00-overview.md)
- [同步管道健壮性修复](../2026-12-16-sync-pipeline-resilience/00-overview.md)

**共享文件提醒**：
- 如阶段 1 需微调 `internal/hook/runtime.go`，仅限 Codex payload/output 适配，避免改动 `buildSessionStartContext` 与 `EventPrompt` 的 Hub 路由逻辑（归属 Hub 轻静态头计划）。

## 阶段索引

| 阶段 | 文档 | 状态 | 核心交付 |
| --- | --- | --- | --- |
| 01 | [Codex Hook 0 触发根因定位与修复](./01-codex-hook-root-cause-and-fix.md) | `[done]` | 实证定位 0/110 根因，修复 Codex 安装/校验/运行时适配并通过实机验证 |
| 02 | [`doctor` 宿主真实覆盖率审计](./02-doctor-host-coverage-audit.md) | `[done]` | 对照 `wake.db` 与 `state.db` 新增 `host_coverage` 检查项与测试 |

## 验证标准

- `go vet ./...` 与 `go test -timeout 60s ./internal/hook/... ./internal/doctor/... ./internal/collector/... ./internal/store/...` 全绿。
- 启用 `hook-trace` 后，在真实 Codex 会话（覆盖终端 CLI 与 Codeg 调起场景）中实测 `SessionStart`、`UserPromptSubmit`、`Stop` 均触发并写入 `inject_state`（`codex` 覆盖率 > 0%）。
- `pro-memory doctor` 输出包含 `host_coverage` 检查项：模拟“已安装但近 7 天 Wake 有会话、注入 0 次”时稳定返回 `warn`，正常覆盖时返回 `ok`。

## 回滚方案

- 代码侧通过 `git checkout -- internal/hook internal/doctor internal/collector internal/store docs` 回滚。
- 宿主配置侧使用 `installer.go` 自动生成的备份文件还原 `~/.codex/hooks.json`；如涉及 `~/.codex/config.toml` 调整，改动前先留备份以便一键恢复。

## 当前状态

`[done]` — 两个阶段已全部实施并通过验证：
- **直接根因（实测复现）**：本机 `~/.codex/config.toml` 三条 `[hooks.state]` 的 `trusted_hash` 仍对应旧反斜杠命令（及 `UserPromptSubmit` 旧 3s 超时），在 Codex `0.177.3`（CLI）/ `0.177.4`（Codeg ACP）/ `0.178.0-alpha.5`（桌面端）中 `trustStatus` 全为 `modified` 导致静默跳过；隔离复现并经用户授权更新三条哈希后，三端均恢复 `trusted` 并触发三事件。
- **附加修复**：复现并修复 Windows 可执行文件路径含空格时缺 PowerShell `&` 调用符导致三事件落空的问题（无空格路径保持字节一致以免破坏既有信任）；支持绝对路径 `CODEX_HOME`；非法/空 Codex stdin JSON 严格 fail-open；`doctor` 改为只读打开 `state.db` 并缓存同目录临时路径判定（30 次实测 `host_coverage` 中位耗时 ~13ms，最慢 15ms）。
- **验证依据**：根模块 `go vet ./...` 与 `go test -timeout 60s ./...`、GUI 子模块 `go vet ./...` 与 `go test -timeout 60s ./...` 全部通过；隔离构建实测 `pro-memory doctor` 正常输出 `host_coverage`（`claude=94/94, codex=1/100, antigravity=23/24`）且 Codex 信任诊断无告警。
