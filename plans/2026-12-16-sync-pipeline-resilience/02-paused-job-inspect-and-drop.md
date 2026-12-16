# 阶段 02：挂起批次查看与丢弃出口（CLI + GUI）`[done]`

## 目标

为因单条 `content_rejection` 或反复失败而置为 `paused`（`retry_at = -1`）的同步批次提供合法、可审计的查看与丢弃出口（覆盖 CLI 与 GUI），彻底消除只能手改 SQLite 才能消掉 `doctor` 黄灯的死胡同。

## 不变量

- 丢弃操作必须显式指定 `job_id`（拒绝隐式全清），且默认仅允许丢弃已挂起（`retry_at < 0`）的批次，防止误删正常排队中的新批次。
- 所有展示给用户的消息预览必须先经 `redact.Sanitize` 脱敏并截断，不泄露凭据。
- 每次丢弃都必须向 `sync.log` 写入一条 `kind="job_dropped"` 审计记录（含 `job_id`、来源、项目、消息数）。

## 涉及文件或模块

- `internal/store/inbox.go`、`internal/store/inbox_test.go`（扩展 `SyncJobInfo` 增加脱敏预览字段 `Preview`、`CursorID`；新增 `GetSyncJob(id)` 与 `DropPausedSyncJob(id)`）
- `pkg/app/queues.go`（暴露 `DropPausedSyncJob(id int64) error`，内部写入 `sync.log` 审计）
- `cmd/pro-memory/main.go`（`cmdSync` 新增 `--list-paused` 与 `--drop-paused <job-id>` 标志，与 `--retry-failed` / `--background` 互斥校验）
- `cmd/pro-memory/sync_test.go`（新增 `--list-paused` 与 `--drop-paused` 集成测试）
- `gui/views/tidy/sync.go`、`gui/views/tidy/tidy_test.go`（在 `jobDetail` 展示脱敏消息摘要与来源游标；对 `j.Paused == true` 新增「丢弃此批」确认按钮并刷新挂起数与状态）
- `docs/api.md`、`docs/operations.md`、`skills/pro-memory/SKILL.md`

## 具体步骤

1. **存储层与 `pkg/app` 能力补全**
   - 在 `internal/store/inbox.go` 的 `SyncJobInfo` 增加：
     - `Preview string`（首条消息经 `redact.Sanitize` 脱敏并压缩空白、截断至 ≤ 200 字符）；
     - `CursorID int64`（首条消息游标，便于追溯原始 Wake/Hook 记录）。
   - 在 `internal/store/sync_jobs.go`（或 `inbox.go`）新增 `DropPausedSyncJob(id int64) (SyncJobInfo, error)`：
     - 查询该 `id`，不存在则返回明确错误；若 `retry_at >= 0`（非挂起状态）则拒绝并返回错误提示“批次未挂起，拒绝丢弃”；
     - 调用 `FinishSyncJob(id)` 删除并返回被丢弃的 `SyncJobInfo` 元数据供上层记审计日志。
   - 在 `pkg/app/queues.go` 新增 `DropPausedSyncJob(id int64) error`：执行丢弃并在 `sync.log` 追加一条 `level="info", kind="job_dropped"` 记录；同时若丢弃后 `PausedSyncJobs == 0` 且 `PendingSyncJobs == 0`，清理过期的 `last_sync_error` 水位避免 `doctor` 残留旧错。
2. **CLI 命令接入（`cmd/pro-memory/main.go`）**
   - 在 `cmdSync` 新增：
     - `--list-paused`（只读，不抢同步锁）：列出所有挂起批次的 `ID`、`Source`、`Projects`、`Messages`、`Failures`、`CursorID` 与脱敏 `Preview`（支持无挂起时输出清晰空提示）；
     - `--drop-paused <id>`（整型 `int64`，默认 0）：仅在传入正整数 ID 时触发，调用 `DropPausedSyncJob(id)` 并写 `sync.log`，打印被丢弃批次摘要（`--list-paused` / `--drop-paused` 与 `--background`、`--retry-failed`、`--bootstrap` 互斥，参数冲突时清晰报错）。
3. **GUI 审校台接入（`gui/views/tidy/sync.go`）**
   - 在 `jobDetail(j app.SyncJobInfo)` 顶栏操作区：当 `j.Paused == true` 时，在「恢复挂起」旁增加次级危险按钮「丢弃此批」（带简明确认提示，避免误点）。
   - 在 `jobDetail` 正文区展示 `j.Preview`（脱敏摘要，可复制）与 `j.CursorID`，让用户不用翻日志就能判断这条消息是否值得保留或可直接丢弃。
   - 丢弃成功后通过 `kit.Done` 提示并刷新整理页列表与顶栏待处理计数。
   - 在 `kindNames` 映射表补充 `"job_dropped": "已手动丢弃"`。
4. **测试与验证**
   - 根模块测试覆盖：`DropPausedSyncJob` 成功丢弃 paused job、拒绝丢弃非 paused job、写入 `sync.log`、`--list-paused` 输出脱敏预览、丢弃后 `doctor` `sync_pipeline` 恢复 `ok`。
   - GUI 模块 `gui/views/tidy/tidy_test.go` 补充挂起批次摘要展示与丢弃动作测试。

## 验收标准

- `go test -v -timeout 60s ./internal/store/... ./pkg/app/... ./cmd/pro-memory/...` 全绿。
- `cd gui && go vet ./... && go test -timeout 60s ./...` 全绿。
- CLI 实测 `pro-memory sync --list-paused` 与 `pro-memory sync --drop-paused <id>` 行为符合预期，且无未脱敏密钥输出。

## 失败分支与回滚点

- 若传入不存在或非 `paused` 的 `job_id`，命令返回非零退出码与清晰中文/英文提示，不修改数据库。
- 回滚仅涉及新增方法、CLI flags 与 GUI 按钮，不影响现有同步执行路径。
