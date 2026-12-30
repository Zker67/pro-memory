# internal/ops

CLI、图形界面（`pkg/app`）和共享记忆审核（`internal/shared`）共用的操作。审核入口先在事务里核对来源、授权和事实版本，提交后再刷新对应档案。

| 文件 | 作用 |
| --- | --- |
| `facts.go` | `AddFact`（写入手动记忆并刷新对应笔记）、`Forget`（打删除墓碑）、`Verify`（复核并续期过期计划）、`ExactSearch`（字面检索与分页） |
| `edit.go` | `EditFact` 保留取代链，`RestoreFact` 恢复遗忘条目。`RefreshFactChanges` 接收提交前后的事实，按归属刷新档案和项目导出。编辑全局事实时只更正已展示的行，移回项目时保留项目静态笔记。 |
| `merge.go` | `MergeFacts` 仅合并归属相同的事实，避免用项目例外覆盖全局偏好。`SplitFact` 保留原作用域。 |
| `syncjobs.go` | `DropPausedSyncJob`（按 ID 丢弃一批挂起批次，拒绝排队中的批次，写 `sync.log` 的 `job_dropped` 审计记录，队列清空时清除过期的最近错误） |
| `projects.go` | `ResolveOrRegister`、`ApplyProjectEdit`（改角色 / 场域 / 状态 / 别名 / 简介 / 父项目，由 `store.UpsertProjectRecord` 落库）、`ScanProjects`（传 `nil` store 即干跑）、`BootstrapProject`、`RepoEnable` |

档案回归用例见 [profile_test.go](./profile_test.go) 和 [forget_test.go](./forget_test.go)。跨客户端更正、遗忘和历史依据校验见 [共享记忆测试](../shared/service_test.go)。
