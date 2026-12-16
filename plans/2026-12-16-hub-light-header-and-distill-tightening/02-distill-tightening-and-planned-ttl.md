# 阶段 02：提炼写入收紧与 `planned` 7 天短 TTL `[done]`

## 目标

从写侧源头遏制记忆膨胀：收紧提炼 Prompt 准入规则以拒写短命过程快照、克制自动生成 `planned` 条目，并将 `planned` 的默认 TTL 从 30 天压缩到 7 天，让记忆库与 `notes.md` 聚焦高复利条目（`preference`、`workflow`、`pitfall`、稳定 `decision`）。

## 不变量

- 显式手动命令 `pro-memory add --category planned ...` 仍完全可用（仅默认 TTL 缩短为 7 天，并可通过 `pro-memory verify` 顺延）。
- `sync.planned_ttl_days` 配置项继续向后兼容：用户显式设置的非负整数优先（`0` 仍表示禁用 TTL）；仅默认值从 `30` 改为 `7`。
- 不改动已有 active 记忆的数据，不静默删除历史 `planned` 条目（过期后由 `tidy --hygiene` 检出、`tidy --apply` 经审校退役为 `superseded`）。

## 涉及文件或模块

- `internal/config/config.go`（`DefaultPlannedTTLDays = 7`；同步默认配置注释与单测）
- `internal/llm/consolidator.go`（`buildSystemPromptWithRoutingMode` 与输出约束模板：明确负面清单与分类权重）
- `internal/llm/consolidator_test.go`、`internal/llm/hygiene_test.go`、`internal/config/config_test.go`（补充与更新单元测试）
- `docs/architecture/design-principles.md`、`docs/operations.md`、`skills/pro-memory/SKILL.md`（同步 7 天默认 TTL 与写入准入原则）

## 具体步骤

1. **收紧 `consolidator.go` 提炼准入提示词**
   - 在 `buildSystemPromptWithRoutingMode`（约 L832–L890）与 `=== Consolidation Output Requirement ===`（约 L1007）中明确加入**高信号准入与负面清单**：
     - **优先提炼（高复利）**：用户长期协作偏好与授权边界（`preference`）、可重复操作/发版/部署流程（`workflow`）、已验证踩坑与环境约束（`pitfall`）、影响后续开发的稳定架构/接口决策（`decision`）。
     - **明确禁写（短命过程快照）**：禁止将“某 bug 已修复待提交 / 本地未推送 / 已打 0.x.y 安装包 / 单元测试全绿 / 评审 xx 分 / 刚跑过某次检查”等几天内即会过时的阶段性进度写入 `add_facts` 或 `project_notes_md`（这些状态由 Git、CI、Wake 与 `plans/` 承担）。
     - **收紧 `planned` 准入**：默认**不自动提炼**日常待办、拆解步骤或临时想法为 `planned`；仅在用户明确拍板“暂缓但以后必须做”的跨会话方向或阻塞前置条件时才极克制写入 1 条（≤120 字），并在落地/取消后及时通过 `supersede` 退役旧 `old_id`。
     - **单条长度约束**：延续并强调每条 ≤ 120 字（上限绝不超过 200 字），复杂多主题拆成多条原子事实，避免产生 `too_long` 告警。
2. **调整 `planned` 默认 TTL 为 7 天**
   - 在 `internal/config/config.go` 将 `DefaultPlannedTTLDays` 由 `30` 改为 `7`。
   - 检查 `internal/config/`、`internal/store/`、`internal/tidy/`、`internal/ops/` 中所有引用 `DefaultPlannedTTLDays` 或硬编码 `30` 天 TTL 的测试与逻辑，确保统一走 `DefaultPlannedTTLDays` / `cfg.Sync.PlannedTTLDays`。
   - 注意已有 `~/.pro-memory/config.json` 如曾持久化写入 `"planned_ttl_days": 30`，在计划验收文档中注明用户如需立即生效可执行 `pro-memory config set sync.planned_ttl_days 7`（不静默篡改用户已有配置文件）。
3. **补齐测试与回归验证**
   - 在 `internal/llm/consolidator_test.go` 补充测试断言系统提示词包含过程快照负面清单与 `planned` 克制约束。
   - 使用真实近期 Wake 对话片段（含“已修复待提交/打包/测试通过”等过程对话）做一次 `pro-memory sync --dry-run` 抽样对照，验证提炼器不再产出一次性进度快照，高价值 `preference`/`pitfall`/`decision` 仍稳定产出。

## 验收标准

- `go vet ./...` 与 `go test -timeout 60s ./internal/llm/... ./internal/config/... ./internal/tidy/... ./internal/ops/...` 全绿。
- 新写入的 `planned` 事实默认 `expires_at` 为创建时间 + 7 天（可通过 `pro-memory config set sync.planned_ttl_days <N>` 覆盖）。
- `dry-run` 抽样验证过程状态快照噪音显著下降，无有效 `preference`/`pitfall` 漏提。

## 失败分支与回滚点

- 若发现提示词收紧后导致有效架构决策提取过少，可在 `consolidator.go` 微调负面清单措辞（严格限定在“未提交/打包版本/测试通过/评审分数”等瞬态进度，不影响架构/接口/约定类 `decision`）。
- 配置侧可随时用 `pro-memory config set sync.planned_ttl_days 30` 恢复 30 天 TTL。
