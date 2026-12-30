# MemoDock（记忆坞）源码对照

[返回参考仓库](../README.md) · [两版差异与实际缺项](delta.md)

[2026-12-30 第三阶段复核](../2026-12-30-shared-memory.md#记忆坞的项目授权与提案)记录了项目授权、证据指纹、重复提交及多端纠错的处理方式。

## 当前参考

2026-12-29 核对 [v0.0.30](https://github.com/Evvvvvvvan/MemoDock/releases/tag/v0.0.30) 与默认分支，两者当时都指向 [`b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa`](https://github.com/Evvvvvvvan/MemoDock/tree/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa)。已检查本地源码快照及 [Apache-2.0](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/LICENSE) 和 [NOTICE](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/NOTICE)，未运行上游程序。与旧版相差 12 个提交。优先关注多账号目录与切换来源时的会话完整性。Alma 新增的是文件导入和旧档关联。CLI 的检索和按需读取在本项目已有对应功能，详见[逐项对照](delta.md)。

## 首轮参考与历史基线

2026-12-29 查阅 [作者介绍](https://linux.do/t/topic/3405129) 和 [Evvvvvvvan/MemoDock v0.0.29](https://github.com/Evvvvvvvan/MemoDock/tree/f2d3284c26e9386354abf40a47ef573d6eee62a5)。对照基线为 pro-memory `17a1ac2`。仅核对源码和文档，未运行 MemoDock。[源码复用清单](../../../plans/2026-12-29-cross-client-memory/05-source-reuse.md)记录初始选型及依赖边界。已对照本机来源清单和各类 `collect*.go` 的消息结构，独立实现[本机读取与会话定位](../../../plans/2026-12-29-cross-client-memory/11-finish.md)。网页扩展、配对协议及原生迁移未接入。

### 首轮说明与早期帖子的差异

[该版中文说明](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.29/README.zh-CN.md#支持的平台)列出 15 个网页平台、15 个本机来源和 13 个原生会话写入目标。帖子发布时后两项为 12 和 11。Trae CN 与 Grok Bot 只支持草稿续聊，Antigravity 写入仍属实验功能。来源数量不代表每个来源都能自动读取全部历史。

### 首轮选型依据

下表 Go 文件均位于上游 [packages/desktop/viva/backend](https://github.com/Evvvvvvvan/MemoDock/tree/v0.0.29/packages/desktop/viva/backend)。

| 环节 | 上游源码与行为 | 对 pro-memory 的意义 |
| --- | --- | --- |
| 本机历史 | `collect.go` 的 `LocalAgents`、`collectOne` 与 `source_inventory.go` 维护来源清单，区分未变、部分成功和需重读，考虑 SQLite WAL 变化 | 提取 `collect_codex.go` 与 `collect_text.go` 中可独立测试的解析逻辑，接入自有采集层和索引 |
| 网页与导出包 | [扩展适配器](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.29/packages/extension/src/content/adapters/index.ts)按网址或页面特征选取解析器。`http.go` 负责本机配对。`import_chat.go` 和 `import_gemini.go` 处理 ChatGPT、Claude、DeepSeek 导出及 Gemini 活动 | 区分页面可见片段和历史补录。扩展首次选择保存方式，网页回填前提示网站可能立即读取草稿 |
| 去重与检索 | `store_upsert.go` 分开处理本机消息与网页片段，网页合并考虑重复编号、角色、正文唯一性和流式增长。`store_schema.go`、`index_search.go` 将会话全文检索与消息定位结合 | 同一来源多次截取不能覆盖缺失的上文。查询结果要能回到具体消息 |
| 记忆建议 | `memory.go` 的 `ProposeProjectMemory` 先核对项目、会话和消息序号，再记入待审候选。`project_mcp.go` 提供 6 个项目工具，`mcp.json` 定义 10 个全库工具 | 复用候选审核与证据核对方式。全库连接的项目过滤不足以承担权限隔离 |
| 原生迁移 | `session_import.go` 检查目标库与可写条件。Windows 下 `codex_import_windows.go` 按来源和目录生成稳定目标，避免覆盖并回读核对 | 排除原生会话迁移，跨端写入集中在 pro-memory 共享记忆 |

### 对照本项目原始基线

- 基线 `17a1ac2` 的[采集入口](../../../cmd/pro-memory/sync_batch.go)在自动模式合并可用的 Wake 与 Hook 队列。[第一阶段](../../../plans/2026-12-29-cross-client-memory/01-collection.md)改为文件监听和增量补扫，Hook 仅保留注入和召回。[整理预处理](../../../internal/collector/collector.go)会合并用户消息、去重并可折叠过程回复，空项目键还会归入全局分组。直接复用整理结果会丢失原始轮次，也不适合接收未归类网页。
- [存储层](../../../internal/store/store.go)的全文索引面向事实。[整理器](../../../internal/llm/consolidator.go)能拿到会话身份，但事实的来源类别不足以定位当时的某条消息。需要独立的消息证据关联。
- [全局准入](../../../internal/llm/scope_guard.go)与[独立偏好佐证](../../../internal/store/preference_evidence.go)已有用户原话及适用条件校验。跨端共享可沿用现有全局档案，尤其要避免把同一对话在多端的副本重复计为佐证。

## 使用边界

上游自有代码采用 [Apache-2.0](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/LICENSE)，另有 [NOTICE](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/NOTICE) 和第三方组件各自的许可。源码快照仅用于本地对照，没有把上游代码、图标或依赖加入产品。后续如移植代码，需单独核对来源、变更标注与许可文件。
