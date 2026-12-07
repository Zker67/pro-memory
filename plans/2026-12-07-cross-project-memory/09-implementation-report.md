# 实施报告：跨项目记忆路由、调取与总目录分流

- **状态**：`[done]`
- **完成日期**：`2026-12-07`

## 1. 实际改动摘要

### Phase 1：项目注册表与纯通用冷启动画像
- [internal/project/profile.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/project/profile.go)：
  - 定义三类通用角色（`project` / `hub` / `reference`）与状态（`active` / `archived`）、严格子路径判定 `IsSubPath`、别名归一化。
  - 实现零 LLM、毫秒级通用冷启动嗅探 `Inspect`：仅依赖行业通用信号（`README.md`/`AGENTS.md`/`CLAUDE.md` → `package.json`/`pyproject.toml`/`Cargo.toml`/`go.mod`/`docker-compose.yml` → `.git/config` origin 仓库名 & 最近 3 条 `.git/logs/HEAD` 提交 → 顶层 1 层文件名骨架）；Windows 大小写去重、剥离 `**` 与 AI 引导引用块；彻底空目录诚实留空。
  - 实现防误入扫描器 `ScanSubprojects`：默认 `--depth 1` 跳过 `vendor`/`_reference`/`references`/`archive` 等非自有目录；传 `--role reference` 时可显式只读纳管外部参考仓。
- [internal/store/store.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/store/store.go) 与 [internal/store/projects.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/store/projects.go)：
  - SQLite Schema 无损升级 `user_version = 3`（向后兼容 `ALTER TABLE` 为 `projects` 增量补齐 `role`、`aliases`、`summary`、`parent_key`、`status`）。
  - 实现 `ProjectRecord` 注册表 CRUD、自动轻量冷启动填充（绝不覆盖人工维护字段）、父子 Hub 关系维护、本地词边界/中文别名快匹配器 `MatchProjectsInText`，以及多项目检索 `SearchMultiProject` / `ListActiveFactsForProjects`。
- [cmd/pro-memory/projects_cmd.go](file:///C:/Vibe_Coding/Zker67/pro-memory/cmd/pro-memory/projects_cmd.go)：新增 `pro-memory projects list | set | scan | bootstrap` 命令族，支持位置参数写在 flags 前的自然语序。

### Phase 2：读侧两层注入与跨项目按需翻卡
- [internal/config/config.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/config/config.go)：新增 `recall.cross_project`（默认 `true`）、`recall.cross_project_limit`（默认 `2`）、`recall.hub_route_all`（默认 `true`）、`recall.project_jev_route`（默认 `false`）及 `sync.route_from_hub`（默认 `true`）、`sync.allow_cross_project_write`（默认 `false`）。
- [internal/recall/router.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/recall/router.go) 与 [internal/recall/jev.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/recall/jev.go)：
  - 实现跨项目路由器 `RouteProjects`：本地名称/别名匹配优先直达（0 额外网络延迟）；在 `hub` 目录（或显式开启 `project_jev_route`）且启用 `decision` 模式时走 Jev `POST /v1/systemone` 语义选出 Top 1～2 目标项目。
  - 扩展 `Engine.Recall` 合并目标项目活跃卡片，对命中但暂无卡片的 `reference` 只读仓或冷启动项目返回 `ReferenceHints`（路径 + 一句话定位）。
- [internal/hook/runtime.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/hook/runtime.go) 与 [cmd/pro-memory/main.go](file:///C:/Vibe_Coding/Zker67/pro-memory/cmd/pro-memory/main.go)：
  - 保持 `SessionStart` 静态头不变；Prompt 按需注入对跨项目卡片强制打 `(ref:<project>/<category>)` 前缀与防串台警示头，未聊过参考仓按 `refproj:<key>` 会话级去重提示。
  - `pro-memory search` 支持 `--cross-project true|false` 及跨项目来源展示。

### Phase 3：写侧后台整理 Hub 分流与首次整理补全定位
- [internal/llm/consolidator.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/llm/consolidator.go)：
  - 首次整理（`notes.md` 为空）自动附带通用冷启动定位线索（≤2KB），0 额外 LLM 调用生成带 2～3 行定位的首版笔记与 `project_summary`/`project_aliases`。
  - 来自 `role='hub'` 的整理任务自动构建严格白名单（仅含 `role='project' AND status='active'` 子项目，**绝不包含 `reference` 只读仓与 `archived` 项目**）；合法 `target_project_key` 精准落库至对应子项目、留快照刷新其 `notes.md` 并联动 `.pro-memory/` 导出；非法/幻觉 key 一律安全回退当前源项目。

### 文档与规范同步
- [docs/api.md](file:///C:/Vibe_Coding/Zker67/pro-memory/docs/api.md) 与 [AGENTS.md](file:///C:/Vibe_Coding/Zker67/pro-memory/AGENTS.md)：同步 Schema v3、三类角色、跨项目按需调取与 Hub 写侧分流契约。

## 2. 验证结果

- `go vet ./...`：通过（0 告警）。
- `go test -timeout 60s ./...`：全部 8 个测试包全绿（新增 [project_test.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/project/project_test.go)、[projects_test.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/store/projects_test.go)、[router_test.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/recall/router_test.go) 及 [consolidator_test.go](file:///C:/Vibe_Coding/Zker67/pro-memory/internal/llm/consolidator_test.go) 端到端用例）。
- `go build -trimpath -o ./bin/pro-memory.exe ./cmd/pro-memory`：构建成功。
- 隔离临时目录（`PRO_MEMORY_HOME`）CLI Smoke Test：
  - `projects scan C:\Vibe_Coding\Zker67 --mark-hub` 自动识别 21 个仓库并关联 `parent_key`；
  - `projects set C:\Vibe_Coding\Zker67\pro-memory --add-alias "记忆引擎"` 正确合并别名；
  - 从总目录 `C:\Vibe_Coding\Zker67` 执行 `search "记忆引擎 Jev hub"` 精准路由至 `pro-memory` 并输出 `[mem_...] (ref:pro-memory/decision ...)`。

## 3. 偏离原计划的地方

- 原计划讨论过读取父目录 `PROJECTS.md` / `REPOS.md` 填充摘要；按用户反馈，因 `pro-memory` 为通用开源工具，实施中**彻底剥离个人索引文件硬编码**，改为纯通用标准信号嗅探 + 通用 `projects set` 注入业务别名，并新增 `reference` 只读参考仓角色。

## 4. 后续操作提示（未自动执行）

- 当前已编译更新仓库内 `./bin/pro-memory.exe`，未修改用户系统 PATH 安装副本、未改动本机真实 `~/.pro-memory/` 数据，也未做 `git commit / push`。
- 如需让本机全局 `pro-memory` 生效，可运行 `.\install\install.ps1`，再用 `pro-memory projects scan <总目录> --mark-hub --dry-run` 预览登记你的工作区。
