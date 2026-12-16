# 同步管道健壮性修复（锁校验让锁 + 挂起丢弃 + 工具壳清洗）`[done]`

## 背景与目标

基于 2026-12-16 对同步流水线的代码审计与实机排障，确认当前最新代码中仍存在 3 项直接影响可用性与整理质量的工程缺陷：

1. **同步锁不校验 PID 存活，且 `--wait-idle` 持续占锁拦住前台命令**：
   - `internal/syncer/lock.go` 写了 `pid=` 却只判 `mtime < 15m`，进程异常退出后死锁 15 分钟；
   - `cmd/pro-memory/main.go` 的后台 `--wait-idle` 每 10 秒 `Touch()` 续租，连续对话期间持续占锁，导致前台 `pro-memory sync --retry-failed` 长期被 `background sync already running` 阻拦。
2. **单条 `content_rejection` 挂起批次在 CLI 与 GUI 均无丢弃出口**：
   - `cmd/pro-memory/sync_worker.go` 将单条审稿拒收置 `retry_at = -1` 永久挂起，而 CLI 与 GUI 均只有 `retry` 按钮/参数，遇固定触发审核的内容只能永久挂 `warn`。
3. **`internal/collector/filter.go` 仍有两类 Wake 工具调用壳漏滤**：
   - 实测 `sync_jobs` 中仍混入无前导空格的 `Bash ego-browser ...` 以及跟在自然语言下一行的 `exec // @exec: ...`、`Bash sed -n ...`，拉高整理耗时与上游审核误杀率。

本计划目标：逐一根因修复上述 3 项同步/采集缺陷，全部补齐回归测试并通过根模块与 `gui/` 子模块全量验证。

## 范围与非目标

**包含**：
- 阶段 01：`internal/syncer/`（锁文件 PID 存活探测、`waiting/running` 状态、前台优雅抢占空闲等待进程）与 `cmd/pro-memory/main.go` 接入。
- 阶段 02：`internal/store/inbox.go`、`pkg/app/queues.go`、`cmd/pro-memory/main.go`、`gui/views/tidy/sync.go`（CLI `--list-paused` / `--drop-paused <id>` 与 GUI 挂起批次预览/丢弃）。
- 阶段 03：`internal/collector/filter.go` 与 `filter_test.go`（无前导空格工具调用行识别 + assistant 尾部工具调用块按行剥离）。
- 同步更新 `docs/api.md`、`docs/operations.md`。

**不包含**：
- 不涉及上游 LLM 渠道选型或备选模型 fallback（用户已明确本次不纳入）。
- 不涉及 Codex Hook 覆盖率与 `doctor` 覆盖率审计（归属 Codex 覆盖率计划）。
- 不涉及 Hub 轻静态头与提炼 Prompt / `planned` TTL（归属 Hub 轻静态头与提炼收紧计划）。

## 当前事实与不变量

1. **当前代码触点**：
   - `internal/syncer/lock.go`（L11–L75）、`internal/syncer/wait.go`（L22–L94）、`cmd/pro-memory/main.go`（L747–L962）。
   - `internal/store/sync_jobs.go`（已有 `FinishSyncJob(id)`）、`internal/store/inbox.go`（已有 `ListSyncJobs`）、`pkg/app/queues.go`、`gui/views/tidy/sync.go`（`jobDetail` L86–L116）。
   - `internal/collector/filter.go`（`isWakePureToolCall` L65–L102、`PrepareForConsolidation` L118–L159）。
2. **核心不变量**：
   - 任何时刻只能有 **1 个** 活跃写库同步进程执行 LLM 提炼与 DB 写入；前台抢占仅允许打断处于 `waiting`（尚未开始实际写库/LLM 调用）的后台进程，绝不强杀正在 `running` 的进程。
   - 丢弃挂起批次必须脱敏展示、显式指定 ID（或 GUI 二次确认），并在 `sync.log` 留存审计记录，绝不静默丢弃正常排队中的批次。
   - `filter.go` 剥离工具调用块时必须保留前置自然语言决策与短句纠偏（3 字中文规则与 `send_message_to_user_async` 不退化）。

## 并行协作边界

本计划可与以下两份计划并行分派给不同 Agent 执行：
- [Codex Hook 0 覆盖率排查修复与 `doctor` 真实覆盖率审计](../2026-12-16-codex-hook-and-coverage-audit/00-overview.md)
- [Hub 轻静态头与首轮子项目挂载 + 提炼写入收紧](../2026-12-16-hub-light-header-and-distill-tightening/00-overview.md)

**共享文件提醒**：
- 本计划主要独占 `internal/syncer/`、`internal/collector/filter.go`、`internal/store/inbox.go`、`cmd/pro-memory/main.go`、`pkg/app/queues.go`、`gui/views/tidy/sync.go`，与另两份计划几乎零文件冲突。

## 阶段索引

| 阶段 | 文档 | 状态 | 核心交付 |
| --- | --- | --- | --- |
| 01 | [同步锁 PID 存活校验与空闲等待礼貌让锁](./01-sync-lock-pid-and-idle-preempt.md) | `[done]` | 死进程锁秒级回收；前台 `sync` 可优雅接管处于 `waiting` 的 `--wait-idle` 后台进程 |
| 02 | [挂起批次查看与丢弃出口（CLI + GUI）](./02-paused-job-inspect-and-drop.md) | `[done]` | 新增 `--list-paused` / `--drop-paused <id>` 与 GUI 摘要预览 + 丢弃确认按钮 |
| 03 | [Wake 采集器工具调用壳清洗补全](./03-wake-tool-shell-filter.md) | `[done]` | 过滤无前导空格 `Bash ...` 与 assistant 尾部内嵌工具调用块并补全回归测试 |

## 验证标准

- 根模块：`go vet ./...` 与 `go test -v -timeout 60s ./...` 全绿。
- GUI 子模块：`cd gui && go vet ./... && go test -timeout 60s ./...` 全绿。
- 实机复测：
  1. 模拟死进程 `sync.lock`（写入不存在 PID、mtime 为当前时间），立即运行 `pro-memory sync --dry-run` / `sync` 可秒级回收不报已运行；启动后台 `--wait-idle` 后立即前台跑 `pro-memory sync`，后台礼貌退出、前台顺利接管；
  2. 构造挂起批次，验证 `--list-paused`、`--drop-paused <id>` 及 GUI 按钮均可正常查看并清除，且 `doctor` 恢复 `ok`；
  3. 用真实截取的 `Bash ego-browser` / `exec // @exec:` / `Bash sed` 样本跑单测，确认工具代码被彻底剥离而自然语言结论完整保留。

## 回滚方案

- 3 个阶段彼此解耦，可按阶段独立回退 `internal/syncer`、`store/app/gui/main` 或 `internal/collector/filter.go`，不涉及任何破坏性 DB schema 变更。

## 当前状态

`[done]` — 2026-12-16 三个阶段全部实施：

- 根模块与 `gui/` 子模块 `go vet ./...`、`go test ./...` 全绿。
- 实机复测（临时 `PRO_MEMORY_HOME`）：不存在 PID 的新鲜 `sync.lock` 立即回收；后台 `--wait-idle` 处于 `waiting` 时前台 `sync --retry-failed` 约 0.4 秒接管、后台退出；`running` 持有者返回 `sync is actively running (pid=..., state=running)`；`--list-paused` 输出脱敏预览，`--drop-paused` 拒绝未挂起批次、丢弃挂起批次后 `doctor` 的 `sync_pipeline` 恢复 `ok`。
- 阶段 03 用本机 `wake.db` 最近 3 万条 assistant 消息只读抽样：根因是当前 Wake 格式工具调用行无缩进、纯工具消息以空行开头，旧规则只认前导空格。整条丢弃数由 21596 增至 22205，抽查未见误删自然语言。
- 实施偏差：丢弃逻辑放在 `internal/ops/syncjobs.go`，CLI 与 `pkg/app` 共用；`doctor` 挂起提示改为指向 `--list-paused` / `--drop-paused`。
- 未做：真实 `wake.db` 的 `pro-memory sync --dry-run`（会调用真实整理模型，留给用户按需执行）；桌面工作台「丢弃此批…」按钮的视觉验收由用户在真机完成。
