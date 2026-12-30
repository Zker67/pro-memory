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
| [按工作目录控制记忆](./2026-12-30-folder-rules/00-overview.md) | `[done]` | 跨客户端按目录控制收录、提炼和注入，默认包含子目录 |
| [2026-12-30 原生记忆工作台重构](./2026-12-30-native-workbench/00-overview.md) | `[done]` | [实现与实测](./2026-12-30-native-workbench/09-implementation-report.md) · [差距审查](./2026-12-30-native-workbench/01-audit.md) · [界面与交互](./2026-12-30-native-workbench/02-experience.md) · [四阶段实施与验收](./2026-12-30-native-workbench/03-delivery.md)。识别本机正在使用的记忆、重构阅读界面、验证检索可靠性、完善纠错和采纳 |
| [2026-12-30 v0.4.0 发布](./2026-12-30-codex-background/02-release.md) | `[done]` | 统一版本，完成 Windows x64 发布准备与回归检查 |
| [2026-12-30 日常召回验收](./2026-12-30-codex-background/01-recall-check.md) | `[done]` | 核对在用候选版，日常测 1、2、4 路，多开测 8、16 路，最高 16 路 |
| [2026-12-30 Codex 后台请求过滤与安装](./2026-12-30-codex-background/00-overview.md) | `[done]` | 过滤 Codex 后台建议，独立管理提炼与注入，候选版已安装并核对本机历史 |
| [2026-12-29 独立采集、会话历史与跨客户端记忆](./2026-12-29-cross-client-memory/00-overview.md) | `[partial]` | 第一阶段仅用文件监听和增量补扫采集本机会话，Hook 保留注入和召回。[排查召回超时与真实客户端验收](./2026-12-29-cross-client-memory/10-performance-and-native-check.md)。[采集收尾与会话阅读](./2026-12-29-cross-client-memory/11-finish.md) · [Wake 客户端核对表](./2026-12-29-cross-client-memory/12-client-coverage.md) · [会话工作台 P0 与 P1](./2026-12-29-cross-client-memory/13-history-workbench.md) · [CLI、MCP 与 Skill 按需查历史](./2026-12-29-cross-client-memory/14-agent-history.md) · [历史检索 P0 与 P1](./2026-12-29-cross-client-memory/15-history-search.md) · [单次 CLI、短词与差集复核](./2026-12-29-cross-client-memory/16-history-followup.md) · [单次启动与并发召回](./2026-12-29-cross-client-memory/17-startup-and-contention.md) · [新版适配与验收](./2026-12-29-cross-client-memory/18-upstream-coverage.md) · [P0 与 P1 逐项复核](./2026-12-29-cross-client-memory/19-source-and-workbench-parity.md) · [CLI、Skill 与 MCP 一致性](./2026-12-29-cross-client-memory/20-agent-interfaces.md) · [单次命令与并发尾延迟](./2026-12-29-cross-client-memory/21-history-latency.md) · [开场全局记忆、各端原生记忆查看、跨端读写与纠错](./2026-12-29-cross-client-memory/03-shared-memory.md)，[跨端来源和统一检索复核](./2026-12-29-cross-client-memory/22-unified-search.md) · [原生记忆库 P0 和 P1](./2026-12-29-cross-client-memory/23-native-library.md) · [记忆工作台与聚合搜索面板](./2026-12-29-cross-client-memory/24-gui-workbench.md) · [原生记忆自动发现与按需读取](./2026-12-29-cross-client-memory/25-native-access.md) · [前三阶段替换验收](./2026-12-29-cross-client-memory/26-release-gate.md)，后续交付网页 AI 接入 |
| [2026-12-29 一次性授权与长期约束](./2026-12-29-temporary-authorization/00-overview.md) | `[done]` | 隔离临时许可及其附带限制，验证持久规则与召回路径 |
| [2026-12-29 全局记忆边界与纠错](./2026-12-29-global-scope/00-overview.md) | `[done]` | 完成全局审计、用户原话校验、跨项目纠错和档案增量更新，验证发送路径与缓存前缀 |
| [2026-12-29 Jev 输入精简与用量统计](./2026-12-29-jev-input/00-overview.md) | `[done]` | 保留完整候选，20 对真实接口测试节省 17.35% 输入，按请求阶段核账，隔离验证延迟和输出稳定性 |
| [2026-12-28 召回延迟、注入质量与缓存验证](./2026-12-28-recall-latency/00-overview.md) | `[done]` | 合并决策请求、按来源去重、复用开场连接，补充分宿主采纳统计与缓存核验脚本 |
| [2026-12-22 全局服务启停、开机自启与按宿主禁用开关](./2026-12-22-service-control-and-host-toggle/00-overview.md) | `[done]` | 新增 `service.enabled` 与 `hosts.disabled` 全链路控制、CLI `service` / `hooks enable\|disable`、桌面端系统托盘、开机自启、服务启停与逐宿主开关 |
| [2026-12-16 Codex Hook 0 覆盖率排查修复与 `doctor` 覆盖率审计](./2026-12-16-codex-hook-and-coverage-audit/00-overview.md) | `[done]` | 排查并修复近 7 天 Codex 0/110 未触发 Hook 的根因；在 `doctor` 新增只读 `host_coverage` 检查项对照 `wake.db` 与 `state.db` 消除假绿灯（2 阶段） |
| [2026-12-16 Hub 轻静态头与首轮子项目挂载 + 提炼写入收紧](./2026-12-16-hub-light-header-and-distill-tightening/00-overview.md) | `[done]` | `role=hub` 开场改轻静态头、首轮命中子项目后按需挂载核心笔记；收紧提炼 Prompt 拒写短命进度快照并将默认 `planned` TTL 压至 7 天（2 阶段） |
| [2026-12-16 同步管道健壮性修复](./2026-12-16-sync-pipeline-resilience/00-overview.md) | `[done]` | 同步锁 PID 存活校验与空闲等待礼貌让锁；CLI/GUI 补齐挂起批次查看与丢弃出口；`filter.go` 补全 Wake 无前导空格及尾部工具调用壳剥离（3 阶段） |
| [2026-12-16 桌面工作台按 Kioku 布局重构](./2026-12-16-kioku-style-workbench/00-overview.md) | `[partial]` | 参照 `lonelyman0108/kioku` 的界面结构：顶栏页签 + 三栏工作台（导航 / 列表 / 详情）+ 原位编辑与历史 + 整理审校台 + 纸墨令牌；补跨作用域查询、取代式编辑、恢复、体检忽略和 CLI `edit` / `restore`（5 阶段） |
| [2026-12-16 MyGo 原生 UI 图形化工作台](./2026-12-16-mygo-native-gui/00-overview.md) | `[partial]` | 独立 `gui/` 子模块（最新 MyGo 原生 `ui` 包，零 WebView/Node）+ 根模块 `pkg/app` 薄门面，交付记忆/快照、体检瘦身、项目场域与设置 Hook 四页桌面工作台（4 阶段）；页面结构已由「桌面工作台按 Kioku 布局重构」替换 |
| [2026-12-16 Kioku 启发升级计划](./2026-12-16-kioku-inspired-upgrades/00-overview.md) | `[done]` | 吸收 `lonelyman0108/kioku` 的召回采纳归因、防复活墓碑、`planned` TTL、零成本体检与开场索引槽、`realm` 隔离、`search --exact`、评测指标及 LLM/脱敏韧性（4 阶段） |
| [定时任务提示词过滤](./2026-12-12-scheduled-prompts/00-overview.md) | [done] | 按运行来源和提示词过滤自动化输入 |
| [内容审核批次拆分](./2026-12-12-policy-split/00-overview.md) | [done] | 隔离被拒绝的单条整理输入并保留来源 |
| [项目失败隔离与积压续跑](./2026-12-12-sync-recovery/00-overview.md) | [done] | 持久化项目任务、失败退避与后台续跑 |
| [2026-12-07 跨项目记忆路由、调取与总目录分流](./2026-12-07-cross-project-memory/00-overview.md) | `[done]` | 升级 `projects` 注册表与通用冷启动（`project`/`hub`/`reference`），支持读侧两层注入跨项目按需翻卡及写侧 Hub 总目录向子项目精准分流 |
| [2026-12-07 决策模型（Jev）召回与跨项目路由效果优化](./2026-12-07-decision-model-optimization/00-overview.md) | `[done]` | 独立 `Noul` 相关性精筛取代 `how_many`、结构化 JSON `state` + 短 ID 去冗余、混合候选池、防误短路路由、`--explain` 诊断与离线 Golden Eval |
| [2026-12-07 扩展 Hook 宿主支持：Cursor 与 Factory Droid](./2026-12-07-cursor-factory-hooks/00-overview.md) | `[done]` | 新增 `cursor`（提交选卡 + 首次工具原子交付）与 `factory`（原生逐轮注入 + 旧版配置合并），升级细粒度安装器与并发验收测试 |
