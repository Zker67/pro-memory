# 2026-12-07 决策模型（Jev）召回与跨项目路由效果优化方案

- **状态**：`[done]`
- **关联文档**：[docs/api.md](../../docs/api.md) · [references/external-docs/agent-memory-primer/notes.md](../../references/external-docs/agent-memory-primer/notes.md)

## 1. 目标

面向实际开启 `recall.mode = "decision"`（TypeSafe Jev `/v1/systemone`）的场景，系统提升记忆卡片召回与跨项目路由的准确率、防误召回率、长周期老事实召回能力、冷连接稳定性及可观测性。

## 2. 核心根因与优化清单

| 编号 | 现有问题 | 根因 | 优化方案 |
| --- | --- | --- | --- |
| 1 | `how_many`（`Score`）截断失准 | Jev 同一请求内问题彼此独立并行，`how_many` 看不到 `rank` 结果且计数不稳定 | 彻底移除 `how_many`；中小候选池（≤24）单 RTT 并行每条独立 `Noul` 绝对相关性打分；大池（>24）采用 `Choice` 粗排 + 预算保护下的 Top-K 并行 `Noul` 精筛（超时优雅退化为 `Choice` 概率截断） |
| 2 | 输入 Token 翻倍、延迟升高 | 候选文本在 `state` 和 `Choice.criteria` 重复发送两遍，且使用长哈希 ID | `state` 升级为结构化 JSON + 短 ID（`M01`/`P01`），`Choice.criteria` 值置 `null`，输入体量削减约 45% |
| 3 | 决策上下文信息缺失 | 缺少当前工作区信息、`tags`、时效（`age`），静态头仅做逐字子串去重 | `state` 补齐当前项目（name/role/summary）、每条事实 `tags` 与 `age`，强化静态头覆盖度去重 |
| 4 | 老事实盲区与跨项目挤占 | 候选池纯按 `updated_at DESC` 截断 | 升级为 3 层混合候选池：本地宽松词法预召回（捞老事实）+ 路由外部项目保底配额 + 最新活跃事实补齐 |
| 5 | 跨项目短词误短路 | `MatchProjectsInText` 对短词（如 `api`/`sync`/`notion`）直接短路跳过 Jev | 区分高置信度精确命中（0 延迟直达）与弱命中（`decision` 模式下附 `local_match_hint` 交由 Jev 复核） |
| 6 | 冷连接超时偏紧且黑盒 | 默认 `timeout_ms=450` 易在短进程冷 TLS 下静默降级，且无诊断视图；不同中转网关 `base_url` 路径风格不一 | 默认 `recall.timeout_ms` 调至 `1500ms`、`min_noul` 调至 `0.55`（经 `jev-latest` 实测校准），自动兼容 `/v1` 与 `/typesafe` 等多上游路径，新增 `Result.Trace` 与 `pro-memory search --explain` |
| 7 | 缺乏量化回归基准 | 仅有基础冒烟单测 | 在 `internal/recall/eval_test.go` 新增覆盖 6 大维度的离线 Golden Eval 套件 |

## 3. 核心不变量

1. 默认隔离 + 显式跨项目引用不变量保持不变；`local` 模式行为与接口向后兼容。
2. Hook 严格 fail-open（任何错误或超时输出 `{}`），`SessionStart` 字节级确定性不变。
3. `config.json` 严禁存明文 API Key，新增字段均向后兼容已有配置与 SQLite `state.db`。

## 4. 验收标准

1. `go vet ./...` 通过。
2. `go test -v -timeout 60s ./...` 全量通过（含新增单测与离线 Golden Eval）。
3. `go build -trimpath -o ./bin/pro-memory ./cmd/pro-memory` 构建成功。
4. `pro-memory search --explain` 正常输出路由、候选池、策略、逐条得分与延迟。

## 5. 回滚说明

如线上决策模型出现异常，可通过 `pro-memory config set recall.mode local` 一键切回纯本地词法召回，或通过 git 回退本次提交，无任何不可逆数据库 schema 变更。
