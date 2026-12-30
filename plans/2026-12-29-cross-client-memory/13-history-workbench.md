# 会话工作台 P0 与 P1 [done]

[操作说明](../../docs/operations.md#会话工作台) · [客户端核对表](12-client-coverage.md) · [Wake v0.10.4 源码对照](../../references/external-repos/iAmCorey__Wake/README.md#会话交互对照)

## 本轮范围

| 优先级 | 行为与边界 | 验证入口 |
| --- | --- | --- |
| P0 | 重新排序、置顶、追加消息和后台更新保留选中会话与阅读位置。授权变化立即清空显示、缓存位置和旧请求 | [跨页与连续阅读](../../gui/views/history/navigation_test.go) · [撤权](../../gui/views/history/history_test.go) |
| P0 | 刷新和 Ctrl+R 执行增量补扫，有初次索引、进度、取消、部分失败、空库和已知缺口提示 | [刷新交互](../../gui/views/history/refresh_test.go) · [服务并发与授权](../../pkg/app/source_refresh_test.go) |
| P0 | 优先原生标题，缺失时显示首问。区分仅标题命中和正文命中。元数据变化不重派消息 | [主客户端](../../internal/native/scan_history_metadata_test.go) · [其他来源](../../internal/native/metadata_extensions_history_test.go) |
| P1 | 左栏支持计数、折叠与组合筛选，时间倒序按置顶和本地日期分组，收藏与置顶独立持久化 | [目录与标记](../../gui/views/history/sidebar_test.go) · [本地日历](../../gui/views/history/calendar_test.go) · [标记、迁移与授权](../../internal/store/history_flags_test.go) |
| P1 | 首次打开在末尾，滚动时每次补 16 条，正文窗口最多 48 条。保留手动上下文、首尾跳转、会话内查找、分支返回、全屏、原文、复制和项目记忆入口 | [导航](../../gui/views/history/navigation.go) · [阅读器](../../gui/views/history/reader.go) · [排版与选择](../../gui/views/history/reader_style_test.go) |

[数据库升级](../../internal/store/history_flags.go)采用独立表保存工作台标记与可用元数据，旧库按原有版本路径升级到内部结构 12。应用版本不变。Hook 不负责采集、建索引或初始化这些表。新消息仍由文件监听与增量补扫共用的队列交给原整理器。工作台不依赖 Wake 安装、进程或数据库。

## 隔离验收

2026-12-29 本地候选通过核心 16 个、GUI 12 个测试包和 3 项脚本测试。两模块的 `go vet`、桌面端 `mygo vet` 通过。另构建了标准 GUI、隔离测试 CLI 与两个预览。现用 CLI 的 SHA-256 在验收前后相同。未升级应用版本，未安装、部署或修改用户的客户端配置。

- 全来源样例使用 31 个来源、33 个会话，走真实解析与查询路径。核对 1400 × 860 亮色、920 × 600 暗色和窄详情。64 个会话跨页调整排序，96 条消息向前、向后滚动，查找靠近末尾的命中，追加消息后保持全屏和原位置。覆盖拖选多条问答、复制时排除工具栏、Markdown 搜索和原文回退。
- [三端隔离回放](../../cmd/pro-memory/native_real_test.go)抽取 Codex、Claude Code 和 Factory Droid 各 4 份文件。首次收录 51 条，原地复扫与关闭临时库后重开复扫各新增 0。25 条临时项目记录、8 条子代理记录未参与整理。18 条合格记录以合成正文替换后通过回环模型处理 3 批，缺失、重复提交、遗留批次均为 0。
- [桌面端逐条对照](../../internal/native/extension_desktop_real_test.go)核对 Craft Agents 4 个会话 110 条和 Grok Bot 16 个会话 1,070 条。顺序、正文、数量、重复 ID 差异均为 0，复扫新增 0。豆包工作未发现本地任务库。其他来源的实机与格式样本范围见[客户端核对表](12-client-coverage.md)。

### 查询性能

同机运行 [BenchmarkHistory 和 BenchmarkHistoryTranscript](../../internal/store/history_test.go)，每项三组，每组十次，取每组每次耗时的中位数。列表含两个客户端、500 个会话、20,000 条消息。长会话含 2,000 条。前后为本轮会话改造开始前和完成后的工作树，桌面负载可能不同。

| 查询 | 改动前 | 本轮 |
| --- | ---: | ---: |
| 最近会话 | 72.65 ms | 48.06 ms |
| 双字检索 | 94.22 ms | 71.05 ms |
| 文件名 | 81.07 ms | 71.55 ms |
| 长会话局部读取 | 5.01 ms | 4.03 ms |

列表每次分配约 690 KB，原来约 644 KB。新结果携带会话标记、标题、用量和侧栏计数。长会话读取的分配量基本不变。测试衡量数据库查询，未测量显示器帧率。

### 召回与写入并发

- 候选 CLI 与已安装 CLI 的同哈希副本在隔离目录交替运行，94 对请求的输出、模型请求摘要、选中数和命中结果差异 0，未超时。常规输入每种模式每版 24 次均命中。模拟决策服务固定等待 10 ms，使用合成数据和本机回环。
- 本地召回 Hook 内部 P95 从 18 降到 14 ms，完整进程从 245.04 到 249.50 ms。模拟决策 Hook 从 33 降到 30 ms，完整进程从 245.78 到 248.58 ms。完整进程包括操作系统启动与调度。
- 合成 4 份日志共 20,000 条，边扫描边召回。扫描用时 6.50 秒，复扫新增 0。同库 56/56 次命中，内部 P95 为 13 ms。独立对照库 56/56 次命中，内部 P95 为 18 ms。期间整机 CPU 忙碌约 59%。未调整 150 ms 默认预算，[此前极端负载的漏召回](11-finish.md#边写入边召回)仍需保留为限制。

### 复验命令

以下命令在仓库根目录执行，默认只使用合成数据。执行期间无需启动 Wake 或安装候选版。

```powershell
go test -count=1 -p 3 -timeout 240s ./...
go -C gui test -count=1 -p 2 -timeout 240s ./...
go vet ./...
go -C gui vet ./...
go -C gui tool mygo vet ./...
python -B -m unittest discover -s scripts -p test_codex_cache_report.py
go test -run '^$' -bench '^BenchmarkHistory(Transcript)?$' -benchmem -benchtime=10x -count=3 ./internal/store
```

本机抽样和模拟载荷单独执行。前者需要显式开启本地验证环境变量。后者在隔离目录使用现用程序的同哈希副本和本轮候选，脚本、原始日志及二进制只保留在本机。

## 预览和限制

两份 [隔离预览](../../gui/README.md#隔离会话预览)位于 `bin/history-p01/`。示例版可直接浏览。本机版从空授权开始，点击「查找本机来源」，核对并填入目录后保存。每次启动新建临时工作台，退出后保留，标记仅属于当次工作台。未替换现用版本。真实窗口操作、长期驻留和休眠恢复留待桌面验收。

旧检查点回填限制读取量。主客户端旧日志仅读取首尾各 128 KiB，压缩档只看首部。扩展来源按格式读取已授权会话头、侧档或最多 64 KiB、16 行的前缀。缺少可靠依据时模型、分支和用量留空。客户端没有落盘的消息无法恢复。

全局消息级检索、附件和工具事件、父子会话树、跨端交接及原端续聊留在 P2。网页 AI、跨客户端记忆读写不属于此次工作台改动。
