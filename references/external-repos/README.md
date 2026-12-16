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

| 仓库 | commit/release | license | 参考范围 | 状态 |
|---|---|---|---|---|
| [lonelyman0108/kioku](./lonelyman0108__kioku/README.md) | `4634f1a` (2026-12-14) | Apache-2.0 | 召回采纳归因、防复活墓碑、结构体检与开场索引槽、`realms` 隔离、`exactSearch`、评测指标、`<think>`/JSON 解析与查询脱敏；桌面界面结构与纸墨令牌 | 借鉴思路（[机制已实现](../../plans/2026-12-16-kioku-inspired-upgrades/00-overview.md)；[界面已实现，待验收](../../plans/2026-12-16-kioku-style-workbench/00-overview.md)） |

## 使用边界

- 先记录结构、接口和设计取舍，再决定是否借鉴。
- 复制代码前必须确认许可证、来源标注和维护成本。
- 当前项目的最终实现事实应写入 `docs/` 或源码，不以外部仓库说明为准。
