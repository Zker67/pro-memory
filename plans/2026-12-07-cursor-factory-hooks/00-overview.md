# 2026-12-07 扩展 Hook 宿主支持：Cursor 本地 Agent 与 Factory Droid

- **状态**：`[done]`
- **关联文档**：[docs/api.md](../../docs/api.md) · [README.md](../../README.md) · [Cursor Hooks 官方文档](https://cursor.com/docs/agent/hooks) · [Factory Droid Hooks 官方文档](https://docs.factory.ai/cli/configuration/hooks-reference)

## 1. 目标

将 `pro-memory` 的本地多宿主 Hook 支持从 4 个扩展到 **6 个**，新增：
1. **`cursor`**（Cursor 本地 Agent）：采用「提交时选卡暂存（`beforeSubmitPrompt`）+ 首次工具返回原子领取交付（`postToolUse` / `postToolUseFailure`）+ 回合结束清理并触发整理（`stop`）」，开场通过 `sessionStart` 返回 `additional_context`。
2. **`factory`**（Factory Droid）：采用原生逐轮注入（`SessionStart` / `UserPromptSubmit` / `Stop`），合并迁移旧版 `~/.factory/hooks/hooks.json`。

## 2. 核心设计不变量

1. **保留已有 Prompt Cache 硬化优化**：`SessionStart` 维持尾部 `sha256` 摘要与整理器代码层无实质变更防覆写守门。
2. **Cursor 选卡与交付严格分离、原子领取**：
   - 新增 SQLite `pending_deliveries` 表（`PRAGMA user_version = 4`，向后兼容）；
   - `beforeSubmitPrompt` 仅暂存（带 TTL 过期时间），绝不写入 `inject_state.injected_fact_ids`，且始终返回 `{"continue": true}` 放行；
   - `postToolUse` / `postToolUseFailure` 在单事务 `BEGIN IMMEDIATE` 中原子领取、删除暂存记录并记入 `injected_fact_ids`，确保并行工具只交付一次；
   - `stop` 清理本轮未交付暂存记录但不记已注入，纯问答未交付的事实后续仍可重新入选；
   - 缺少 `conversation_id` 或 `generation_id` 时跳过动态暂存/交付；项目定位优先取 `workspace_roots[0]`，避免把 `~/.cursor/` 当项目根。
3. **Hook 采集源不依赖 `Stop` 带原文**：Cursor（`beforeSubmitPrompt`）与 Factory（`UserPromptSubmit`）在提交事件即按去重规则入队一次。
4. **精细安装与卸载**：
   - 安装状态按宿主实际事件结构 + 跨平台正则（兼容 `.exe` 与带空格引号路径）判断；
   - 卸载与去重仅移除 `pro-memory` 命令条目，完整保留同 matcher 组内的第三方 Hook；
   - Factory 若仅存在旧版 `~/.factory/hooks/hooks.json`，合并保留全部旧 Hook 到新版 `~/.factory/hooks.json`。

## 3. 实现清单

- `internal/store/store.go`：升级 schema v4，新增 `pending_deliveries` 表及 `StagePendingDelivery`、`ClaimPendingDelivery`、`ClearPendingDelivery`、`EnqueueCaptureOnce`。
- `internal/hook/runtime.go`：新增 `HostCursor`、`HostFactory`、`EventToolResult`，适配 `workspace_roots`、`conversation_id`、`generation_id`，实现 Cursor 两段式选卡/原子交付与 Factory 原生注入。
- `internal/hook/installer.go`：支持 6 宿主安装/卸载/状态检测、Factory 旧版配置合并、细粒度保留第三方 Hook 及可隔离目录测试入口。
- `cmd/pro-memory/main.go`：更新 `hook` / `hooks` 标志说明与帮助信息。
- 测试与文档：新增 Cursor/Factory 端到端及并发/安装器隔离测试；同步 `README.md`、`docs/api.md`、`skills/pro-memory/SKILL.md`。

## 4. 验收标准

1. Cursor：开场笔记按 `workspace_roots` 正确加载；首次工具成功/失败原子交付卡片；并行工具仅交付一次；纯问答/并行会话/异常退出不串轮、不串会话、未交付不误标已注入。
2. Factory：无工具问答在 `UserPromptSubmit` 即收到卡片；`Stop` 触发整理且 Hook 采集不丢消息；旧版 `~/.factory/hooks/hooks.json` 第三方 Hook 完整保留。
3. 安装器与回归：隔离目录覆盖 Windows 带空格路径、重复安装幂等、状态识别、卸载保留第三方 Hook，原有 4 宿主全量测试通过。
4. `go vet ./...`、`go test -count=1 -timeout 60s ./...`、`go build` 全通过。

## 5. 回滚说明

`pending_deliveries` 为独立增量表，不影响既有表结构；可通过 `pro-memory hooks uninstall --host cursor` / `--host factory` 或还原 `.bak` 备份快速回滚配置。
