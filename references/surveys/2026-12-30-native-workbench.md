# 原生记忆能否像会话一样浏览、定位和核实

[外部参考](../README.md) · [计划](../../plans/2026-12-30-native-workbench/00-overview.md)

2026-12-30。范围为 Windows 本地原生工作台。要求按需读、可撤权、不自动注入。沿用[三仓版本与差异](../external-repos/2026-12-30-shared-memory.md)、[联查记录](../external-repos/2026-12-30-unified-search.md)和[逐端适配清单](../external-repos/2026-12-30-native-library.md)。上轮主要检查文件、授权和检索服务，这次从实际页面反查组件和事件。

## 查验方式

用 GitHub 最新正式版跳转及远端 HEAD 复核索引。三份本地归档根目录均与最新主分支完整提交相符。直接读归档内工作台、列表、阅读器和证据定位源码，未启动上游应用。Stars 取 GitHub 页面显示约数，仅作记录。未引入代码或依赖。

| 开源项目 | 正式版 / 主分支 | 许可 / Stars | 相关性与精读范围 | 对本项目的影响 |
|---|---|---|---|---|
| [Wake](https://github.com/iAmCorey/Wake) | v0.11.8 / [a728a58](https://github.com/iAmCorey/Wake/tree/a728a5841b181d6869ebcbf44b7525bada86e594) | MIT / 1.7k | 高，原生记忆页、会话共用组件、刷新选中 | 主参考，影响页面框架、列表和阅读 |
| [记忆坞](https://github.com/Evvvvvvvan/MemoDock) | v0.0.30 / [b7be0a0](https://github.com/Evvvvvvvan/MemoDock/tree/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa) | Apache-2.0 / 146 | 高，项目记忆概览、原文定位、失效处理 | 用于证据核对，项目内确认记录与外部文件权限不同 |
| [kioku](https://github.com/lonelyman0108/kioku) | v1.5.0 / [87b0f8b](https://github.com/lonelyman0108/kioku/tree/87b0f8b279d99d6dcde37173e47d969171f856b6) | Apache-2.0 / 20 | 高，筛选、行摘要、目录、键盘和编辑保护 | 用于浏览和纠错，与自管服务的版本历史分开 |

## 从参考实现到验收动作

| 参考实现与观察 | 取舍 | 如何证明做到了 |
|---|---|---|
| Wake [查询与刷新](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake/src/workbench/memory.rs#L207-L370)按 key 恢复选择，对照内容标记决定重读，异步结果须匹配当前选择 | 延续稳定定位，同时复核授权和版本。保留本项目首次未选择时不加载正文的约定 | 先点慢来源再点快来源，晚到结果不会覆盖当前项。撤权后刷新不会闪回旧文 |
| Wake [筛选条、项目和客户端计数](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake/src/workbench/memory.rs#L418-L535)与[列表行](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake/src/workbench/memory.rs#L550-L625)复用会话组件 | 共用栏位、清除动作和时间分组。本项目需组合条件，不能让换客户端悄悄扩大项目范围 | 缩窗后仍能看到生效条件，清除筛选不越过当前范围 |
| Wake [阅读头、详情栏与分组](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake/src/workbench/memory.rs#L629-L748)复用会话阅读框架，正文渲染 Markdown，用户记忆单列 | 来源信息按需展开。全局存放的线程库也有项目内容，不能按全局路径把所有线程置顶 | 打开长文，仍可看到列表、章节、来源，同一会话不会占满连续多行 |
| 记忆坞 [MemoryOverview](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/src/components/MemoryOverview.tsx#L101-L164)先限定有效集，再显示各类型计数，点内容看原文 | 学习可点的分类与来源。原生材料可能同时含两类内容，需要按条目并集计总量 | 有摘要也有记忆的线程，两类各能找到，合计只算一次 |
| 记忆坞 [ProjectRelay](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/src/components/ProjectRelay.tsx#L134-L182)恢复选择时排除失效证据，[resolveEvidence](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/src/evidence.ts#L18-L40)核实会话、消息和内容或时间 | 只有线程证据时只打开线程。复用本地引用和版本，避免持久保存原文副本 | 重同步后消息序号重复，不跳错句。原件缺失仍可回结果 |
| kioku [MemoriesPage](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/web/src/pages/MemoriesPage.vue#L721-L771)为输入法、弹窗和输入框让出键盘事件，[MemoryListRow](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/web/src/components/MemoryListRow.vue#L96-L107)优先展示命中片段 | 搜索时保留命中行，平时用已有元数据。中文选词时不移动选中项 | 输入法选词、箭头换行、回车打开、Esc 逐层返回互不抢键 |
| kioku [紧凑目录](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/web/src/components/MemoryCompactToc.vue#L30-L71)按标题和序号跳转，[编辑器](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/web/src/components/MemoryEditor.vue#L349-L388)分开处理未保存内容和新版本 | 目录基于已读结构和可信章节，锚点用版本与原文偏移。冲突后保留本人草稿，废弃旧确认 | 同名章节能分别定位。弹窗期间原件变化时不能覆盖新版本 |

## 结论及排除项

1. 从同一个页面框架派生两种阅读任务。会话按消息导航，记忆按文档、章节和证据导航。优先使用仓内 MyGo 组件。
2. 来源能力、当前可见记录、当前检索完成度分别统计。用真实混合分布复验，以能找到目标、能解释缺项、能回到原处判定完成。
3. 不引入 Wake 的正文落库和离线原文回退，避免过期或撤权内容再现。不移植记忆坞的语义模型、活动图及接力流程，不引入 kioku 的服务端批量修改、完整修订库或前端依赖。这些能力超出本次原生阅读与纠错范围。

已采用共用三栏、按稳定引用恢复、来源分类、证据双向核实、文档查找和写入冲突保稿。参见[实现与验收结果](../../plans/2026-12-30-native-workbench/09-implementation-report.md)和[性能实测](../../plans/2026-12-30-native-workbench/05-performance.md)。
