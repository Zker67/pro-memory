# Phase 3：极简 `realm` 隔离、`search --exact` 精确字面检索与检索评测升级

- **状态**：`[done]`（2026-12-16 实施完成，偏差见 [00-overview.md](./00-overview.md) §8）
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

1. 为个人仓库（如 `Zker67`）与公司仓库（如 `IndieArk`）同机并存场景建立**极简 `realm` 硬隔离**：跨项目读路由与后台写分流严禁跨 `realm` 越界，默认空串保持向后兼容。
2. 移植 Kioku 的**精确字面检索（`pro-memory search --exact`）**：绕过 FTS5 分词与 `min_score` 剪枝，支持短 ID、IP、端口、域名、配置键、报错码的确定性子串排查，并输出以命中词为中心的单行 `snippet` 与分页计数。
3. 移植 Kioku 的**检索回归评测扩展指标**到 `internal/recall/eval_test.go`：度量“近重复簇占位率 / 超额冗余率 / 不同侧面挤出率”、“无关查询静音率”以及“跨 `realm` 零泄露”。

## 2. 上游源码参考与原文摘录

### 2.1 静态场域硬边界（`realms`）
- **上游精确路径**：`apps/server/src/access/scope.ts`（`L65-L95`, `L133-L158`）
- **核心原文摘录**：
  ```ts
  // 静态场域硬边界（词条）：不限场域的密钥放行全部；限定场域时仅放行无场域通用词条或与允许场域有交集的词条
  export function entryRealmConditionSql(scope: AccessScope): SQL {
    if (scope.kind === 'console' || scope.allowedRealms === null) return sql`true`
    const allowed = normalizeSlugList(scope.allowedRealms)
    if (!allowed.length) return sql`cardinality(${entries.realms}) = 0`
    return sql`(cardinality(${entries.realms}) = 0 or ${entries.realms} && ${textArraySql(allowed)})`
  }
  ```
- **对 `pro-memory` 的轻量化映射**：无需服务端密钥体系，直接在 `projects.realm`（单值 slug，如 `personal`、`indieark`、默认 `""`）上落硬边界规则：
  - 当 `current.realm != ""` 时，跨项目召回（`RouteProjects`）与后台分流（`Consolidator`）**仅允许目标项目 `target.realm == current.realm`**（空 `realm` 项目不可被带 `realm` 的项目跨界拉取或写入，反之亦然，fail-closed）；
  - 当 `current.realm == ""` 时，沿用既有行为（但仍不可跨入已显式标了非空 `realm` 的隔离区，防止未标记目录误窥探公司/隔离区记忆）；
  - 子项目在 `UpsertProject` / `projects scan` 时若自身 `realm == ""` 且存在 `parent_key`，自动继承所属 `hub` 的 `realm`。

### 2.2 精确字面检索、转义、居中摘录与混合回退提示（可直接移植 Go）
- **上游精确路径**：`apps/server/src/recall/exactSearch.ts`（`L79-L176`, `L216-L231`）
- **核心原文摘录**：
  ```ts
  // 纯 ASCII 单字符查询区分度过低且易退化为全库扫表，要求至少 2 个字符；非 ASCII 单字（如中文）允许查询
  export function isExactQueryTooShort(trimmedQuery: string): boolean {
    return trimmedQuery.length > 0 && trimmedQuery.length < 2 && isPureAscii(trimmedQuery)
  }

  // 精确匹配返回 0 条且查询更像自然语言问句（含空白或较长）时，引导改用默认混合检索
  export function shouldHintHybridFallback(trimmedQuery: string): boolean {
    return /\s/.test(trimmedQuery) || [...trimmedQuery].length >= EXACT_HYBRID_HINT_MIN_CHARS
  }

  // 优先从命中的正文、概要、触发说明、标题抽取包含关键词的单行摘录，避免返回整篇正文
  function cropAroundMatch(text: string, query: string, maxChars: number): string | null { ... }
  ```
- **排序与分页契约**（`exactSearch.ts` `L216-L311`）：
  - `escapeLike` 转义 `\` / `%` / `_`，SQL 用 `LIKE ? ESCAPE '\'`（大小写不敏感）；
  - 层级排序：`id` 精确命中 > `id`/`tags` 命中 > `content` 命中，同级按 `updated_at DESC, id DESC`；
  - 支持 `limit`（1..50，默认 10）与 `offset`（0..5000）分页，返回 `{ total, offset, hits }` 及每条 180 字符居中摘录 `snippet`。

### 2.3 检索回归评测扩展指标（可直接移植 Go）
- **上游精确路径**：`apps/server/src/recall/__tests__/retrievalEvalMetrics.ts`（`L5-L25`, `L122-L154`, `L182-L200`）
- **核心原文摘录**：
  ```ts
  export interface NearDuplicateQueryDetail {
    clusterSize: number
    top5Count: number
    clusterHitsAt5: number
    // 冗余占位率：Top-5 返回结果中近义簇条目的占比
    clusterOccupancyAt5: number
    // 超额冗余率：保留 1 条簇代表后，其余近义重复条目占 Top-5 的比例
    excessRedundancyAt5: number
    // 因近义簇冗余占位（clusterHitsAt5 >= 2）掉出 Top-5，但在 Top-10 内仍可达
    distinctSqueezedOut: number
  }
  ```

## 3. 涉及文件与模块

- `internal/store/projects.go`：`ProjectRecord` 新增 `Realm string \`json:"realm,omitempty"\``；`UpsertProjectIdentity` / `UpsertProjectRecord` 规范化 `realm`（小写 slug）并在子项目未设时继承父 Hub `realm`；新增 `AllowsCrossProjectRealm(srcRealm, dstRealm string) bool` 单一事实判定函数。
- `internal/recall/router.go` & `internal/recall/jev.go`：读侧跨项目候选池构造（本地快匹配与 Jev 路由）统一调用 `store.AllowsCrossProjectRealm` 硬过滤（除非 `Recall` 显式传 `CrossRealm: true`）。
- `internal/llm/consolidator.go`：写侧分流（包含第一层修改文件证据与第二/三层候选集）统一受 `store.AllowsCrossProjectRealm` 约束，严禁跨 `realm` 写入。
- `internal/store/exact_search.go`（新建，顶部注明移植自 `lonelyman0108/kioku` `apps/server/src/recall/exactSearch.ts` @ `4634f1a`，`Apache-2.0`）：
  - `EscapeLike(q string) string`
  - `IsExactQueryTooShort(q string) bool`
  - `ShouldHintHybridFallback(q string) bool`
  - `ExtractExactSnippet(fact Fact, query string, maxRunes int) string`
  - `(s *Store) ExactSearch(ctx, opts ExactSearchOptions) (ExactSearchResult, error)`
- `internal/config/config.go`：`RecallConfig` 新增 `EnforceRealm bool`（默认 `true`）。
- `cmd/pro-memory/projects_cmd.go`：`projects set <key> --realm <slug>`、`projects scan --realm <slug>` 与 `projects list` 展示 `realm` 列。
- `cmd/pro-memory/main.go`：`pro-memory search` 新增 `--exact`、`--offset N`、`--cross-realm` 参数；`--exact` 0 命中且命中 `ShouldHintHybridFallback` 时输出友好提示建议改用默认检索。
- `internal/recall/eval_test.go`：移植 `NearDuplicateMetrics`、`OffTopicSilenceRate` 与 `RealmIsolation` 评测切片。
- `NOTICE`（仓库根目录新建）：声明所移植算法源自 `lonelyman0108/kioku`（`Apache-2.0`）。

## 4. 具体实施步骤

1. **落实 `projects.realm` 与单一事实边界函数**：
   - 在 `internal/store/projects.go` 实现 `NormalizeRealm` 与 `AllowsCrossProjectRealm(srcRealm, dstRealm string) bool`：
     - 规则：`srcRealm == dstRealm` 放行（含两者均为 `""`）；任一方非空且与另一方不同一律拒绝（fail-closed）。
   - 更新 `projects set` / `projects scan` / `projects list` CLI 支持配置与回显 `realm`，Hub 扫描子项目时默认继承 Hub 的 `realm`。
2. **接入读侧与写侧 `realm` 硬过滤**：
   - `internal/recall/router.go` 筛选跨项目候选目标时，在 `cfg.Recall.EnforceRealm` 开启（默认）下强制过 `AllowsCrossProjectRealm`。
   - `internal/llm/consolidator.go` 的三层写归属路由（文件改动归属、文本/别名匹配、Hub 子项目清单）在收口前强制过 `AllowsCrossProjectRealm`，跨 `realm` 目标一律剥离不送模型也不落库。
3. **移植精确字面检索（`internal/store/exact_search.go`）**：
   - 完整移植 `exactSearch.ts` 的纯逻辑（使用 Go `[]rune` 正确处理中文码点居中裁剪）。
   - SQL 查询按 `scope='global' OR project_key IN (...)`（兼容 `--global` / `--all-projects`，且受 `realm` 边界约束）+ `status='active'` + `(lower(id) LIKE ? ESCAPE '\' OR lower(tags) LIKE ? ESCAPE '\' OR lower(content) LIKE ? ESCAPE '\')`。
   - 计算精确命中总数 `total` 与分页切片 `hits`，按 `CASE WHEN lower(id) = lower(?) THEN 0 WHEN lower(id) LIKE ? OR lower(tags) LIKE ? THEN 1 ELSE 2 END, updated_at DESC, id DESC` 稳定排序。
4. **升级检索回归评测（`internal/recall/eval_test.go`）**：
   - 移植 `NearDuplicateMetrics`（计算 `ClusterOccupancyAtK`、`ExcessRedundancyAtK`、`DistinctSqueezedOut`），验证本地词法去冗余与 Jev 精筛不会被近重复条目挤爆 3 条翻卡槽；
   - 新增 5+ 条无关静音查询用例（断言召回 0 条，静音率 100%）与 `personal` vs `indieark` 跨 `realm` 零泄露用例。

## 5. 成功标准

- 单元测试覆盖：
  - `AllowsCrossProjectRealm` 覆盖 `("","")=true`、`("work","work")=true`、`("work","personal")=false`、`("work","")=false`、`("","work")=false`；
  - 模拟 `Zker67`（`realm=personal`）与 `IndieArk`（`realm=indieark`）同名/相近别名项目，验证读侧跨项目翻卡与写侧 Hub 分流 0 串台，显式 `--cross-realm` 可在 CLI 临时跨界查询；
  - `ExactSearch` 覆盖特殊字符 `%`/`_`/`\` 转义、纯 ASCII 单字符拒绝、中文单字放行、多行中文居中摘录 `…` 边界、分页 `total/offset`、0 命中自然语言提示；
  - `eval_test.go` 全量新旧评测切片通过。
- `go vet ./...`、`go test -v -timeout 60s ./...` 全绿。

## 6. 失败分支与回滚点

- 既有数据库所有项目 `realm` 默认为 `""`，升级后零行为突变；仅当用户主动运行 `pro-memory projects set <hub> --realm indieark` 后才生效隔离。
- `pro-memory config set recall.enforce_realm false` 可随时临时退回无 `realm` 隔离模式。

## 7. 待确认问题

- 无阻断项；实施后你只需对 `C:\Vibe_Coding\Zker67` 执行一次 `projects set --realm personal`（并 `scan` 继承子项目），对 `IndieArk` 执行一次 `projects set --realm indieark` 即可立即生效硬隔离。
