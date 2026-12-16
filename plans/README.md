# 计划文档索引

> 单一入口：所有实施计划、设计草案、改进追踪和验收状态都在 `plans/` 目录下管理。当前项目长期事实以 `docs/` 为准。

## 何时创建计划

- 新项目启动或需要明确架构边界时。
- 重大重构、跨模块改动或高风险变更前。
- 新功能涉及多个阶段、多个文件或需要验收标准时。

## 与其他文档的边界

- `docs/`：当前代码和程序的长期事实。计划完成后，把稳定结论同步到对应 `docs/` 文档。
- `references/`：外部文档和外部仓库参考。计划可链接参考资料，但不复制外部资料结构。

## 文档结构约定

```text
plans/
├── README.md
├── YYYY-MM-DD-feature-name/
│   ├── 00-overview.md
│   ├── 01-phase-name.md
│   └── 09-improvements.md
└── archive/
```

## 每个阶段文档建议包含

1. 目标：本阶段要达成什么。
2. 不变量：哪些行为或接口不能破坏。
3. 实现清单：文件、接口、数据流和边界条件。
4. 验收标准：如何确认完成。
5. 回滚说明：失败时如何恢复。

## 状态标注

| 标注 | 含义 |
|---|---|
| `[done]` | 已完成并验证 |
| `[partial]` | 核心可用但有遗留问题 |
| `[planned]` | 已规划，未执行 |
| `[dropped]` | 已废弃或被替代 |

## 计划列表

| 计划 | 状态 | 说明 |
| --- | --- | --- |
| [2026-12-16 桌面工作台按 Kioku 布局重构](./2026-12-16-kioku-style-workbench/00-overview.md) | `[partial]` | 参照 `lonelyman0108/kioku` 的界面结构：顶栏页签 + 三栏工作台（导航 / 列表 / 详情）+ 原位编辑与历史 + 整理审校台 + 纸墨令牌；补跨作用域查询、取代式编辑、恢复、体检忽略和 CLI `edit` / `restore`（5 阶段） |
| [2026-12-16 MyGo 原生 UI 图形化工作台](./2026-12-16-mygo-native-gui/00-overview.md) | `[partial]` | 独立 `gui/` 子模块（最新 MyGo 原生 `ui` 包，零 WebView/Node）+ 根模块 `pkg/app` 薄门面，交付记忆/快照、体检瘦身、项目场域与设置 Hook 四页桌面工作台（4 阶段）；页面结构已由「桌面工作台按 Kioku 布局重构」替换 |
| [2026-12-16 Kioku 启发升级计划](./2026-12-16-kioku-inspired-upgrades/00-overview.md) | `[done]` | 吸收 `lonelyman0108/kioku` 的召回采纳归因、防复活墓碑、`planned` TTL、零成本体检与开场索引槽、`realm` 隔离、`search --exact`、评测指标及 LLM/脱敏韧性（4 阶段） |
| [定时任务提示词过滤](./2026-12-12-scheduled-prompts/00-overview.md) | [done] | 按运行来源和提示词过滤自动化输入 |
| [内容审核批次拆分](./2026-12-12-policy-split/00-overview.md) | [done] | 隔离被拒绝的单条整理输入并保留来源 |
| [项目失败隔离与积压续跑](./2026-12-12-sync-recovery/00-overview.md) | [done] | 持久化项目任务、失败退避与后台续跑 |
| [2026-12-07 跨项目记忆路由、调取与总目录分流](./2026-12-07-cross-project-memory/00-overview.md) | `[done]` | 升级 `projects` 注册表与通用冷启动（`project`/`hub`/`reference`），支持读侧两层注入跨项目按需翻卡及写侧 Hub 总目录向子项目精准分流 |
| [2026-12-07 决策模型（Jev）召回与跨项目路由效果优化](./2026-12-07-decision-model-optimization/00-overview.md) | `[done]` | 独立 `Noul` 相关性精筛取代 `how_many`、结构化 JSON `state` + 短 ID 去冗余、混合候选池、防误短路路由、`--explain` 诊断与离线 Golden Eval |
| [2026-12-07 扩展 Hook 宿主支持：Cursor 与 Factory Droid](./2026-12-07-cursor-factory-hooks/00-overview.md) | `[done]` | 新增 `cursor`（提交选卡 + 首次工具原子交付）与 `factory`（原生逐轮注入 + 旧版配置合并），升级细粒度安装器与并发验收测试 |
