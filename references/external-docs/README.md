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
| [Agent Memory 体系与原理（上下篇）](./agent-memory-primer/README.md) | [上篇](https://linux.do/t/topic/3236449) / [下篇](https://linux.do/t/topic/3312539)（LINUX DO） | 2026-12-07 | Agent Memory 认知分类、上下文工程、通用四组件三数据流、五大实现路线与评测体系对标 | 已沉淀，改进项待立项 |

## 采纳记录

- **2026-12-07**（[agent-memory-primer/notes.md](./agent-memory-primer/notes.md)）：完成与 `pro-memory v0.3.0` 架构对标，确认延续“黑盒窄接口 + 透明有界 Markdown + SQLite/FTS5 本地底座 + 软失效”，并梳理出 P0～P2 候选改进项（整理器历史冲突召回、写入护栏与溯源、数据/指令权限隔离、本地评测集、独立维护流等），待确认优先级后转入 `plans/`。
