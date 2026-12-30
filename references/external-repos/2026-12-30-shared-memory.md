# 第三阶段的原生记忆、候选审核与跨端纠错参考

[返回外部仓库索引](README.md) · [阶段三方案](../../plans/2026-12-29-cross-client-memory/03-shared-memory.md) · [上次三仓复核](2026-12-29-review.md)

2026-12-30（北京时间）核对。**Wake 可参考原生记忆读取，记忆坞可参考提案与证据审核，kioku 可参考并发纠错和删除后的候选处理。** 下文是上游行为与选型依据。pro-memory 的实际进度以阶段方案、源码和验收记录为准。

补充对照见[跨端统一检索、项目路径和来源复查](2026-12-30-unified-search.md)。

## 版本与复核范围

通过 GitHub 的最新正式版页面确定标签，再分别解析标签与默认分支 `main`。链接固定到此次核对的提交。三个默认分支与现有本机归档根目录的完整提交号一致，无需另取新版。

| 仓库 | 最新正式版及提交 | 默认分支 | 与正式版的净差异 |
| --- | --- | --- | --- |
| [Wake](https://github.com/iAmCorey/Wake) | [v0.11.8](https://github.com/iAmCorey/Wake/releases/tag/v0.11.8) · [`faaaeee`](https://github.com/iAmCorey/Wake/commit/faaaeee05df9ad38605d4cd4d15205e93fb4d427) | [`a728a58`](https://github.com/iAmCorey/Wake/tree/a728a5841b181d6869ebcbf44b7525bada86e594) | [多 1 个提交，文件净差异为零](https://github.com/iAmCorey/Wake/compare/faaaeee05df9ad38605d4cd4d15205e93fb4d427...a728a5841b181d6869ebcbf44b7525bada86e594) |
| [MemoDock 记忆坞](https://github.com/Evvvvvvvan/MemoDock) | [v0.0.30](https://github.com/Evvvvvvvan/MemoDock/releases/tag/v0.0.30) · [`b7be0a0`](https://github.com/Evvvvvvvan/MemoDock/commit/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa) | [`b7be0a0`](https://github.com/Evvvvvvvan/MemoDock/tree/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa) | 同一提交 |
| [kioku](https://github.com/lonelyman0108/kioku) | [v1.5.0](https://github.com/lonelyman0108/kioku/releases/tag/v1.5.0) · [`8e4cde1`](https://github.com/lonelyman0108/kioku/commit/8e4cde14248b30249ce3f1c5fdf617cc7234de05) | [`87b0f8b`](https://github.com/lonelyman0108/kioku/tree/87b0f8b279d99d6dcde37173e47d969171f856b6) | [多 9 个提交，净差异仅 AGENTS.md 和 CONTRIBUTING.md](https://github.com/lonelyman0108/kioku/compare/8e4cde14248b30249ce3f1c5fdf617cc7234de05...87b0f8b279d99d6dcde37173e47d969171f856b6) |

本机 `_work/upstreams` 下的 `Wake-a728a58`、`MemoDock-b7be0a0`、`kioku-87b0f8b` 各保留 `source.tar.gz` 与部分展开的 `src`。按归档内相对路径逐字节比较，分别有 213、442、744 个已展开文件一致，无内容差异。只做源码和归档复核，未运行上游程序，未访问用户会话或记忆。

## Wake 的原生记忆读取

| 来源 | 上游实现 | pro-memory 的取舍 |
| --- | --- | --- |
| Codex 文件 | [来源枚举](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/codex.rs#L1552-L1607)区分 `memories/`、线程库、`AGENTS.md` 和 `rules/`。单独选中 `sessions` 时没有访问上层记忆的入口。 | 会话授权不能自动扩展成记忆授权。检索时标明原生记忆或客户端指令，避免把指令当成用户事实。 |
| Codex 线程 | [线程记录](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/codex.rs#L1213-L1316)按 `thread_id` 关联 `memories_1.sqlite` 的 `stage1_outputs`，读取 `rollout_summary` 与 `raw_memory`，缓存考虑 WAL。作者注明当时表为空，字段兼容性仍需样例验证。 | 同一线程的原文和摘要共享证据来源。库缺失、旧版缺表和读取失败要区分，不能用一次读取失败抹掉旧记录，也不能把过期记录当作当前证据。 |
| Claude Code | [目录展开](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L932-L961)按项目目录取 `memory/` 下的 Markdown。[目录授权](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/claude.rs#L1380-L1421)区分 Claude 主目录与单独的 `projects`。[归属推断](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/claude.rs#L488-L531)优先关联最近会话，缺少锚点时默认本机来源可能从磁盘根遍历反解。 | 只在授权内关联同一客户端、账号和项目。不能唯一确认时保留未归属状态，避免从文件系统根反推或把目录名当项目凭据。 |
| 来源开关与缓存 | [来源清单](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L1047-L1108)统一适配器、用户追加路径和禁用项。[文件缓存](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L1220-L1289)区分客户端与来源，并核对文件、关联会话和项目。 | 读取和确认候选都应核对当前授权。缓存失效、源暂不可用、用户撤权分开处理。撤权后不再返回来源原文。 |

## 记忆坞的项目授权与提案

- **授权。** [项目凭据](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/project_mcp.go#L19-L85)与全库配对分开，项目目录成员变化会使旧授权失效。[项目工具入口](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/project_mcp.go#L149-L189)使用服务端核定项目，个人条目不能通过项目原文接口直接展开。可借鉴范围复核。无需为本机只读入口新增常驻网络服务。
- **提交与去重。** [提案事务](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/memory.go#L78-L133)按项目、会话和消息序号重查原文，用消息身份、角色与内容等计算指纹。同一项目、证据、类型和摘要的重复请求复用候选，已有标记时要求人工核对。上游也接受助手消息。pro-memory 应保留[现有全局准入](../../internal/llm/scope_guard.go)与[偏好佐证](../../internal/store/preference_evidence.go)，同一会话的副本或助手复述不能增加独立证据数。
- **审核与读取。** [原文校验](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/relay_write.go#L128-L152)和[候选处理](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/relay_write.go#L213-L285)复核项目、指纹和已有标记，同批次相同证据发生冲突时要求逐条审核。单条可以修改摘要，决定之间可记录替代关系。[已确认记忆查询](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/memory.go#L184-L226)跳过待审、已替代及证据失效的内容，再按上限返回。
- **纠错与重复导入。** [附件补入后的重定位](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/relay_position.go#L5-L41)只在消息身份和内容保持一致时迁移序号与引用。[设备归档合并](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/device_archive.go#L697-L732)按本地消息重建指纹，已确认标记优先于待审提案，标记间用更新时间比较。跨端时钟可能不同，建议确认前比较目标事实版本和来源授权，版本变化后让用户重新核对。

## kioku 的纠错与撤回

[应用建议的事务](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/memory/service.ts#L1555-L1665)按固定顺序锁定目标，再检查建议是否仍待审、目标是否已删除、版本是否变化。修订草稿需要对应当前版本。[批量审核](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/memory/suggestionHelpers.ts#L312-L401)另有限制，包含凭据告警或高风险改写时不能快速通过。pro-memory 可借鉴提交时的版本检查，不直接移植数据库锁语法。

[彻底删除](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/memory/permanentDelete.ts#L12-L84)在同一事务内[驳回关联的待审建议](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/memory/suggestionHelpers.ts#L288-L309)，审计记录保留标识和版本等信息。建议让遗忘记录同样约束待审候选，避免用户删除后旧提案重新生效。

[导入服务](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/server/src/transfer/service.ts#L404-L575)提供 Kioku 或 Lore 迁移预览和冲突处理。对该提交归档中 `apps/server/src` 与 `packages` 下 180 个非测试 JS/TS 脚本检索 Codex 和 Claude 目录、环境变量及线程表标识，未找到对应原生记忆直读实现。此次采用其审核思路，原生格式以 Wake 和实际样例核对。

## 许可与复用范围

本次只记录设计和源码定位，没有引入上游运行时或复制实现。后续如分发上游代码，按具体来源复核下列文件。

- Wake 的 [MIT 许可](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/LICENSE)要求随副本或实质部分保留版权及许可声明。
- 记忆坞的 [Apache-2.0 第 4 条](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/LICENSE#L90-L122)和 [NOTICE](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/NOTICE)涵盖许可证、改动说明和适用归属声明。第三方组件与图标需另核来源。
- kioku 的 [Apache-2.0 许可](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/LICENSE)及 [NOTICE](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/NOTICE)另列 Lore 的 MIT 声明及字体条款。复用相应部分时需逐项核对。
