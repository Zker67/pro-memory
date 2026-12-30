# 外部文档

> 本目录记录外部官方文档、标准、教程、论文或资料站点。

## 建议结构

重要资料可以按来源建子目录：

```text
references/external-docs/
├── README.md
└── source-slug/
    ├── README.md        # 来源、版本、许可、适用范围
    ├── structure.md     # 上游文档结构或目录摘要
    ├── notes.md         # 与当前项目相关的摘录和判断
    └── snapshots/       # 可选，小段合规摘录或本地生成摘要
```

只是一条轻量链接时，可以先登记在下面的表格；值得长期跟踪时再建子目录。

## 文档索引

| 名称 | 来源 | 版本/日期 | 用途 | 状态 |
|---|---|---|---|---|
| Wake CLI | [官方命令说明](https://github.com/iAmCorey/Wake/blob/v0.11.8/docs/cli.md#memories) | v0.11.8，2026-12-29 查阅 | 仅参考来源分类与检索体验。项目筛选仍可能附带用户级记忆和规则文件 | [已对照](../../plans/2026-12-29-cross-client-memory/02-history.md)，产品不调用其 CLI |
| [Agent Memory 体系与原理（上下篇）](./agent-memory-primer/README.md) | [上篇](https://linux.do/t/topic/3236449) / [下篇](https://linux.do/t/topic/3312539)（LINUX DO） | 2026-12-07 | Agent Memory 认知分类、上下文工程、通用四组件三数据流、五大实现路线与评测体系对标 | 核心 P0 已采纳落地，其余待评估 |

## 采纳记录

- **2026-12-07**（[agent-memory-primer/notes.md](./agent-memory-primer/notes.md)）：完成与 `pro-memory v0.3.0` 架构对标，确认延续“黑盒窄接口 + 透明有界 Markdown + SQLite/FTS5 本地底座 + 软失效”；其中 **整理前相关旧事实召回合并**、**写入信号护栏 + Markdown 滚动快照**、**召回注入参考数据与指令边界声明** 3 项已落地并同步至 [docs/api.md](../../docs/api.md)，其余中长期候选（本地评测集、独立维护流、`update_facts`、按认知类型衰减等）保留待实际使用一段时间后再评估。
