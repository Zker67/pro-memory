# 客户端核对表 [partial]

[第一阶段](01-collection.md) · [首轮验收](11-finish.md) · [目录和格式](../../docs/operations.md#会话目录和可识别格式) · [来源注册表](../../internal/config/sources.go)

> 本页保留原版验收范围。[当前 33 项适配及复测](18-upstream-coverage.md)记录新版结果。[新版差异与实机缺口](../../references/external-repos/2026-12-29-review.md)按 Wake v0.11.8 重算。

**按 [Wake v0.10.4 的默认适配器清单](https://github.com/iAmCorey/Wake/blob/9b618299401a4f4abb1281166284df633e1d5653/crates/wake-core/src/adapters/mod.rs#L402-L437)核对 26 款客户端的 29 个来源。** Cursor、Kilo 和千问办公各有两个独立位置。加上 pro-memory 保留的 Factory Droid 和 Trae CN，界面列出 31 个来源。所有来源都能用格式样例完成扫描、搜索、查看问答和二次补扫。实际客户端结构和数据留存范围仍需分开验证。

## 打开预览

- **本机隔离预览**位于 `bin/stage1-clients/Pro Memory Local Preview.exe`。打开后在来源管理中点「查找本机来源」。先核对路径，再点「填入」或「全部填入」并保存。关闭设置回到会话页，首次索引需要时间，可在来源管理查看最近检查和新增。未授权时不读会话正文。仅按常用目录和文件名发现候选项，未找到时可手动选目录。找到文件仍可能没有问答。
- **全来源示例**位于 `bin/stage1-clients/Pro Memory Preview.exe`。启动后直接看到 31 个来源、33 段合成会话。左栏可滚动或搜索客户端。搜索 `export.go` 应找到一个会话、两个命中。可逐项切换和查看问答，也可缩窄窗口用「目录」切换。
- 两种预览每次启动都使用新的 `%TEMP%/Pro-Memory-Preview-*`。退出窗口结束进程，保留当次临时数据。选择真实目录后，临时库含有脱敏后的本机对话，请勿共享。默认关闭自动整理，不调用现用 CLI，不替换已安装程序。预览入口和[可复现构建命令](../../gui/README.md#隔离会话预览)与常规版本分开维护。

## Wake 逐项对应

下面按默认适配器顺序列出。**实测**表示在本机同款客户端读到可显示问答，含首轮抽样，未声称扫描了用户的全部历史。**样例**表示覆盖文件结构和读取链路，仍缺本机非空样本。**空库**表示实际库可以打开，但无可读问答。客户端使用其他版本、目录或仅保留云端内容时可能无法找到历史。

| 客户端 | pro-memory 来源 | 验证 | 主要范围 |
|---|---|---|---|
| Claude Code | `claude` | 实测 | 项目会话、子代理筛选 |
| Codex | `codex` | 实测 | 普通、压缩、分卷及归档目录 |
| Qoder CLI | `qoder` | 样例 | 项目会话、当前分支 |
| GitHub Copilot CLI | `copilot` | 样例 | `session-store.db` |
| Cursor | `cursor`、`cursor_ide` | 两处实测 | 文本记录与 IDE 全局、工作区数据库分开授权 |
| OpenCode | `opencode` | 实测 | SQLite，兼容旧 JSON 目录 |
| Kiro CLI | `kiro` | 样例 | 日志及相邻元数据 |
| Gemini CLI | `gemini` | 实测 | `tmp` 会话，可用项目索引 |
| Pi | `pi` | 实测 | JSONL |
| Oh My Pi | `omp` | 样例 | JSONL 和 gzip 归档 |
| Grok Build | `grok` | 实测 | 流式消息 |
| Kimi Code | `kimi` | 实测 | `wire.jsonl` 和会话索引 |
| Antigravity | `antigravity` | 实测 | 三个实例的 brain 日志，项目索引另用样例验证 |
| DeepSeek Harness | `deepseek_harness` | 实测 | 分代日志、压缩文件 |
| Hermes | `hermes` | 实测 | 根库、独立配置档案，Windows 另查 `%LOCALAPPDATA%/hermes` |
| OpenClaw | `openclaw` | 样例 | SQLite 与旧 JSONL |
| CodeBuddy | `codebuddy` | 样例 | 项目日志 |
| WorkBuddy | `workbuddy` | 样例 | 项目日志 |
| ZCode | `zcode` | 样例 | CLI 数据库和可选的桌面任务索引 |
| Craft Agents | `craft` | 实测 | 4 段会话、110 条消息。Claude SDK 镜像仅供浏览 |
| Devin CLI | `devin` | 空库 | `sessions.db` 能打开，0 段会话。非空问答由样例验证 |
| Kilo Code | `kilo`、`kilocode` | 两处样例 | CLI 数据库、旧扩展任务目录 |
| Grok Bot | `grok_bot` | 实测 | 20 个近期缓存文件中 16 段可读，共 1,070 条消息。导出另有样例 |
| MiMo Code | `mimo` | 实测 | `mimocode.db` |
| 豆包工作 | `doubao` | 样例 | 本机任务目录。此机没有找到本地任务轨迹 |
| 千问办公 | `qwen_work`、`qwen_legacy` | 两处样例 | 现用目录和旧 QoderWork 国内版目录 |

额外来源中，Factory Droid 的 `factory` 有真实样本。Trae CN 的 `trae_cn` 仅支持已有交接文件，使用格式样例验证。两者不计入上表。

## 验收证据和限制

- [查找本机来源](../../pkg/app/source_locations.go)实测命中 17 处候选，耗时约 0.10 至 0.65 秒。结合[首轮统计](11-finish.md#本机覆盖)及[本次桌面端核对](../../internal/native/extension_desktop_real_test.go)，共 16 处曾读到问答，涉及 15 款客户端，其中 14 款在 Wake 清单内。另有 1 处 Devin 空库和 14 处缺少本机数据。Grok Bot 与 Craft Agents 的消息数量、顺序、正文核对无差异，两者重扫均新增 0 条。
- [全来源端到端测试](../../internal/native/client_matrix_test.go)为每个授权项建立对应的[文件或数据库样例](../../internal/native/testdata/clients/)。31 处各读入一问一答，共 62 条，跨端检索返回 31 段会话，逐条核对正文和角色。关闭历史整理时重扫新增 0，待提炼 0。另测备份和扩展目录不会进入查找、监听、通知或补扫。GUI 测试覆盖查找、单个和批量填入、保存前不授权，以及新开隔离预览的入口。
- [Cursor 与千问的镜像处理](../../internal/store/native_slots.go)按同一会话优先展示文本或新版记录。撤销首选授权后可显示已授权的另一份。原生消息标识或同角色相同正文的出现次序用于防重复派发。[Kilo](../../internal/store/native_kilo.go)另按迁移关系判断。两边的标识和正文都发生变化时，无法保证识别为同一条。浏览、搜索不会创建提炼任务。真实提炼链路的隔离回放见[首轮核对](11-finish.md#收录和提炼验证)。
- 采集使用文件监听和增量补扫，Hook 保持原有注入和召回职责。运行和构建无需 Wake 或记忆坞。会话范围为可读的本地用户与助手问答。仅有摘要、已清理、未落盘、云端或隐藏的内容无法由补扫还原。Codex 的归档筛选以 `archived_sessions` 路径为准。支持来源清单不代表覆盖 Wake 的远程挂载、任意多目录、完整工具轨迹或所有客户端原生记忆读写功能。
- [极端负载下的召回](11-finish.md#边写入边召回)曾出现预算耗尽。长时间真实负载、休眠恢复和用户桌面交互仍待验收。没有用这些样例推断性能优于 Wake。

本轮全量回归通过核心 16 个测试包、GUI 11 个测试包，两个模块的 `go vet` 和桌面端的 `mygo vet` 均通过。新增的清单断言独立于来源注册表，移除任一基线来源都会报错。补入断言后重新执行全来源测试和对应模块静态检查，结果通过。常规候选和两种预览均已构建，现用 CLI 文件哈希与验收前相同。

### 复核命令

以下默认用临时目录和合成数据。仅在确实要核对本机文件时启用实机测试环境变量。

```powershell
go test -count=1 ./internal/native -run '^Test(ClientMatrix|DiscoverySkipsProfileBackups)$'
go -C gui test -count=1 ./cmd/session-preview ./views/settings ./views/history
```
