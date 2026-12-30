# 跨客户端检索与原生来源对照

[外部仓库](README.md) · [版本、许可及原生适配依据](2026-12-30-shared-memory.md) · [会话对照](../../plans/2026-12-29-cross-client-memory/19-source-and-workbench-parity.md) · [本轮验收](../../plans/2026-12-29-cross-client-memory/22-unified-search.md)

2026-12-30 再核对两个远端默认分支。[Wake 的 a728a58](https://github.com/iAmCorey/Wake/tree/a728a5841b181d6869ebcbf44b7525bada86e594) 和[记忆坞的 b7be0a0](https://github.com/Evvvvvvvan/MemoDock/tree/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa) 与当前本机参考归档一致。以下按实际读取入口对照。业务代码在 pro-memory 内独立运行。

新增的发现、写回和各客户端适配情况见[原生记忆对照表](2026-12-30-native-library.md)。

## 哪些内容由谁保存

| 行为 | 上游依据 | 本地实现与差异 |
| --- | --- | --- |
| 按客户端选原生资料 | Wake [用户路径与项目路径展开](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L885-L918)、[指令文件与来源汇总](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L995-L1108) | [已识别格式](../../internal/nativememory/formats.go)与[位置提示](../../internal/nativememory/locations.go)分开。允许显式选择其他 Markdown。自选文档、规则、原生记忆、平台摘要分别标记。目录只读第一层。 |
| 在多个项目复用同一条规则 | Wake [项目指令](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L998-L1019)、[CodeBuddy 用例](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/tests/adapter_contracts.rs#L9559) | [模板授权](../../internal/shared/project_grants.go)只展开用户勾选的活跃项目。[同场域复核和批量提交](../../internal/store/project_grants.go)在一个事务内完成。每个项目能独立撤销，未来项目不会获得授权。 |
| 查会话时保留独立的记忆结果 | Wake [搜索](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/mcp/tools.rs#L730-L777)和[记忆命中](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/mcp/tools.rs#L840-L870)，记忆坞[按结果类别轮流取样](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/work_search.go#L10-L121) | [分来源查找](../../internal/shared/find.go)复用档案、事实、原生及历史的现有授权。保留各自排名，按来源[轮流分页](../../internal/shared/find_page.go)。原生命中以授权和条目引用读取，会话定位以项目投影、消息和字符偏移核验。 |
| 证据、纠错和复查 | 记忆坞[项目上下文](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/project_context.go#L69-L242)、[审核](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/relay_write.go#L213-L285)、[弱命中和缺口复查](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/work_gaps.go#L38-L157) | 保留原审核与取代流程。用[证据关联](../../internal/store/fact_evidence.go)与[按需反查](../../internal/shared/trace.go)区分直接依据、整理批次、未关联旧事实和失效来源。宽松结果标记供复查，读取失败和未扫描完单列。未建立保存每次问句的缺口库，也没有将普通检索变成写操作。 |

两边的“记忆”要按数据来源判断。Wake 可以读取客户端自己保存的文件和部分数据库。记忆坞这里联合检索的是已收录聊天、确认记忆和知识资料，提供项目授权和建议审核。这个入口不能证明它读到了每个宿主的内部长期记忆库。pro-memory 的开场档案沿用已有注入源。

## 第三方客户端格式核对

- [Hermes](https://hermesagent.com/docs/user-guide/features/memory) 的用户偏好与记忆文件、[OpenClaw](https://docs.openclaw.ai/concepts/memory) 工作区记忆与每日文件、[Gemini CLI 项目目录](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/src/config/storage.ts#L308-L314)分别处理。个人和项目资料使用单独授权。
- [CodeBuddy](https://cloud.tencent.com/document/product/1831/137011)、[WorkBuddy](https://www.workbuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/Project)、[Factory Droid](https://docs.factory.com/harness/agents-md)、[Antigravity](https://antigravity.google/docs/rules/) 和 [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/context/agent-instructions/README.md) 的规则或指令按配置类资料展示。不能把它们当作用户原话或自动提炼的长期记忆。
- [本地可授权格式](../../docs/shared-memory.md#客户端文件与范围)与[会话格式](../../docs/operations.md#会话目录和可识别格式)分别维护。没有样本时仅标注已验证的格式测试，不能凭客户端图标或支持自选 Markdown 声称已读到该宿主的记忆。
