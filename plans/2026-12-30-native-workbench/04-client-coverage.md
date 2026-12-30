# 33 个客户端入口的核验结果

[总览](00-overview.md) · [验收清单](03-delivery.md) · [格式与上游依据](../../references/external-repos/2026-12-30-native-library.md)

2026-12-30，Windows。按[来源注册表](../../internal/config/sources.go)逐项核对自动发现、归属和写回能力。共用的项目指令在多个客户端下都能查到，合并清单按实际来源去重。

## 读表方法

- **本机复核**可用 `memory native-list --agent <id> --limit 1 --json` 检查分类计数和状态。零结果只表示当前范围没有可见记录。
- **样例**来自[逐端测试](../../internal/nativememory/client_coverage_test.go)的隔离目录。自动、手选指该行样例满足的归属条件。31 组完成发现、分类、无词列举、检索、按引用读回和只读拒写。其中 11 组在另行授予测试写权限后完成预览、纠正、备份和恢复，20 组仍拒写。另 2 组验证不会把猜测的 Markdown 当作正式原生来源。
- **边界**按本机配置、存储格式和项目归属判断。只有能核实的版本或启动证据才用于选择。表中没有给出程序版本的入口只验证了指定格式，不代表该产品所有发行版、云端存储和账号均已实机测试。

## 逐端结果

| 入口 | 隔离样例 | 识别依据与边界 |
|---|---|---|
| codex | 自动，补充笔记可恢复 | 核对配置、已授权的桌面启动信息和版本。单独的终端版本不能决定桌面来源 |
| claude | 手选，项目主题可恢复 | 账号、项目登记或已授权的唯一会话归属。压缩路径同名无法单独证明归属 |
| gemini | 自动，项目主题可恢复 | 项目登记与目录标记须一致。索引和主题的写入能力不同 |
| cursor | 自动，项目规则拒写 | 项目 `.cursor/rules/*.mdc`，不推断云端记忆 |
| cursor_ide | 自动，旧规则拒写 | 项目 `.cursorrules`，未证实独立 IDE 长期记忆库 |
| factory | 自动，指令拒写 | 项目 `.factory/AGENTS.md`，另可共用项目指令 |
| antigravity | 自动，知识文件拒写 | 限三种客户端知识目录中的 artifacts。真实知识库未验 |
| hermes | 自动，账号 USER.md 可恢复 | 按 profiles 账号区分，遵守文件容量与单条记录限制 |
| opencode | 自动，插件主题可恢复 | 仅识别 files/memory 的受支持主题，插件实际安装状态未确认 |
| kilo | 手选，纠正记录拒写 | 项目路径和目录标识须匹配，未核实的桶不自动加入 |
| kilocode | 手选，环境记录拒写 | 与 Kilo 共用项目文件。旧版 memory-bank 按规则处理 |
| copilot | 自动，项目指令拒写 | 按项目 instructions 文件名判断，不读取托管记忆 |
| openclaw | 自动，工作区日记可恢复 | 识别独立 workspace 及其日记目录。工作区指令单列 |
| pi | 自动，指令拒写 | agent/SYSTEM.md 等指令，独立长期库未证实 |
| omp | 手选，learned.md 拒写 | 项目记忆、决策和摘要分开，未经核实的目录不自动加入 |
| kimi | 自动，指令拒写 | Kimi Code 个人 SYSTEM.md 和项目指令 |
| deepseek_harness | 自动，指令拒写 | DSH 个人和项目指令，外部插件未验 |
| workbuddy | 自动，兼容规则拒写 | 项目中 CodeBuddy 兼容规则，桌面自动记忆未证实 |
| codebuddy | 自动，个人主题可恢复 | CLI 个人目录和 IDE 目录分开，规则不能作为记忆修改 |
| kiro | 自动，指导文件拒写 | steering 按指令处理，账号 Markdown 按文档处理 |
| alma | 自动，Bot 文件可恢复 | 区分助手文件与默认本地用户的库。库受独立可见性约束，未验证其他用户内容 |
| finch | 自动，个人文件拒写 | 需要用户指定的 Finch Home，不把系统用户目录当作工作区 |
| qoder | 自动，个人主题可恢复 | 个人 memory 与项目目录分开，规则单列 |
| qwen_work | 自动，个人文件拒写 | 千问办公 `.qwenworkcn/awareness/main`。实机来源未确认 |
| qwen_legacy | 自动，日记拒写 | QoderWork 的 awareness/main。国区旧版默认位置仍未证实 |
| grok | 自动，明确选择的旧库可恢复 | 目录共存时需要可核实的当前选择。新版索引按摘要，只允许核验过的主题 |
| grok_bot | 未发现猜测文件 | 缺少可核实的本地格式，服务端内容未验证 |
| zcode | 手选，项目主题拒写 | 终端项目 memory 目录，未确认项目不自动绑定 |
| mimo | 自动，个人主题拒写 | 个人与项目分开，限定索引和分片文件，客户端开关未实测 |
| devin | 自动，个人规则拒写 | 仅本地指令，云端知识未验证 |
| trae_cn | 自动，用户画像可恢复 | 区分用户和项目的专用 Markdown。测试未修改真实画像 |
| craft | 手选，项目文件拒写 | workspace 下单个项目 MEMORY.md，未证实归属时不自动绑定 |
| doubao | 未发现猜测文件 | 未找到可核实的本地长期记忆格式 |

## 两代存储共存

- **Codex**。修复旧库混入和新版补充笔记缺失。[当前目录判定](../../internal/nativememory/codex_profile.go)和[启动元数据核验](../../internal/nativememory/codex_desktop.go)只选当前来源。差额不表示删除记录，也不表示旧库每条记忆都在新版有副本。
- **Grok Build**。当目录并存、配置未明确选择且缓存已过期时，[选择逻辑](../../internal/nativememory/grok_current.go)返回 `uncertain` 并保留可独立核实的指令。自动判断仅使用本机可信设置与可识别目录，不通过认证文件或联网请求决定账号。不能复原单次运行的命令行覆盖或仅在服务端生效的开关。

核对 Grok Build 最新主分支 `2bdd1d6a` 的 [模式优先级](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-config-types/src/memory.rs#L674-L705)、[是否对外显示记忆](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-config/src/memory_v2.rs#L6-L41)及[缓存读取](https://github.com/xai-org/grok-build/blob/2bdd1d6a6369de0e8c68132ea4539e9abd9e14a8/crates/codegen/xai-grok-cloud-config/src/settings_cache.rs#L155-L228)。范围和类型还参考本机归档的 [Wake 项目归属](https://github.com/iAmCorey/Wake/blob/a728a5841b181d6869ebcbf44b7525bada86e594/crates/wake-core/src/adapters/mod.rs#L885-L979)、[记忆坞分类查询](https://github.com/Evvvvvvvan/MemoDock/blob/b7be0a07729ae2d461c5c7d9aab2542f6f4a11aa/packages/desktop/viva/backend/work_search.go#L10-L108)和 [kioku 条件计数](https://github.com/lonelyman0108/kioku/blob/87b0f8b279d99d6dcde37173e47d969171f856b6/apps/web/src/components/MemoryIndexRail.vue#L14-L48)。

## 复验

从仓库根目录运行以下命令。真实账号和客户端配置均不参与样例测试。

```powershell
go test -count=1 -run 'TestGrok|TestClientNativeCoverage' ./internal/nativememory
go test -count=1 -run '^TestGrok' ./internal/shared
```

两组通过。[来源选择测试](../../internal/nativememory/grok_current_test.go)覆盖并存、禁用、仅记录不展示、配置异常、目标为空或缺失。[查询回归](../../internal/shared/grok_current_test.go)检查切换后的旧引用拒读、已保存授权失效且仍可撤销、原生列表与统一检索一致。
