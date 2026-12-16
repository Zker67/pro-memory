# 阶段 01：同步锁 PID 存活校验与空闲等待礼貌让锁 `[done]`

## 目标

修复 `sync.lock` 两处真实摩擦：
1. 进程异常退出后不再死锁 15 分钟——通过校验锁文件内 PID 存活即时回收孤儿锁；
2. 后台 `sync --background --wait-idle` 在空闲等待期间不再拦住用户手动执行的前台 `pro-memory sync` / `pro-memory sync --retry-failed`。

## 不变量

- 绝不破坏同一时刻最多 1 个同步进程写库/调 LLM 的互斥保证。
- 前台抢占仅针对处于 `waiting`（空闲防抖等待中）的后台进程；若后台进程正处于 `running`（实际执行同步批次中），前台命令仍返回清晰提示（例如 `sync is actively running (pid=...)`）而不强杀。
- 跨平台可编译（Windows 与 Unix/macOS 均通过 `go vet` / `go test`）。

## 涉及文件或模块

- `internal/syncer/lock.go`（解析锁文件 `pid=`/`time=`/`state=`、`SetState`、`ReadLockInfo`、死锁即时回收、前台让锁请求）
- `internal/syncer/pid_windows.go`、`internal/syncer/pid_unix.go`（新增平台特定 `isProcessAlive(pid int) bool`）
- `internal/syncer/wait.go`（`IdleWaitOptions` 新增 `ShouldYield func() bool`，收到让锁信号时提前返回 `"preempted"`，避免再多等 10s 轮询间隔）
- `cmd/pro-memory/main.go`（`cmdSync` 在进入 `WaitForIdle` 前 `lock.SetState("waiting")`、进入实际批次处理前 `lock.SetState("running")`；收到 `"preempted"` 后立即释放锁退出；前台 `AcquireLock` 支持优雅请求让锁并在 ≤ 2.5s 内短轮询重试拿锁）
- `internal/syncer/lock_test.go`、`internal/syncer/wait_test.go`

## 具体步骤

1. **实现跨平台 PID 存活检测**
   - `pid_windows.go`：调用 `golang.org/x/sys/windows` 或 `syscall`（`OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))` + `GetExitCodeProcess` 判断是否为 `STILL_ACTIVE` = 259；若 `ERROR_ACCESS_DENIED` 则保守视为存活）。
   - `pid_unix.go`：调用 `syscall.Kill(pid, 0)`（返回 `nil` 或 `EPERM` 视为存活，`ESRCH` 视为已退出）。
   - 修改 `lock.go` 的 `IsLocked` 与 `AcquireLock`：当 `sync.lock` 存在时，先读取 `pid=`；若 `pid > 0 && !isProcessAlive(pid)`，立即视为孤儿锁（`IsLocked` 返回 `false`，`AcquireLock` 删除后原子重创），不再傻等 `staleLockMaxAge`（15m 仍作为兜底防损坏文件）。
2. **引入锁状态（`waiting` / `running`）与前台礼貌让锁**
   - 锁文件内容格式扩展为纯文本键值行：`pid=<pid>\ntime=<ts>\nstate=<waiting|running>\n`（向后兼容旧版无 `state` 行的锁文件，缺省按 `running` 处理）。
   - 新增 `Lock.SetState(state string) error`（原地原子写/覆写并更新 mtime）与 `RequestPreempt(homeDir string)`（创建轻量标记文件 `~/.pro-memory/sync.preempt`）。
   - `WaitForIdle` 增加 `ShouldYield func() bool` 并在轮询步长缩至 ≤ 250ms–500ms 级别检查（或每 500ms 检查一次 `ShouldYield`、每 10s 调一次 `OnTick` 刷新 `lock.Touch()`），一旦检测到 `sync.preempt` 存在，立刻返回 `"preempted"`，`cmdSync` 立即退出并由 `defer lock.Release()` 释放锁。
   - 前台 `cmdSync`（`!*background`）调用 `AcquireLockForForeground(homeDir, 2500*time.Millisecond)`：
     - 若发现当前锁属于存活进程且 `state == "waiting"`，写入 `sync.preempt` 并以 150ms 间隔轮询最多 2.5 秒等待后台释放锁，成功拿锁后顺手清理 `sync.preempt`；
     - 若当前锁 `state == "running"` 或 2.5 秒后仍未释放，清理 `sync.preempt` 并返回明确错误（带当前持有者 `pid` 与 `state`）。
3. **补全单元测试与回归验证**
   - `lock_test.go`：覆盖① 死 PID 锁（mtime 为刚刚）可立即回收；② 存活 PID 锁不可误删；③ `state=waiting` 时前台让锁并成功接管；④ `state=running` 时前台不被误抢占且返回清晰状态。
   - `wait_test.go`：覆盖 `ShouldYield` 返回 `true` 时 `WaitForIdle` 立即返回 `"preempted"`。

## 验收标准

- `go test -v -timeout 60s ./internal/syncer/... ./cmd/pro-memory/...` 全绿。
- 实机复测：
  - 写入一个不存在 PID 的新鲜 `sync.lock`，`pro-memory sync` 立即回收并正常执行；
  - 后台运行 `pro-memory sync --background --wait-idle` 期间，前台执行 `pro-memory sync --retry-failed` 能在 ≤ 2 秒内平滑接管而非报 `background sync already running`。

## 失败分支与回滚点

- 若极端竞态下两个前台进程同时触发 `sync.preempt`，`O_CREATE|O_EXCL` 仍保证最终只有一个进程拿到锁，另一个干净返回 `ErrAlreadyRunning`。
- 回滚仅需还原 `internal/syncer/` 与 `cmd/pro-memory/main.go` 的锁调用部分。
