# 外部仓库

> 本目录记录可参考的外部代码库、参考实现和对比分析。

## 建议结构

重要仓库可以按 `owner__repo` 建子目录：

```text
references/external-repos/
├── README.md
└── owner__repo/
    ├── README.md        # 仓库 URL、commit、license、为什么参考
    ├── structure.md     # 上游目录结构和关键模块
    ├── comparison.md    # 与当前项目的差异和可借鉴点
    └── patches/         # 可选，仅放补丁说明，不放 vendored 仓库
```

## 仓库索引

[2026-12-30 原生记忆工作台复查](../surveys/2026-12-30-native-workbench.md)核对下表三仓最新提交，补充 Wake 记忆阅读框架、记忆坞证据定位和 kioku 长文导航与冲突处理。已用于[工作台实现及回归验证](../../plans/2026-12-30-native-workbench/09-implementation-report.md)。

[2026-12-30 原生记忆接入与验收](2026-12-30-native-library.md) · [客户端核查 A](2026-12-30-harness-a.md) · [客户端核查 B](2026-12-30-harness-b.md) · [客户端核查 C](2026-12-30-harness-c.md)

[2026-12-30 跨端联查对照](2026-12-30-unified-search.md)逐项标出组合搜索、项目与原生来源、纠错和证据的实现入口。

[2026-12-30 第三阶段源码复核](2026-12-30-shared-memory.md)记录了三个仓库的正式版与默认分支、原生记忆读取、候选审核、跨端纠错和许可范围。

| 仓库 | commit/release | license | 参考范围 | 状态 |
|---|---|---|---|---|
| [iAmCorey/Wake](./iAmCorey__Wake/README.md) | `v0.11.8` · HEAD `a728a58` | MIT | 本机采集、会话浏览、CLI 与 MCP | [版本差异及部分覆盖项](./iAmCorey__Wake/delta.md) |
| [Evvvvvvvan/MemoDock](./Evvvvvvvan__MemoDock/README.md) | `v0.0.30` · HEAD `b7be0a0` | Apache-2.0 | 多账号、网页适配器、片段合并、记忆建议 | [导入与来源切换](./Evvvvvvvan__MemoDock/delta.md) |
| [lonelyman0108/kioku](./lonelyman0108__kioku/README.md) | `v1.5.0` · HEAD `87b0f8b` | Apache-2.0 | 召回归因、墓碑、体检、隔离、评测、查询脱敏、工作台 | [实验与撤回](./lonelyman0108__kioku/delta.md) · [机制实现](../../plans/2026-12-16-kioku-inspired-upgrades/00-overview.md) · [界面实现](../../plans/2026-12-16-kioku-style-workbench/00-overview.md) |

[2026-12-29 三仓对照和本机影响](2026-12-29-review.md)记录了本表的核对时间和依据。

## 再次参考时

1. 分别查上游默认分支的完整提交和最新正式版。按提交下载源码快照，核对归档根目录的提交号，确认本次要看的实现和测试都在。正式版与默认分支不同时检查两者差异。
2. 用上次记录的提交做基准，对照变更文件、注册表、发布说明和撤回记录。更新本表及各子目录的来源、许可和差异。上游无法核实时注明已知版本和日期。
3. 运行对照另记可执行文件的版本、哈希和数据范围。已有本机版本仅作历史基线，性能测试在隔离目录进行。

## 使用边界

- 先记录结构、接口和设计取舍，再决定是否借鉴。
- 复制代码前必须确认许可证、来源标注和维护成本。
- 当前项目的最终实现事实应写入 `docs/` 或源码，不以外部仓库说明为准。
