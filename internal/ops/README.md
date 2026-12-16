# internal/ops

CLI 子命令和图形界面门面（`pkg/app`）共用的操作。代码原先写在 `cmd/pro-memory/` 的命令函数里，原样搬到这里，CLI 改为调用这些函数，行为和输出不变。

| 文件 | 作用 |
| --- | --- |
| `facts.go` | `AddFact`（写入手动记忆并刷新对应笔记）、`Forget`（打删除墓碑）、`Verify`（复核并续期过期计划）、`ExactSearch`（字面检索与分页） |
| `edit.go` | `EditFact`（取代式编辑，刷新新旧两个归属的笔记）、`RestoreFact`（从遗忘恢复）、`VerifyFacts` / `ForgetFacts` / `RestoreFacts`（整批一个事务，每个作用域只刷新一次笔记或导出） |
| `syncjobs.go` | `DropPausedSyncJob`（按 ID 丢弃一批挂起批次，拒绝排队中的批次，写 `sync.log` 的 `job_dropped` 审计记录，队列清空时清除过期的最近错误） |
| `projects.go` | `ResolveOrRegister`、`ApplyProjectEdit`（改角色 / 场域 / 状态 / 别名 / 简介 / 父项目，由 `store.UpsertProjectRecord` 落库）、`ScanProjects`（传 `nil` store 即干跑）、`BootstrapProject`、`RepoEnable` |

调用方：`cmd/pro-memory/main.go`、`cmd/pro-memory/projects_cmd.go`、`pkg/app`。测试覆盖在 `cmd/pro-memory` 的命令测试、`pkg/app/service_test.go` 和 `pkg/app/facts_query_test.go`。
