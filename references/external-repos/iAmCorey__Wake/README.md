# Wake 源码对照

[外部仓库索引](../README.md) · [版本差异和覆盖核对](delta.md) · [历史会话接口](../../../docs/history.md)

[2026-12-30 第三阶段复核](../2026-12-30-shared-memory.md#wake-的原生记忆读取)记录了 Codex 线程库、Claude 项目记忆和单独授权目录的边界。

## 当前参考版本

2026-12-29 核对了 [Wake v0.11.8](https://github.com/iAmCorey/Wake/releases/tag/v0.11.8)（`faaaeee05df9ad38605d4cd4d15205e93fb4d427`）和[当日默认分支](https://github.com/iAmCorey/Wake/tree/a728a5841b181d6869ebcbf44b7525bada86e594)。默认分支多一次官网构建。当前按 v0.11.8 的[默认适配器](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/adapters/mod.rs#L410-L445)、[工作台](https://github.com/iAmCorey/Wake/tree/v0.11.8/crates/wake/src/workbench)和 [CLI](https://github.com/iAmCorey/Wake/blob/v0.11.8/crates/wake-core/src/bin/wake_cli.rs) 核对。上游按 [MIT](https://github.com/iAmCorey/Wake/blob/v0.11.8/LICENSE) 授权。

新版列出 29 款客户端、33 个适配器。[初次对照](delta.md)时缺 Alma、Finch 和 Kiro 3 / IDE。[后续补齐](../../../plans/2026-12-29-cross-client-memory/19-source-and-workbench-parity.md)后，pro-memory 有 33 个来源入口，两代 Kiro 共用一项，另有 Trae CN 交接记录。原生记忆支持程度另见[按客户端列出的授权格式](../../../docs/shared-memory.md#客户端文件与范围)。下文记录原先的实现依据、素材出处和基准版本。升级参考资料不改变已安装软件、图标出处或旧版实测结果。

## 历史参考版本

2026-12-29 查阅 [iAmCorey/Wake v0.10.4](https://github.com/iAmCorey/Wake/tree/9b618299401a4f4abb1281166284df633e1d5653)，提交 `9b618299401a4f4abb1281166284df633e1d5653`。对照 pro-memory `17a1ac2`。已核对上游仓库树、关键 Rust 源文件及 [MIT 许可](https://github.com/iAmCorey/Wake/blob/v0.10.4/LICENSE)。采集和界面逻辑独立实现。桌面端复用 [Wake 的品牌图片](https://github.com/iAmCorey/Wake/tree/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/assets/brands)，按来源 ID 命名，使用项目的位图缩放逻辑编译为 64 像素资源。保留[来源和许可说明](../../../gui/icons/clients/NOTICE.txt)。

### 值得保留的边界

- [适配器接口](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/adapters/mod.rs#L150)将来源发现、会话读取、记忆文档读取分开。能读会话不代表能读该客户端所有记忆。用户只授权一处日志目录时，不能向上扩展到整个配置目录。
- [文件监听](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/watcher.rs#L298-L307)从首个事件开始合并 800 ms 内的通知，持续写入也能分批处理。该窗口仅用于文件事件，不决定每轮提炼时机。
- [通知丢失回调](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/scanner.rs#L15-L23)允许在监听溢出后安排补扫。[增量扫描](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/scanner.rs#L750)区分读取失败和来源已删除，避免一次故障把有效记录清空。沿用该处理原则，撤权单独处理。
- [中文检索](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/db.rs#L267)为两个汉字的短词增加单独索引。先用相同语料测量 pro-memory 现有精确检索，确认性能收益再引入额外索引。

### 采用范围

[本机采集](../../../internal/native/)已移除 Wake 运行时与外部索引依赖。比对 [adapters](https://github.com/iAmCorey/Wake/tree/v0.10.4/crates/wake-core/src/adapters) 的格式识别和 [workbench.rs](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake/src/workbench.rs) 的列表、搜索和消息定位，在 [Go 桌面端](../../../gui/views/history/)独立实现会话浏览。支持授权会话标题和可见问答的字面子串匹配。短词和长会话性能见[工作台验收](../../../plans/2026-12-29-cross-client-memory/13-history-workbench.md)。

### 终端和 MCP 的按需阅读

本机 `wake-cli 0.10.4` 的帮助与同版本 [cli.rs](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/cli.rs) 提供时间、客户端、收藏筛选以及 `show --from / --messages / --chars / --message-chars`。对照 [mcp/tools.rs](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/mcp/tools.rs#L169-L229) 的按会话聚合、摘录定位、默认 60 条和 20000 字正文预算、[下一页提示](https://github.com/iAmCorey/Wake/blob/v0.10.4/crates/wake-core/src/mcp/tools.rs#L1496)。

pro-memory 采用更小的按需读取范围，先查短片段，再查选中的一条消息或同会话的多次命中，长消息按字符继续。沿用本地已脱敏的问答、授权与去重规则，不依赖 Wake 进程、可执行文件或数据库。具体用法见[历史会话接口](../../../docs/history.md)。

### 会话交互对照

| Wake 的实现 | pro-memory 的实现 |
| --- | --- |
| [选择和刷新](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/src/workbench.rs#L3218)按稳定标识保留当前会话，区分筛选和翻页 | [列表请求](../../../gui/views/history/page.go)按授权根目录、客户端和会话定位新的分页，后续点击优先。变化的查询会取消旧请求 |
| [时间分组](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/src/workbench.rs#L1183)和[标记切换](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/src/workbench.rs#L6053) | [本地日历](../../../gui/views/history/calendar.go)按自然日和周一分界，[收藏和置顶](../../../internal/store/history_flags.go)独立于来源和整理进度 |
| [目录和会话列表](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/src/workbench.rs#L6321) | [侧栏](../../../gui/views/history/sidebar.go)保留已授权来源和项目计数，支持折叠、查找和组合筛选 |
| [详情加载](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/src/workbench.rs#L5539)与[消息渲染](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake/src/workbench.rs#L7212) | [阅读器](../../../gui/views/history/reader.go)用消息 ID 保持可见位置，滚动时只补相邻正文。保留脱敏问答、搜索高亮、原文切换和文本复制 |
