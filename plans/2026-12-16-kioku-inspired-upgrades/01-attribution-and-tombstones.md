# Phase 1：召回采纳归因、删除防复活墓碑与 `planned` 时效治理

- **状态**：`[done]`（2026-12-16 实施完成，偏差见 [00-overview.md](./00-overview.md) §8）
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

1. 完成 SQLite Schema `user_version = 5 -> 6` 向后兼容升级（涵盖本计划四个阶段所需的全部增量列与索引，避免反复升版）。
2. 建立**召回采纳归因闭环**（零额外 LLM 调用）：区分一条事实“被注入过几次”与“被真正采纳过几次”，且统计更新不污染 `updated_at` 与 `.pro-memory/facts.jsonl`。
3. 建立**180 天删除防复活墓碑**：用户 `pro-memory forget` 删掉的事实不再被后台整理器反复提炼复活。
4. 建立**`planned` 默认 TTL 与事实核实时间（`verified_at`）**：防止过期的短期计划长期霸占 40 行 `notes.md` 预算，并提供 `pro-memory verify` 手动复核入口。

## 2. 上游源码参考与原文摘录

### 2.1 无偏召回采纳归因（不破坏 `updated_at`）
- **上游精确路径**：`apps/server/src/extraction/recallAttribution.ts`（`L149-L180`）
- **核心原文摘录**：
  ```ts
  // 单条批量 UPDATE 同步累加召回注入与实际采纳计数；不改动 version 与 updated_at，避免破坏待确认建议乐观锁与编辑时间
  export async function recordRecallAttribution(
    db: Db,
    injectedShortIds: readonly string[],
    usedShortIds: readonly string[],
  ): Promise<{ injected: number; used: number }> {
    ...
    await db
      .update(entries)
      .set({
        recallInjectedCount: sql`${entries.recallInjectedCount} + 1`,
        recallUsedCount: sql`${entries.recallUsedCount} + (case when ${entries.shortId} = any(${textArraySql(used)}) then 1 else 0 end)`,
        lastRecalledAt: now,
      })
      .where(...)
  }
  ```
- **零额外 LLM 成本产出 `used_short_ids`**：
  - **上游精确路径**：`apps/server/src/extraction/prompt.ts`（`L50-L56`, `L82-L93`）
  - **关键设计**：后台整理对话文本时，在 Prompt 头部附带一小段 `buildRecalledBlock`（仅列本段对话中被注入过的 `[shortId] 摘要`，上限 24 条），让本来就要执行的整理模型顺手在 JSON 中返回 `used_short_ids`（模型只需判断哪几条被对话实质采纳），**0 额外模型请求**。

### 2.2 180 天驳回防复活墓碑
- **上游精确路径**：`apps/server/src/jobs/cleanup.ts`（`L31`）与 `docs/design.md`（`L205`）
- **关键原文**：
  > `export const REJECTED_TOMBSTONE_RETENTION_DAYS = 180`
  > “已驳回建议在 30–180 天清空大文本保留轻量 `fingerprint` 墓碑防重复复活，超 180 天物理清理”

### 2.3 有效期判定与核实时间戳
- **上游精确路径**：`apps/server/src/db/schema.ts`（`entries.validTo`、`entries.verifiedAt`）与 `apps/server/src/access/scope.ts`（`L60-L63`）
- **核心原文摘录**：
  ```ts
  export function stillValidSql(at?: Date): SQL {
    const now = momentSql(at)
    return or(isNull(entries.validTo), gt(entries.validTo, now))!
  }
  ```

## 3. 涉及文件与模块

- `internal/store/store.go`：`currentSchemaVersion = 6`、`Fact` 结构体增字段、FTS5 `facts_au` 触发器收窄为 `AFTER UPDATE OF content, tags, category`、新增 `RecordRecallAttribution`、`ListRecentDeletedTombstones`、`VerifyFact`、`FindMatchingTombstone`、修改 `ForgetFact` 写入 `content_hash` / `deleted_at`。
- `internal/store/reposync.go`：确保 `facts.jsonl` 导出忽略本机统计字段（`recalled_count` / `used_count` / `last_recalled_at` 标 `json:"-"`，或仅导出 `verified_at` / `expires_at` 带 `omitempty`），避免本机召回计数污染 Git。
- `internal/store/projects.go`：随 v6 迁移预留 `projects.realm TEXT NOT NULL DEFAULT ''` 列（Phase 3 启用边界逻辑）。
- `internal/config/config.go`：`SyncConfig` 新增 `PlannedTTLDays`（默认 `30`，`0` 禁用）与 `TombstoneDays`（默认 `180`，`0` 禁用）。
- `internal/hook/runtime.go`：确认 `inject_state` 已按 `session_id` 记录本会话注入的 `injected_fact_ids`；无需增加前台 SQLite 写入负担（仅在原有 `MarkInjected` 链路中补充记录对应 `project_key` 或时间戳即可）。
- `internal/llm/consolidator.go`：
  - `ConsolidationOutput` 新增 `UsedFactIDs []string \`json:"used_fact_ids,omitempty"\``；
  - 整理 Prompt 附带 `[Recently Recalled Facts]`（上限 16 条，取自 `inject_state` 最近关联会话注入的活跃事实）与 `[Recently Deleted / Rejected Facts]`（近 `tombstone_days` 内同作用域最多 20 条删除摘要）；
  - 整理 Prompt 对 `expires_at > 0 && expires_at <= now` 的 `planned` 事实显式标注 `[EXPIRED]`，要求优先核销（`supersede` 或清理出 `notes.md`）；
  - 落库前对 `incremental_transcript` 来源的新增事实校验 `content_hash` 墓碑防复活；落库后调用 `store.RecordRecallAttribution(injectedIDs, out.UsedFactIDs)`。
- `cmd/pro-memory/main.go`：新增 `pro-memory verify <id-prefix> [--extend-days N]`，并在 `pro-memory list` / `pro-memory status` 中按需展示命中率与过期 `planned` 计数。

## 4. 具体实施步骤

1. **Schema v6 原子增量迁移（`internal/store/store.go`）**：
   - 将 `currentSchemaVersion` 升至 `6`。
   - 增量 `ALTER TABLE`（与现有 v1→v5 兼容风格一致，忽略 duplicate column）：
     - `facts`: `recalled_count INTEGER NOT NULL DEFAULT 0`、`used_count INTEGER NOT NULL DEFAULT 0`、`last_recalled_at INTEGER NOT NULL DEFAULT 0`、`verified_at INTEGER NOT NULL DEFAULT 0`、`expires_at INTEGER NOT NULL DEFAULT 0`、`content_hash TEXT NOT NULL DEFAULT ''`、`deleted_at INTEGER NOT NULL DEFAULT 0`
     - `projects`: `realm TEXT NOT NULL DEFAULT ''`
   - 重建 `facts_au` 触发器：`DROP TRIGGER IF EXISTS facts_au; CREATE TRIGGER facts_au AFTER UPDATE OF content, tags, category ON facts ...`，确保更新统计计数或 `verified_at` 时**不触发 FTS5 无谓重索引**。
   - 新增索引：`idx_facts_tombstone ON facts(scope, project_key, status, content_hash)`。
2. **实现 `RecordRecallAttribution`（`internal/store/store.go`）**：
   - 移植 Kioku `recallAttribution.ts` 逻辑：对 `injectedIDs` 去重上限 24 条，`usedIDs` 必须取与 `injectedIDs` 的交集（防模型幻觉编造未注入 ID）。
   - 单条批量 SQL 更新 `recalled_count = recalled_count + 1`、`used_count = used_count + CASE WHEN id IN (...) THEN 1 ELSE 0 END`、`last_recalled_at = ?`，**显式不更新 `updated_at`**。
3. **实现防复活墓碑（`internal/store/store.go` + `internal/llm/consolidator.go`）**：
   - 归一化内容哈希函数 `NormalizeContentHash(content string) string`：去首尾空白、折叠内部空白、小写化后取 SHA-256 前 16 字节 hex。
   - `ForgetFact` 置 `status = 'deleted'`、`deleted_at = now`、`content_hash = NormalizeContentHash(content)`。
   - `AddFact` 对 `source == "incremental_transcript"` 检查近 `tombstone_days` 内同 `(scope, project_key)` 是否存在相同 `content_hash` 且 `status = 'deleted'`，命中则跳过写入并在 `ApplySummary` 记录 `BlockedTombstones`；`source == "manual"` 允许重新添加并清除旧墓碑的 `content_hash`。
4. **实现 `planned` TTL 与 `pro-memory verify`**：
   - `AddFact` / `Consolidator` 新增 `category == "planned"` 且 `PlannedTTLDays > 0` 且未显式指定 `expires_at` 时，自动写入 `expires_at = now + PlannedTTLDays*86400`。
   - `pro-memory verify <id-prefix>` 更新 `verified_at = now`；若是 `planned` 类则顺延 `expires_at = now + extendDays*86400`。
   - `store.Search` 与 `recall.Engine` 对已过期的 `planned` 事实施加轻度降权（但不静默删除，仍可通过 `list` / `--exact` 查到，留给整理器或用户核销）。
5. **对接后台整理零额外 LLM 成本归因**：
   - `ConsolidateMessages` 收集本批消息涉及的 `session_id` 集合，从 `inject_state` 取出对应 `injected_fact_ids` 并集（上限 16 条），加载对应活跃事实送入 Prompt `[Recently Recalled Facts]`。
   - 解析 `ConsolidationOutput.UsedFactIDs` 后调用 `store.RecordRecallAttribution`（`dryRun == true` 时仅打印归因预览不写库）。

## 5. 成功标准

- 单元测试覆盖：
  - v5 旧库原地升级到 v6 无数据丢失，重复打开走 `PRAGMA user_version == 6` 快速路径；
  - `RecordRecallAttribution` 正确递增 `recalled_count`/`used_count`，过滤掉未在 `injectedIDs` 中出现的幻觉 `usedIDs`，且验证 `updated_at` 字节级不变；
  - `ForgetFact` 后在 180 天内，后台自动整理提出相同归一化文本会被墓碑拦截（`BlockedTombstones == 1`），但手动 `pro-memory add` 可正常重新记录；
  - `planned` 事实自动设置 `expires_at`，到期后在整理提示词中带 `[EXPIRED]` 标记，`pro-memory verify` 可刷新 `verified_at` 并续期。
- `go vet ./...`、`go test -v -timeout 60s ./...` 全绿。

## 6. 失败分支与回滚点

- 若模型未按新 JSON 字段返回 `used_fact_ids`（例如旧/弱模型省略该字段），按空切片处理，仅递增 `recalled_count` 不报错、不阻塞整理落库。
- `config set sync.planned_ttl_days 0` 或 `config set sync.tombstone_days 0` 可随时关闭对应策略。

## 7. 待确认问题

- 无阻断项；默认值 `planned_ttl_days = 30`、`tombstone_days = 180` 与 Kioku 实践及本机节奏匹配，开工前如希望调整天数可直接改默认值。
