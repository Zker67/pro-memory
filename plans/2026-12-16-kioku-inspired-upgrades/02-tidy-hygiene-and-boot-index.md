# Phase 2：零成本结构体检、周期 `tidy` 瘦身与开场三态索引槽

- **状态**：`[done]`（2026-12-16 实施完成，偏差见 [00-overview.md](./00-overview.md) §8）
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

1. 提供**零 LLM 成本结构体检（`pro-memory tidy --hygiene`）**：本地毫秒级扫描近重复事实、过期 `planned`、高注入零采纳僵尸事实、格式噪音与失效项目路径，并汇总到 `pro-memory doctor`。
2. 提供**按需 LLM 全库瘦身（`pro-memory tidy [--dry-run] [--apply]`）**：将日常增量 `sync` 与周期深度查重合并分离，定期压缩长期项目积累的冗余事实。
3. 引入**受控开场索引槽（参考 Kioku `boot_mode: full | index | none`）**：不侵占 `global/profile.md`（25 行）与 `project/notes.md`（40 行）正文硬上限，在 `SessionStart` 末尾增加极紧凑的“未进笔记高价值事实 / Hub 子项目速查索引”，消除超出 40 行后的记忆盲区，同时保持 Prompt Cache 字节稳定。

## 2. 上游源码参考与原文摘录

### 2.1 零成本结构体检与增量/周期整理分离
- **上游精确路径**：
  - `apps/server/src/memory/hygieneSweep.ts`（`L229-L310`，`inspectDeterministicFixes` 零 LLM 确定性体检与修复预览/应用两段式结构）
  - `apps/server/src/extraction/crossMemory.ts`（四阶段漏斗：Stage 0 边界过滤 → Stage 1 零 LLM 候选图/近重复聚类 → Stage 2 LLM 精简合并 → Stage 3 去重落库）
- **设计精髓**：不把全库发给 LLM，先在本地零成本构造候选问题清单（重复簇、超期、低采纳），把昂贵的模型调用严格收敛在确实需要语义裁决的小集合上，且支持无 LLM 环境下单独跑结构体检。

### 2.2 三态常驻（`full` / `index` / `none`）与独立目录槽预算
- **上游精确路径**：`apps/server/src/recall/boot.ts`（`L32-L44`, `L105-L130`, `L229-L263`, `L334-L374`）
- **核心原文摘录**：
  ```ts
  export const BOOT_CHAR_BUDGET = 7_000
  export const BOOT_CATALOG_BUDGET = 3_000
  export const BOOT_SINGLE_EXPAND_CAP = 2_400
  export const BOOT_GLOBAL_BUDGET_RATIO = 0.5

  // 目录常驻直接进入目录槽，不抢占全文预算；超单条字数帽的全文常驻同样自动降级为目录行
  for (const item of eligible) {
    if (item.bootMode === 'index') {
      omitReasonByIndex.set(item.index, 'index')
    } else if (item.displayContent.length > BOOT_SINGLE_EXPAND_CAP) {
      omitReasonByIndex.set(item.index, 'oversized')
    } else {
      fullCandidates.push(item)
    }
  }
  ```
- **对 `pro-memory` 的轻量化映射**：
  - `pro-memory` 的 `profile.md`（≤25 行）和 `notes.md`（≤40 行）天然等价于 Kioku 的 `full` 展开区，且已经保证了全局与项目的比例上限；
  - 我们缺失的是 `index` 独立目录槽：当某项目活跃 `facts` 数量 > `notes.md` 覆盖条数（例如有 60~200 条历史事实），或者当前处于 `hub` 总目录时，在 `SessionStart` 静态头尾部（`[pro-memory sync digest]` 之前）确定性附加一个严格限行（默认 ≤ 6 行 / 600 字节）的 `[Indexed Topics / More Facts]` 槽，列出未出现在 `notes.md` 中的高价值/高采纳主题短句或子项目速查，引导 Agent 按需用 `pro-memory search` 展开。

## 3. 涉及文件与模块

- `internal/tidy/hygiene.go`（新建）：零 LLM 成本体检引擎，输出结构化 `HygieneReport`：
  - `NearDuplicates`：同作用域内按分词/trigram Jaccard 相似度（默认 `>= 0.72`）聚出的近重复事实对/簇；
  - `ExpiredPlanned`：`category == 'planned'` 且 `expires_at > 0 && expires_at <= now` 的待核销条目；
  - `LowAdoptionFacts`：`recalled_count >= 5 && used_count == 0` 的“高频注入从未被用”噪音候选；
  - `FormatIssues`：超长单条（> 240 字）、空内容/重复前缀、缺失或路径已失效的 `projects` 注册表记录。
- `internal/tidy/tidy.go`（新建）：基于 `HygieneReport` 的候选簇，组装最小上下文调用 `llm.Client` 生成合并/淘汰/精简提案（`Supersede` + `Delete` + 可选刷新 `notes.md`），覆写前强制走 `store.SnapshotFile` 并在 `repo` 模式下同步 `.pro-memory/`。
- `internal/store/markdown.go` / `internal/hook/runtime.go`：
  - 新增确定性函数 `BuildBootIndexSection(st, proj, notesMD, maxLines, maxBytes) string`；
  - 筛选未出现在 `notes.md` 中的活跃项目事实（过滤掉已过期 `planned` 与低采纳噪音，按 `used_count DESC, updated_at DESC, id ASC` 确定性排序），按 `category`/`tags` 聚合成最多 `maxLines` 行（每行截断 ≤ 90 字符，附简短 ID 或搜索关键词提示）；若当前为 `hub` 目录且无溢出事实时，展示活跃子项目速查摘要行；
  - 仅当内容非空且 `limits.project_index_max_lines > 0` 时，拼接于 `SessionStart` 静态头的 `notes.md` 之后、`[pro-memory sync digest]` 之前。
- `internal/config/config.go`：`LimitsConfig` 新增 `ProjectIndexMaxLines`（默认 `6`，`0` 关闭）与 `ProjectIndexMaxBytes`（默认 `600`）。
- `internal/doctor/doctor.go`：`pro-memory doctor` 增加 1 行轻量 `Hygiene` 统计（近重复簇数、过期 `planned` 数、低采纳噪音数），提示用户可运行 `pro-memory tidy --hygiene`。
- `cmd/pro-memory/main.go`：新增 `pro-memory tidy [--hygiene] [--global] [--dry-run] [--apply]` 子命令。

## 4. 具体实施步骤

1. **实现零 LLM 体检（`internal/tidy/hygiene.go`）**：
   - 复用 `internal/store` 的分词/归一化逻辑计算同作用域活跃事实两两 Jaccard 相似度（项目内活跃事实一般几十到几百条，单次比对 `<5ms`；若超过 500 条则按共享 token 倒排剪枝避免 $O(N^2)$ 退化）。
   - 汇总 `NearDuplicates`、`ExpiredPlanned`、`LowAdoptionFacts`、`FormatIssues` 并提供人类可读表格与 `--json` 输出。
2. **实现按需 LLM 瘦身（`internal/tidy/tidy.go`）**：
   - 默认 `--dry-run`（仅打印拟合并/淘汰清单，不写库）；显式传 `--apply` 才落库。
   - 复用 Phase 4 的健壮 JSON 提取与 `store.SnapshotFile` 滚动备份；所有被合并的旧事实标 `superseded`（指向新合并事实 ID），绝不物理删行以保持可追溯。
3. **实现受控开场索引槽（`internal/store/markdown.go` + `internal/hook/runtime.go`）**：
   - 确定性去重：跳过与 `notes.md` 已有行词法覆盖度高的活跃事实（复用现有静态头去重函数）。
   - 确定性排序与截断：必须严格按 `(used_count DESC, category_priority, id ASC)` 排序而非依赖随机遍历，保证跨会话 `SessionStart` 字节级稳定、不破坏 Prompt Cache。
   - 放在 `notes.md` 与末尾 `digest` 之间，确保 `global/profile.md` 和 `notes.md` 前缀 100% 命中缓存。
4. **CLI 与 `doctor` 接线**：
   - 接入 `pro-memory tidy` 与 `pro-memory doctor`，确保无 LLM 配置时 `pro-memory tidy --hygiene` 零报错运行。

## 5. 成功标准

- 单元测试覆盖：
  - `tidy --hygiene` 在无 LLM 配置下准确检出近重复簇、过期 `planned`、高注入零采纳事实，且 200 条事实耗时 `<20ms`；
  - `tidy --dry-run` 零写库；`tidy --apply` 正确标 `superseded`、生成快照并在 `repo` 模式同步 `.pro-memory/`；
  - `BuildBootIndexSection` 严格遵守 `maxLines` 与 `maxBytes` 硬上限；相同数据两次调用输出字节完全一致；`limits.project_index_max_lines = 0` 时完全不输出。
- `go vet ./...`、`go test -v -timeout 60s ./...` 全绿。

## 6. 失败分支与回滚点

- `tidy --apply` 遇模型错误或 JSON 解析失败时整批回滚，不修改 SQLite 或 Markdown。
- `pro-memory config set limits.project_index_max_lines 0` 一键关闭开场索引槽，立即回到原有 `SessionStart` 字节输出。

## 7. 待确认问题

- 无阻断项；索引槽默认上限 `6 行 / 600 字节`（约占 150~200 Token），既能暴露高价值长尾记忆又不膨胀首轮输入。
