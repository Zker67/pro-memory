# Phase 1：项目注册表升级与通用冷启动画像

- **状态**：`[done]`
- **依赖**：无（底座阶段）

## 1. 目标

将 `projects` 表升级为开源通用的「项目注册表」，清晰区分**自有项目（`project`）/ 总目录（`hub`）/ 外部参考仓（`reference`）**，并建立零个人耦合的通用冷启动轻量画像机制与 `pro-memory projects` CLI。

## 2. 涉及文件与模块

- `internal/project/project.go`：扩展项目路径/父子归属判断、通用信号轻量画像嗅探（不硬编码个人索引文件名）、防误入子仓扫描器。
- `internal/store/store.go`：SQLite Schema 升级到 `user_version = 3`，扩展 `projects` 表及注册表 CRUD、自动轻量画像补齐与本地名称/别名快速匹配。
- `cmd/pro-memory/main.go`：新增 `pro-memory projects list | set | scan | bootstrap` 命令族。
- `internal/project/project_test.go`、`internal/store/store_test.go`：补充单元测试。

## 3. 具体步骤

1. **Schema 迁移（`user_version = 2 -> 3`）**：
   - `projects` 表新增 5 列（均带安全默认值，向后兼容）：
     - `role TEXT NOT NULL DEFAULT 'project'`（`project | hub | reference`；`reference` 为严格只读参考仓）
     - `aliases TEXT NOT NULL DEFAULT ''`（逗号分隔别名）
     - `summary TEXT NOT NULL DEFAULT ''`（一句话定位）
     - `parent_key TEXT NOT NULL DEFAULT ''`（若位于某个 `hub` 下则关联其 `project_key`）
     - `status TEXT NOT NULL DEFAULT 'active'`（`active | archived`）
2. **纯通用冷启动轻量画像（零 LLM、毫秒级）**：
   - 严格只认开源通用的标准信号（绝不硬编码 `PROJECTS.md`/`REPOS.md` 等个人文件名），按优先级依次提取并截断：
     1. 通用说明文档：`README.md` / `AGENTS.md` / `CLAUDE.md` 的首标题与首段简介；
     2. 通用语言/部署清单：`package.json`、`pyproject.toml`、`Cargo.toml`、`go.mod`、`docker-compose.yml`；
     3. 极浅目录线索：顶层 1 层文件名骨架（最多 15 项，不递归）+ Git remote 仓库名 + 最近 3 条 `git log` 标题（可选兜底，失败静默跳过）；
     4. 若全无特征则诚实留空 `summary=""`，交由后续真实对话自然沉淀与修正。
   - 首次注册新项目且 `summary` 为空时，自动执行轻量嗅探填充 `summary` 与基础别名（如 remote repo 名）。
3. **安全防误入扫描与注册表 CLI**：
   - `pro-memory projects list [--role ...] [--status active|all] [--json]`
   - `pro-memory projects set <key-or-path> [--role project|hub|reference] [--aliases "..."] [--summary "..."] [--parent <key-or-path>] [--status active|archived]`
   - `pro-memory projects scan <dir> [--mark-hub] [--role project|reference] [--depth 1] [--dry-run]`：
     - 默认只扫 `--depth 1` 直接子目录里的 `.git` 仓库；
     - 当 `--role project`（默认）时，自动跳过常见非自有目录（`node_modules`、`vendor`、`third_party`、`references`、`_reference`、`archive`、`tmp`、隐藏目录）；
     - 显式传 `--role reference` 时允许扫描参考目录（可配合 `--depth 2` 或 `3`），将未聊过的第三方开源仓以严格只读 `reference` 角色登记。
   - `pro-memory projects bootstrap <path> [--dry-run]`：显式刷新单个项目的通用冷启动画像，若已配置整理模型则可选提炼初始 40 行 `notes.md`（受 `redact.Sanitize` 与体积限制保护）。
4. **本地名称/别名快匹配器**：
   - 按 `project_key`、`name`、`aliases`、目录基名匹配活跃项目，短词防误伤（英文词边界匹配、中文词 ≥2 字匹配），供 Phase 2 读侧与 Phase 3 写侧复用。

## 4. 成功标准

- 旧 `state.db` 无损迁移至 `user_version = 3`；既有测试全部通过。
- 通用冷启动在有 README、仅有 `package.json`/`go.mod`/`docker-compose.yml`、纯脚本无文档、空目录 4 种情形下行为准确、不胡编。
- `projects scan` 默认跳过 `references`/`_reference`/`vendor`，传 `--role reference` 可正确登记只读参考仓。

## 5. 失败分支与回滚点

- 仅通过 `ALTER TABLE ADD COLUMN` 增量升级，旧二进制仍可读取原列；嗅探读取任何文件异常均降级跳过，不阻塞 Hook 或 CLI。
