# 阶段 01：Codex Hook 0 触发根因定位与修复 `[done]`

## 目标

查明近 7 天 110 个 Codex 主会话全部未触发 `pro-memory hook` 的确切根因，完成代码/安装器/诊断提示修复，并在本机真实 Codex 会话中验证注入生效。

## 不变量

- 不破坏其他 5 个宿主（`claude`、`antigravity`、`gemini`、`cursor`、`factory`）现有 Hook 配置与运行时行为。
- Hook 超时或异常一律 fail-open 返回 `{}`，不阻塞 Codex 启动或发消息。
- 任何对用户本机 `~/.codex/hooks.json` 或 `~/.codex/config.toml` 的改动前，先预览差异或提供明确操作说明。

## 涉及文件或模块

- `internal/hook/installer.go`（`HostCodex` 的 `planInstall`、`StatusAtHome`、`inspectHostInstalled`）
- `internal/hook/runtime.go`（`IncomingPayload` 字段映射、`formatOutput`、`maybeWriteHookTrace`）
- `internal/hook/runtime_test.go`、`internal/hook/cursor_factory_test.go`（新增 Codex 回归测试）
- `docs/api.md`、`docs/operations.md`（补充 Codex Windows Hook 生效条件与排障步骤）

## 具体步骤

1. **实证复现与根因排查（先查证、不猜）**
   - 核查本机 Codex CLI 版本与官方文档/帮助（重点确认 Codex 在 Windows 上 `hooks.json` 的路径、命令执行方式、是否需要 `matcher` 字段、`trusted_hash` 计算规则）。
   - 核对 `~/.codex/config.toml` 第 182–195 行中 3 条 `trusted_hash` 与当前 `~/.codex/hooks.json` 中正斜杠命令字符串（`C:/Users/Windows/.local/bin/pro-memory.exe ...`）是否失配（例如升级 `db250c8` 改斜杠后旧哈希失效导致静默跳过）。
   - 检查本机 Codex 110 个近 7 天会话的启动来源（直接终端 `codex` vs Codeg 调起的 `codex app-server` / ACP），开启 `~/.pro-memory/hook-trace.enabled` 跑一次最小测试会话，确认：
     - 宿主到底有没有调用 `pro-memory.exe`？
     - 如果调用了，stdin JSON 字段名（如 `session_id` / `thread_id` / `cwd` / `prompt`）与 `IncomingPayload` 是否对不上，或 stdout 输出格式（`hookSpecificOutput.additionalContext` vs 其他字段）是否被 Codex 忽略？
     - 如果根本没调用，是 `trusted_hash` 过期、Windows `hooks.json` schema 差异、还是 Codex app-server 模式不跑 hooks？
2. **修复 `installer.go` 与 `runtime.go`**
   - 按步骤 1 的实证根因实施最小完整修复：
     - 若属 `hooks.json` schema / 命令转义 / `matcher` / `timeout` 问题：修正 `planInstall(HostCodex)` 与 `inspectHostInstalled(HostCodex)`；
     - 若属 `config.toml` 缺 `[features] hooks = true` 或 `trusted_hash` 失配：`StatusAtHome(HostCodex)` 显式检测并输出清晰的 `Detail` 警告（如提示需重新信任或开启 feature flag），必要时在 `hooks install --host codex` 输出明确的后续信任提示；
     - 若属 stdin/stdout 契约或 `session_id` 缺失导致未写 `inject_state`：补齐 `IncomingPayload` 兼容字段与 `formatOutput(HostCodex, ...)`，并加单元测试覆盖真实抓取的 Codex payload 样本。
   - 若实证发现某一启动路径（例如特定版本的 Codeg/ACP 模式）受 Codex 上游限制本身不触发 hooks，须在 `docs/operations.md` 与 `StatusAtHome` 中如实记录限制与可用替代方式，禁止做假绿灯。
3. **补齐测试与实机验证**
   - 在 `internal/hook/` 新增 Codex 安装、状态检查（含 `config.toml` 未开启或哈希异常场景）及真实 payload 往返测试。
   - 使用临时构建二进制或更新后的 `pro-memory.exe`，在开启 `hook-trace` 下跑一次真实 Codex 会话，验证 `hook-trace.log`、`inject_state` 和上下文注入均生效，最后关闭 `hook-trace.enabled`。

## 验收标准

- 根因有明确的一手实测证据（含命令输出或 `hook-trace.log` 样本），无猜测结论。
- `go test -v -timeout 60s ./internal/hook/...` 全绿。
- 本机至少 1 次真实 Codex 会话命中 `SessionStart` 与 `UserPromptSubmit`，并在 `state.db` 的 `inject_state` 中出现对应的 Codex `session_id`。

## 失败分支与回滚点

- 若排查证实是 Codex 上游在 Windows/ACP 模式下尚未实现 hooks 回调：停止强行 hack，保留诊断检测（在 `hooks status` 和阶段 02 的 `doctor` 中明确标出受限原因），并在文档记录上游版本与跟踪结论。
- 如调整了 `~/.codex/hooks.json` 或 `config.toml` 后影响 Codex 启动，立即从自动备份文件还原。

## 实施结果与验证依据

- **根因结论**：`~/.codex/config.toml` 三条 `trusted_hash` 仍保留旧反斜杠路径与旧 3 秒超时，导致 `trustStatus=modified` 被 Codex 静默跳过；经隔离 `codex exec` 与 ACP 对照复现并获授权更新本机三条哈希后，CLI（`0.177.3`）、Codeg ACP（`0.177.4`）与桌面端（`0.178.0-alpha.5`）均恢复 `trusted` 并实际触发三事件。
- **代码落地**：新增 [codex.go](../../internal/hook/codex.go) 与 [codex_test.go](../../internal/hook/codex_test.go)，复现 Codex `hook_hash` 算法在 `hooks status` / `doctor` / GUI 设置页暴露信任失配与配置问题；Windows 空格路径自动生成 PowerShell `& '...'`（无空格路径字节不变）；支持绝对路径 `CODEX_HOME`；`runtime.go` 对非法/空 Codex stdin 直接 fail-open。
- **测试结果**：`go vet ./...` 与 `go test -timeout 60s ./internal/hook/...` 全绿。
