# kioku 的版本差异与当前实现

> 历史对照保留当时的代码行为。后续输入预算和查询提示见[第一阶段新版适配与质量验收](../../../plans/2026-12-29-cross-client-memory/18-upstream-coverage.md)。

[返回参考笔记](./README.md) · [外部仓库](../README.md) · [原实施计划](../../../plans/2026-12-16-kioku-inspired-upgrades/00-overview.md)

2026-12-29 核对。原参考点到最新默认分支共有 **10 个提交，净变化为 3 个文档文件、增加 46 行，运行时代码净变化为零**。没有因版本落后漏掉已保留的检索、提炼或并发修复。[GitHub 完整比较](https://github.com/lonelyman0108/kioku/compare/4634f1a4607486d86089f41a53b243180bee4d25...87b0f8b279d99d6dcde37173e47d969171f856b6)

## 版本核对

| 比较区间 | 提交数 | 净差异 |
| --- | ---: | --- |
| [旧参考点 `4634f1a` 到正式版 `8e4cde1`](https://github.com/lonelyman0108/kioku/compare/4634f1a4607486d86089f41a53b243180bee4d25...8e4cde14248b30249ce3f1c5fdf617cc7234de05) | 1 | 2026-12-16 发布 [v1.5.0](https://github.com/lonelyman0108/kioku/releases/tag/v1.5.0)，只更新 `CHANGELOG.md`，增加 44 行。发布说明中列出的产品功能在旧参考点已经存在。 |
| [正式版到最后一个实验 `aaba581`](https://github.com/lonelyman0108/kioku/compare/8e4cde14248b30249ce3f1c5fdf617cc7234de05...aaba5815740fe522b38c0f3cfe99428c4232cef2) | 7 | #334–#340 曾改动 86 个文件，涉及向量写回、摘要、整理和排序等。 |
| [回滚 #341](https://github.com/lonelyman0108/kioku/pull/341) | 1 | 回滚后的 `d6cf225` 与正式版[文件树差异为零](https://github.com/lonelyman0108/kioku/compare/8e4cde14248b30249ce3f1c5fdf617cc7234de05...d6cf2255f45091a890e4335ad75657a40f50885e)。不能据此判断实验本身的效果。 |
| [回滚后到 main `87b0f8b`](https://github.com/lonelyman0108/kioku/compare/d6cf2255f45091a890e4335ad75657a40f50885e...87b0f8b279d99d6dcde37173e47d969171f856b6) | 1 | `AGENTS.md` 和 `CONTRIBUTING.md` 各增加 1 行协作规范。 |

## 值得补看的既有做法

- **按轮分配提炼输入。** kioku [现行摘要输入](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/extraction/prompt.ts#L95-L194)先保留近期轮次，在剩余额度中扩展较长回复。pro-memory [单条清洗](../../../internal/collector/filter.go#L336-L357)上限为 1,500 个字符，[整理输入](../../../internal/llm/consolidator.go#L1011-L1016)再限制为前 16,000 个字符。长批次末尾的修正可能落在截断区。值得增加“长日志之后用户撤销或更正”的测试，验证最终模型能看到哪些约束。这里只核对了代码，未断定真实数据已经漏提。历史索引与提炼输入的长度限制分开判断。
- **分组评测。** 对 [kioku 固定语料](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/recall/__tests__/fixtures/retrievalEvalCorpus.json)本地计数为 129 条记录、64 个相关查询、5 个无关查询。64 个查询包括 32 个基础查询，多答案、近重复、双链及场景冲突各 8 个。pro-memory 已有[多候选与低置信度测试](../../../internal/recall/eval_test.go)及[近重复、无关静音和跨场域隔离测试](../../../internal/recall/eval_kioku_test.go)。可补充跨客户端同词不同项目、用户前后纠正、多条同时正确的固定样本。分别记录正确项召回、错误场域泄露和前五排序，避免只看总命中率。
- **采纳归因和启动边界。** [常驻索引](../../../internal/hook/runtime.go)、[提炼时反馈被使用的事实](../../../internal/llm/consolidator.go)和[记忆列表排序](../../../gui/views/memories/list.go)已有对应能力。kioku 的[召回实现](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/recall/recall.ts)在服务进程内并行查询。它无法直接解释 Windows 新进程创建或 SQLite 写锁延迟。对应问题应看 [pro-memory 并发回归](../../../internal/hook/contention_test.go)和[本次启动与召回测试](../../../plans/2026-12-29-cross-client-memory/17-startup-and-contention.md)。

## 已撤回的七个改动

下表只记录可重新验证的思路。所有改动都已在 #341 撤回，未计为正式版能力。原参考的 Apache-2.0 许可与 [NOTICE](../../../NOTICE) 归属继续适用。本次只读核对，未运行第三方代码。

| 上游实验 | 对 pro-memory 的意义 |
| --- | --- |
| [#334 在途向量写回](https://github.com/lonelyman0108/kioku/pull/334) | 现有历史索引按版本核验，消息认领前也会[重查版本冲突](../../../cmd/pro-memory/sync_batch.go)。可借用“旧任务晚于新结果返回”的用例。无须为此新增向量服务。 |
| [#335 建议失效与锁顺序](https://github.com/lonelyman0108/kioku/pull/335) | 上游处理 PostgreSQL 多行锁及摘要进度。本地更相关的是 SQLite 写事务与[投递回执](../../../internal/store/prompt.go)的先后顺序，重点验证中断重试和未送达时不消耗。 |
| [#336 显式筛选零命中提示](https://github.com/lonelyman0108/kioku/pull/336) | [本地历史搜索](../../../internal/history/reader.go)在结果过多时提示收窄，可补充“当前指定条件下无结果”的说明。不得自动扩大读取授权。 |
| [#337 按需检索活跃摘要](https://github.com/lonelyman0108/kioku/pull/337) | 已可[按需查历史原话](../../../docs/history.md)。额外检索会话摘要是独立需求，会增加数据维护成本。 |
| [#338 双场景摘要与输入预算](https://github.com/lonelyman0108/kioku/pull/338) | 实验进一步调整用户消息与回复的配额。优先验证长批次保留用户修正的需求，继续只走一轮提炼。 |
| [#339 后台整理预算调度](https://github.com/lonelyman0108/kioku/pull/339) | 可验证繁忙项目是否持续挤占其他项目的整理机会。与前台 Hook 的 150 毫秒限制分开衡量。 |
| [#340 分阶段排名诊断](https://github.com/lonelyman0108/kioku/pull/340) | [现有决策诊断](../../../internal/recall/jev.go)已记录候选和分数。可在离线评测补充正确项在候选、过滤和重排阶段丢失的原因，避免把向量融合策略直接套入本地词法检索。 |
