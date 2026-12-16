# 阶段 1：引擎与门面补齐（为列表、详情和整理提供数据）

- **状态**：`[done]`：已实施，自动检查通过，见 [09-implementation-report.md](./09-implementation-report.md)
- **涉及**：`internal/store`、`internal/ops`、`internal/tidy`、`pkg/app`、`cmd/pro-memory`、`README.md`、`docs/operations.md`

## 目标

三栏界面需要的数据，现在的门面给不出来：

- 「全部记忆」要跨作用域分页，现在的 `Facts(FactFilter)` 一次只能查一个作用域。
- 左栏每一项都要计数。
- 详情要能编辑、能看历史；回收站要能恢复。
- 整理页要能批量处理，被忽略的发现不能反复出现。

本阶段只做引擎和门面，不动界面。所有新能力都通过 `internal/ops` 实现，CLI 和 GUI 共用。

## 实现清单

### 1. 跨作用域查询：`QueryFacts` 和 `NavCounts`

`pkg/app/memories.go` 新增：

```go
type FactQuery struct {
    View       string   // all | recall | trash（开场文档不在这里，由 GUI 单独置顶）
    Projects   []string // 空 = 所有作用域；GlobalKey 表示全局
    Realm      string   // "" 不限；按 projects.realm 过滤，全局事实不属于任何 realm
    Categories []string
    Flags      []string // expired | low_adoption | never_recalled | verified_recently
    Text       string   // 字面子串，语义同 ExactSearch（大小写不敏感，匹配 ID、标签和正文）
    Sort       string   // updated | created | recalled | used | adoption | length | deleted | relevance
    Asc        bool
    Offset     int
    Limit      int      // 默认 200，最大 1000
}
type FactPage struct {
    Facts   []Fact
    Total   int
    HasMore bool
}
func (s *Service) QueryFacts(ctx context.Context, q FactQuery) (FactPage, error)

type NavCounts struct {
    All, Recall, Trash      int
    ByProject               map[string]int // 键为项目 key 或 GlobalKey，随当前 View 变化
    ByCategory              map[string]int
    Expired, LowAdoption    int
}
func (s *Service) NavCounts(ctx context.Context, q FactQuery) (NavCounts, error) // 忽略 Offset/Limit/Sort
```

- `internal/store` 新增 `QueryFacts` / `CountFacts`：一条参数化 SQL，`WHERE` 按条件拼接，参数全部走占位符；排序字段用白名单映射，不能拼接用户输入。
- `View`：`all` 和 `recall` 取 `status='active'`；`trash` 取 `status='deleted' AND deleted_at >= now - tombstone_days`；`superseded` 不进任何视图，只在取代链里出现。
- `relevance` 排序只在 `Text` 非空时可用，复用 `exact_search.go` 的分层排序。
- 「低采纳」沿用 `tidy.LowAdoptionMinRecalls`（注入 ≥5 次、采纳 0 次）。
- `realm` 过滤遵守现有的 `realm` 硬隔离规则：GUI 是本机管理界面，默认可以看到所有 realm，但筛选结果不能混入其他 realm 的项目。

### 2. 编辑：`EditFact`（取代式）

```go
type FactEdit struct {
    Content    *string
    Category   *string
    Tags       *string
    ProjectKey *string // 改归属；GlobalKey 表示移到全局
}
func (s *Service) EditFact(id string, e FactEdit) (Fact, error)
```

`internal/ops/facts.go` 新增 `EditFact`：

- **只改分类或标签**：原行就地更新，刷新 `updated_at`；`planned` 分类的有效期按 `PlannedExpiry` 重新计算。
- **改了正文或归属**：在同一个事务里新建一行，再调用 `SupersedeFact(old, new)`。新行继承 `created_at` 以外的统计字段（`recalled_count`、`used_count`、`last_recalled_at`、`verified_at`），`source` 记为 `manual_edit`；旧行变为 `superseded`，`superseded_by` 指向新行。
- **新正文命中墓碑**（`FindMatchingTombstone`）：返回 `ErrTombstoned{ID}`，由界面询问「恢复那条」还是「仍然保存」；选「仍然保存」时调用 `ClearTombstones` 后再写。
- **新正文和同作用域里另一条活跃事实相同**：返回 `ErrDuplicate{ID}`，界面提示并跳到那一条。
- 内容为空，或超过 `tidy.TooLongRunes`（240 字），都直接报错；超长时界面引导拆分。
- 写完以后，按新旧两个归属分别调用 `SyncMarkdownFromFacts`；仓库模式（repo）的项目会顺带导出。

### 3. 恢复与取代链

```go
func (s *Service) RestoreFact(id string) (Fact, error)    // deleted → active
func (s *Service) FactLineage(id string) ([]Fact, error)  // 从最早到最新，包含自身
```

- `RestoreFact`：`status='active'`，`deleted_at=0`，用 `NormalizeContentHash` 恢复 `content_hash`（遗忘时可能已被 `ClearTombstones` 清空），然后刷新所属作用域的笔记。如果同作用域已经有一条相同内容的活跃事实，返回 `ErrDuplicate{ID}`。
- `FactLineage`：向前用 `WHERE superseded_by = ?` 递归查找，向后沿 `superseded_by` 查找，深度上限 50，防止数据成环。

### 4. 批量

```go
func (s *Service) VerifyFacts(ids []string) ([]Fact, error)
func (s *Service) ForgetFacts(ids []string) ([]Fact, error)
func (s *Service) RestoreFacts(ids []string) ([]Fact, error)
```

- 一个事务完成；每个受影响的作用域只刷新一次笔记和导出（和 `ops.Forget` 现在按项目去重的写法一致）。
- 只接受完整 ID，不接受前缀，避免批量误伤。

### 5. 体检忽略（Schema v8）

- 新表：

  ```sql
  hygiene_dismissals(
      fingerprint  TEXT PRIMARY KEY,
      kind         TEXT NOT NULL,
      dismissed_at INTEGER NOT NULL,
      until        INTEGER NOT NULL  -- 0 表示永久
  )
  ```

  `currentSchemaVersion` 从 7 升到 8，在 `initSchema` 里幂等建表。
- 指纹 = `kind` + 涉及事实 ID 排序后的列表 + 各自的 `content_hash`。任何一条被编辑后，指纹自然失效，发现会重新出现。
- `tidy.Report` 增加 `Dismissed int`；`Inspect` 默认过滤掉已忽略的发现。CLI `pro-memory tidy --hygiene` 增加 `--include-dismissed`。
- 门面新增：

  ```go
  func (s *Service) DismissFinding(fp, kind string, days int) error
  func (s *Service) UndismissFinding(fp string) error
  func FindingFingerprint(kind string, facts []FactRef) string
  ```

- 「低采纳」的忽略默认 90 天，其余类型默认永久。

### 6. CLI 对齐

- `pro-memory edit <id> [--content ...] [--category ...] [--tags ...] [--project <key|global>]`：调用 `ops.EditFact`，输出新行 ID。命中墓碑或重复时以非零退出码报错，并给出对应的 ID。
- `pro-memory restore <id>`：调用 `ops.RestoreFact`。
- 更新 `README.md` 的命令表和 `docs/operations.md`。

## 测试（真实 SQLite，临时数据目录）

- `QueryFacts`：每种 `View`、项目和 `realm` 组合、分类、`Flags`、字面子串、每种排序和方向、分页边界（`Offset` 超出总数）、空库。
- `NavCounts`：和 `QueryFacts` 的 `Total` 交叉核对。
- `EditFact`：只改元数据（就地更新）、改正文（取代并继承统计）、改归属（两边的笔记都被刷新）、命中墓碑、重复、空内容、超长、并发编辑同一条（第二次应当报错：旧行已不是活跃状态）。
- `RestoreFact`：正常恢复、已超过墓碑期、重复冲突。
- `FactLineage`：三代链、两条分支合并（整理时的多对一）、人为造出的环。
- 批量：部分 ID 不存在时整体回滚；笔记刷新次数等于作用域数。
- 忽略：忽略后 `Inspect` 不再报告；编辑涉及的事实后指纹失效，发现重新出现；到期后自动恢复。
- 迁移：v7 库打开后变成 v8，事实数据的字节完全不变；v8 库再打开一次，幂等。
- CLI：`edit` / `restore` 的退出码和输出。

## 成功标准

上面的测试全部通过；`go vet ./...`、`gofmt` 干净；根模块 `go.mod` 没有新增依赖。

## 失败分支和回滚点

- 旧版二进制打开 v8 库：开工时先查 `initSchema` 遇到更高版本时会怎么做。如果会报错或降级重建，就改为「容忍更高版本」，并在 `docs/` 里写明；回滚时 `DROP TABLE hygiene_dismissals; PRAGMA user_version = 7;`。
- 如果取代式编辑和后台整理（`Consolidator`）同时写同一条，以事务冲突时的报错为准，界面提示刷新后重试，不做合并。

## 待确认问题

- **原本就存在的隐患，请用户拍板**：`SyncMarkdownFromFacts` 会在增删改事实后用事实重新生成 `notes.md` / `profile.md`，覆盖用户在笔记里的手改（快照可以找回）。阶段 4 的事实编辑和批量操作会更频繁地触发它。计划**默认的处理**：笔记详情上加「自动生成」标签，悬停显示「增删改事实或整理后会重新生成，手改内容进快照」；行为本身不改。如果用户希望手改的笔记不被覆盖，需要另起一份计划，改的是笔记的生成策略。
