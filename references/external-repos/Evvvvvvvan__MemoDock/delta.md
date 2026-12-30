# MemoDock 0.0.29 到 0.0.30 的变化

> 以下保留实施前的差异记录。当前适配范围和验证结果见[第一阶段新版适配与质量验收](../../../plans/2026-12-29-cross-client-memory/18-upstream-coverage.md)。

[返回参考笔记](README.md) · [参考仓库索引](../README.md) · [本机来源核对表](../../../plans/2026-12-29-cross-client-memory/12-client-coverage.md)

2026-12-29 核对了 [0.0.30 发布说明](https://github.com/Evvvvvvvan/MemoDock/releases/tag/v0.0.30)、[两版比较](https://github.com/Evvvvvvvan/MemoDock/compare/f2d3284c26e9386354abf40a47ef573d6eee62a5...b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa)及对应源码。发布标签和当时默认分支都指向 [`b7be0a0`](https://github.com/Evvvvvvvan/MemoDock/tree/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa)。与上次记录的 `f2d3284` 相比，新增 **12 个提交、85 个变更文件**，其中 20 个新增、65 个修改。以下是静态对照，没有构建或运行上游程序。

## 哪些数量变了

[旧版平台列表](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.29/README.zh-CN.md#支持的平台)和[新版平台列表](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/README.zh-CN.md#L223-L281)的 15 个网页平台、15 个本机来源、13 个原生会话写入目标均未增加。项目 MCP 仍有 6 个工具，全库 MCP 仍有 10 个。早期介绍中的 12 个本机来源、11 个写入目标在 0.0.29 时已过时。

pro-memory 的[来源注册表](../../../internal/config/sources.go)能对应这 15 个本机来源。数量相同不表示接入方式相同，如 Trae CN 当前只读取交接记录。上游新增的 Alma 文件导入不计入自动同步，也不能据此推断本机安装的 Alma 会话已可搜索。

## 这次值得补看的五项变化

发布说明列出三项新增、一项体验优化和一项修复。下面按其原有分类核对，缺少一项入口不代表所有底层能力都缺失。

| 变化 | 0.0.30 的做法 | pro-memory 的覆盖与差距 |
|---|---|---|
| 多账号目录 | [允许的客户端](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/common.go#L146-L148)为 Claude Code、Antigravity。每个来源[最多增加 20 个目录](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/extra_sources.go#L31-L120)，解析真实路径并检查资料目录重叠，写回前可选目标库。 | [授权配置](../../../internal/config/native.go#L74-L123)每个来源 ID 只对应一个根。Antigravity 同一根内可识别多个实例，还不能给同一客户端的多个独立账号根分别授权和撤权。原生会话写回不在当前采集范围。 |
| Alma 文件导入 | [解析器](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/import_alma.go#L43-L103)识别单条或多条对话 JSON，以及[恰含一份 `threads.json` 的 ZIP](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/import.go#L64-L111)。只收录同一线程的用户和助手文字。 | 暂无 Alma 导出包入口。若后续接入，应明确标注为手动历史导入，并验证工具调用、内部推理和附件不会进入提炼。 |
| 项目 CLI | [命令入口](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/agent_cli.go#L172-L284)默认关闭，仅限本地项目。支持按来源检索、会话分页、按游标看变化、溯源及提交待审记忆。提交时在写事务内再次检查授权。 | [历史 CLI 与 MCP](../../../docs/history.md)已有按来源搜索、分页、上下文、消息定位、按需读取及授权检查。尚无等价的项目变化游标和带证据待审写入入口。记忆建议原先就有 MCP 能力，这次新增的是 CLI 入口。 |
| 旧 Alma 档案关联 | [首次关联](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/import_alma.go#L105-L139)核对旧消息身份、角色、正文和顺序，后续导入才允许续写。不可仅比较数量。 | 暂无旧档关联。与 Alma 导入应视作同一条功能链，避免当成第二个新客户端。若接入，应验证保留标题、收藏和原始消息证据。 |
| 跨来源较短副本 | Claude Code 和 Antigravity 的[来源路径改变时](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/store_upsert.go#L641-L649)，按[整段消息序列](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/extra_sources.go#L11-L29)核对外部 ID、角色、正文前缀和条数。[测试](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/extra_sources_test.go#L393-L444)另验同名、改名、删除及显式重扫。 | [单条消息覆盖规则](../../../internal/store/native.go#L237-L264)和[较短镜像测试](../../../internal/store/native_checkpoint_test.go#L144-L163)已保护同 UID 的较长正文，并允许同源编辑。尚缺多账号切换下的整段连续性验证。现有 [Cursor 与千问办公的双来源优先级](../../../internal/store/native_slots.go)不能替代这项验证。 |

## 实施取舍

1. 采集优先核对多账号授权和重复会话。跨根需要授权范围、账号和消息身份三者一致的证据。应覆盖同一会话被复制或改名、独立账号会话 ID 碰撞、正文分叉、短副本再追加、单侧撤权与撤回。撤权后必须重新按有效授权筛选可见内容。旧账号独有的消息不可因其较长继续展示。已有提炼认领记录需保持有效。
2. Alma 导入与旧档关联适合一起评估。[跨端共享记忆](../../../plans/2026-12-29-cross-client-memory/03-shared-memory.md)阶段可参考变化游标和待审提案。网页扩展和原生会话迁移早已存在，不应计作本次新增遗漏。
3. Windows 单次性能应按实际进程链比较。MemoDock 的 [Windows 打包脚本](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/build-windows.py#L190-L196)构建[命令行启动器](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/cmd/launcher/main_windows.go#L11-L26)，再以 `--agent-cli` 运行[主程序](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/main.go#L61-L74)。普通查询走[只读快照](https://github.com/Evvvvvvvan/MemoDock/blob/v0.0.30/packages/desktop/viva/backend/sqlite.go#L241-L255)。仅看启动器大小无法判断端到端延迟。pro-memory 继续使用自己的检索与授权实现。
