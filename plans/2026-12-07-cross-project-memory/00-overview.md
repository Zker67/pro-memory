# 跨项目记忆路由、调取与总目录分流方案

- **状态**：`[done]`
- **创建日期**：`2026-12-07`
- **适用仓库**：`pro-memory`

## 1. 背景与目标

当前 `pro-memory` 采用「按会话打开目录（Git 根 / CWD）严格硬隔离」模型，存在两类高频真实痛点：

1. **总目录派活写歪（写侧）**：用户经常在多仓工作区总目录（如 `IndieArk/`、`Zker67/`）发起会话并派发某个具体子项目的任务。当前后台整理器只认会话目录，导致子项目的架构决策、踩坑和约定全被写进总目录，真正进入子项目时反而看不到。
2. **跨项目参考翻不到（读侧）**：用户在 A 项目开发时说“参考一下 B 项目的做法 / 端口 / 部署约定”，当前翻卡片引擎（含本地 FTS5 与 Jev 决策模型）硬过滤只查 `global + 当前项目`，无法按需调取 B 项目记忆。
3. **项目冷启动偏慢**：新纳管或久未打开的项目若没有旧 `.ai_memory/`，在第一轮对话整理完成前，注册表里缺乏别名与定位信息，跨项目路由难以识别。

**核心目标**：在不破坏现有「默认轻量、保 Prompt Cache、不串台、零卡顿」底线的前提下，建立：

- **统一项目注册表**（`projects` 表升级：别名、定位简介、普通项目 / Hub 总目录角色、可选一键注册与冷启动）；
- **两层注入 + 跨项目按需翻卡**（SessionStart 默认层不变；Prompt 按需层支持本地别名直达 + Jev 两段式跨项目翻卡，并带明确防串台标签）；
- **后台整理跨项目分流**（总目录或跨项目对话经高置信度路由后，精准落库到目标子项目，同步刷新其 `notes.md` 与 `repo` 模式导出）。

## 2. 范围与非目标

### 范围（In Scope）
- SQLite Schema 升级（`user_version = 3`）：扩展 `projects` 表字段与查询/编辑 CLI。
- 项目冷启动能力：支持从索引文件（如 `REPOS.md` / `PROJECTS.md`）或目录扫描批量登记项目表，并支持显式单项目冷启动初始化。
- Prompt 阶段跨项目按需召回（兼容 `local` 与 `decision`/Jev 双模式，支持开关配置与降级）。
- 后台 `Consolidator` 跨项目归属分流（仅路由到注册表已有项目，支持干跑预览 `--dry-run`）。

### 非目标（Out of Scope）
- 不打破默认 `SessionStart` 静态头只加载 `global + 当前项目` 的约定（不把所有项目笔记塞进开场）。
- 不允许模型凭空编造新的 `project_key` 或自动扫描/读取未登记磁盘路径。
- 不把一次性任务进度（原 `2_active_task.md`）重新塞回 `pro-memory`（仍由 `plans/` 与 `handoff/` 承担）。
- 不默认回放数月前的全量历史聊天记录（避免冷启动误烧 Token）。

## 3. 当前事实与不变量

1. **现有硬隔离事实**：`store.Search`、`store.ListFacts`、`recall.Engine` 与 `llm.Consolidator` 当前均严格限定在 `scope='global' OR (scope='project' AND project_key=?)`；`AGENTS.md` 第 1 条不变量当前要求严禁跨项目串台。本方案落地时需将不变量升级为「**默认严格隔离，仅在显式/高置信度跨项目路由下携带来源标签按需引用**」。
2. **Hook 熔断不变量**：前台 Hook 仍受硬超时熔断保护，超时或网络失败一律 fail-open 输出 `{}`（或降级回本地）。
3. **物理上限与脱敏不变量**：`global/profile.md`（≤25 行）、`project/notes.md`（≤40 行）、`redact.Sanitize` 脱敏与覆写前 `snapshots/` 快照保护不变。
4. **跨机同步不变量**：子项目开启 `repo` 模式（`.pro-memory/`）时，任何分流写入该子项目的卡片必须联动更新其 `.pro-memory/notes.md` 与 `.pro-memory/facts.jsonl`。

## 4. 初次建立项目记忆的冷启动原则

- **自然冷启动（默认）**：安装时通过 `--bootstrap-wake` 跳过历史陈年消息（且 `collector.max_message_age_days` 默认 14 天）；进入项目聊完第一段有效对话并静默满 `idle_grace_seconds` 后自动生成首批卡片和 `notes.md`。
- **旧记忆迁移**：有旧 `.ai_memory/` 的项目通过 `pro-memory import-legacy` 只读一次性提炼。
- **注册表与通用冷启动（本计划补齐）**：内核只依赖所有开发者通用的标准信号（`README.md`/`AGENTS.md`/`CLAUDE.md` → 语言/部署清单 → 顶层骨架与最近 Git 提交），不硬编码个人索引文件名；支持通过 `pro-memory projects scan` 按 `.git` 发现子项目并跳过常见参考/依赖目录，参考仓按 `role='reference'` 显式只读纳管；首次后台整理时若 `notes.md` 为空，自动附带轻量定位线索零额外调用补全画像。

## 5. 假设与风险

| 风险 | 影响 | 缓解措施 |
| --- | --- | --- |
| 跨项目卡片被 AI 误当成当前项目规则执行 | 串台（如把 B 项目端口/命令用在 A 项目） | 跨项目注入必须单独分组并强制加 `(ref:<project-name>/<category>)` 前缀与显式警示头 |
| Prompt 阶段串行两跳 Jev 请求导致超时 | 频繁触发超时熔断或拖慢提问 | 本地别名/目录名快匹配优先直达（0 额外网络跳）；仅在模糊表达或 Hub 目录时启用 Jev 路由；配置独立可控超时与 `local` 降级 |
| 后台分流误判目标项目，把 A 项目事实写进 B 项目 | 污染子项目记忆库 | 严格白名单（只能写进 `projects` 表已登记的 `project_key`）；模型需显式给出归属置信度，低于阈值保守留在当前目录；`sync --dry-run` 展示分流去向 |
| 项目注册表过期（仓库改名、归档或移动） | 路由命中失效项目 | 注册表记录 `status`（`active | archived`）与路径存在性自检，`doctor` 提示失效条目 |

## 6. 阶段索引

| 阶段 | 文档 | 核心交付 | 状态 |
| --- | --- | --- | --- |
| Phase 1 | [01-project-registry.md](./01-project-registry.md) | 升级 `projects` 注册表（`project`/`hub`/`reference`）、通用轻量冷启动画像与 `projects` CLI | `[done]` |
| Phase 2 | [02-cross-project-recall.md](./02-cross-project-recall.md) | 读侧两层注入：默认注入不变 + 按需跨项目路由与 Jev 翻卡 | `[done]` |
| Phase 3 | [03-hub-consolidation-routing.md](./03-hub-consolidation-routing.md) | 写侧后台分流：Hub 总目录与跨项目对话按注册表精准归档 | `[done]` |
| Report | [09-implementation-report.md](./09-implementation-report.md) | 实施改动摘要与全量验证结果 | `[done]` |

## 7. 验证标准

- 每个阶段必须补充 Go 单元测试并通过 `go vet ./...`、`go test -v -timeout 60s ./...`、`go build`。
- 关键场景专项验证：
  - 在 `hub` 总目录发消息提及某子项目别名 → 读侧准确召回该子项目卡片；
  - 在子项目 A 提问“参考 B 项目的做法” → 读侧召回 B 卡片且带 `(ref:B/...)` 标记；
  - 在子项目 A 正常开发不提其他项目 → 0 跨项目串台、0 额外延迟；
  - 在 `hub` 总目录聊完子项目 B 的决策后执行 `sync --dry-run` 与真实 `sync` → 卡片精准落库至 B 项目，且 B 项目若启用 `repo` 模式同步更新 `.pro-memory/`。

## 8. 回滚方案

- 数据库迁移采用向后兼容 `ALTER TABLE` 增列，新增功能均通过 `config.json` 开关控制（如 `recall.cross_project`、`sync.route_from_hub`），发现异常可一键配置关闭回到原严格隔离行为。
- 覆写任意项目 `notes.md` 前保留 `~/.pro-memory/snapshots/` 滚动快照，可按时间戳手动恢复。

## 9. 当前状态

- `[done]`：三个阶段已全部实现并验证通过，详见 [09-implementation-report.md](./09-implementation-report.md)。
