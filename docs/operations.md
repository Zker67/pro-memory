# Operations

## 构建与测试

```bash
go vet ./...
go test -v -timeout 60s ./...
go build -trimpath -ldflags "-s -w" -o ./bin/pro-memory ./cmd/pro-memory
```

### 桌面工作台（`gui/` 子模块）

```bash
cd gui
gofmt -l .
go vet ./...
go tool mygo vet ./...          # 额外检查原生 UI 的常见错误
CGO_ENABLED=0 go test ./...     # 页面测试在内存里点击输入，数据写临时目录
cd ..
go -C gui tool mygo dev         # 开发运行（热重载）
go -C gui tool mygo build       # 打包：gui/build/windows-amd64/Pro Memory.exe 与 pro-memory-setup-<version>-amd64.exe
```

根模块 `go.mod` 不依赖 MyGo；`go list -deps ./cmd/pro-memory` 中不应出现 `egoist/mygo`。

## 本机安装

- Windows PowerShell: `.\install\install.ps1`
- macOS / Linux: `bash install/install.sh`

## 运行态数据位置

- 默认数据目录：`~/.pro-memory/`（可通过环境变量 `PRO_MEMORY_HOME` 覆盖，测试与隔离环境推荐设置此变量），包含 `config.json`、`credentials.json`、`state.db`、`activity.ts`、`memory/` 与 `snapshots/`。
- 跨机随行项目目录：`<project-root>/.pro-memory/`（仅含 `notes.md` 与 `facts.jsonl`，通过 `pro-memory repo enable` 按需启用）。

- 桌面工作台的界面偏好（主题、上次打开的页面与作用域）：`%AppData%\Pro Memory\gui.json`；窗口位置由 MyGo 按 `StateKey` 保存。

## 故障排查

1. 运行 `pro-memory doctor` 与 `pro-memory config list` 检查配置（`sync.*`、`collector.*`）、SQLite FTS5、Wake 可读性、LLM 凭据、六宿主 Hook 状态与近 7 天宿主活跃覆盖率（`host_coverage`）；`doctor` 全程只读打开数据库，不会建库或迁移版本。
2. 如 `doctor` 的 `host_coverage` 报某已装宿主 0 触发，或 `hooks status` 提示 `Codex: review pro-memory commands in /hooks`（如 `trusted_hash mismatch` / `untrusted` / `features.hooks=false`）：在 Codex 中运行 `/hooks` 重新审核信任，或将可执行文件放到无空格路径 / 重新运行 `pro-memory hooks install --host codex`（Windows 含空格路径会自动加 PowerShell `&` 调用符）；深度排障可设置 `PRO_MEMORY_HOOK_TRACE=1` 或创建 `~/.pro-memory/hook-trace.enabled` 查看 `hook-trace.log`。
3. 如需排查 Hook 输出，可将样例 JSON 管道喂给 `pro-memory hook --host claude --event session-start` 观察 stdout 与耗时。
4. 若后台整理模型误改 `profile.md` 或 `notes.md`，可从 `~/.pro-memory/snapshots/` 找到覆写前自动保留的最近 5 份滚动快照手工恢复。
5. 所有宿主 Hook 安装都会在同目录生成 `*.pro-memory-<timestamp>.bak` 备份文件，随时可回滚或运行 `pro-memory hooks uninstall --host all`。
6. `doctor` 报告挂起批次时，先用 `pro-memory sync --list-paused` 查看 `failure_kind`、脱敏预览和游标。无法匹配日志时会省略分类。`content_rejection` 表示输入已被拒绝，保留隔离即可。确认原因已消除后再用 `pro-memory sync --retry-failed` 重置当前来源全部延迟和挂起任务。仅在确定要丢弃某批时使用 `pro-memory sync --drop-paused <id>`，操作会记入 `sync.log`。
7. 前台 `pro-memory sync` 报 `sync is actively running (pid=..., state=running)` 时，说明另一个进程正在整理，等它结束再试；后台空闲等待中的进程会自动让锁，不会拦住前台。异常退出留下的 `sync.lock` 会按 PID 存活检查立即回收，无需手动删除。
8. Hub 根目录（如 `IndieArk`、`Zker67`）开场只看到全局档案和一句 Hub 说明属于预期：子项目笔记会在提问点名具体子项目时以 `[Mounted Project Context: ...]` 挂载。需要旧版整块 Hub 笔记时执行 `pro-memory config set injection.hub_light_header false`（或在桌面工作台设置页关闭「工作区根目录按需带入子项目」），无需重启。
9. `planned` 默认 7 天到期（`sync.planned_ttl_days`，`0` 不过期）；配置文件里显式写过旧值的不会被改写，如需立即用 7 天执行 `pro-memory config set sync.planned_ttl_days 7`，想恢复 30 天执行 `pro-memory config set sync.planned_ttl_days 30`。已过期的旧 `planned` 由 `tidy --hygiene` 检出、`tidy --apply` 审校退役，不会被静默删除。
10. 桌面工作台里「立即整理」和宿主 Hook 提示找不到 CLI 时：把 `pro-memory.exe` 放到 `Pro Memory.exe` 同目录，或确认它在 `PATH` 上。

## Jev 输入用量

运行 `pro-memory usage` 查看最近 7 × 24 小时，`pro-memory usage --days 30 --json` 查看最近 30 天，`--days 0` 覆盖本地全部记录。查询只读，不会请求模型。

| 阶段 | 计入的请求 |
| --- | --- |
| `project_route` | 独立项目判断、项目粗排及项目复核 |
| `memory_rank` | 独立记忆粗排，包括选定外部项目后的重排 |
| `memory_verify` | 记忆精排，包含小候选池的直接判断 |
| `write_check` | 后台写入归属复核 |
| `route_rank` | 项目路由与记忆粗排共用的一次请求 |

对账用 `total.reported_input_tokens`，它只累计上游实报的输入 token，输出不计入。合并请求只记一次。`estimated_input_tokens` 将共用部分按项目和记忆候选的短 ID 及文本字段的 UTF-8 字节占比分摊，再加各自独立请求的实报值。不要把这两项再加进总计。出现降级重试时，每次请求分别记账。上游未返回有效读数的请求记入 `unreported_requests`，实报零值保留。错误数涵盖传输、HTTP 和解码失败。字节数是请求体长度，平均耗时按单次请求计算。

统计从运行新版程序开始，保存在本机数据目录的 `jev-usage.jsonl`。仅保留时间、标准化模型名、阶段、计数、分摊比例、耗时和状态。Prompt Hook 在召回后并行追加一批记录，写出宿主响应后最多再等 2ms。磁盘故障、硬超时或进程提前退出可能漏记。历史请求无法补记，账单以服务商为准。

## 召回延迟与缓存核验

- `pro-memory doctor` 的 `host_coverage` 同时显示最近 7 天活跃主会话的 Hook 活动和现存归因账本中的使用数 / 已归因数。同一会话的同一记忆只算一次，排除未归因与跨宿主同名会话。采纳由整理模型估计，不能直接代表准确率。
- 已开启 Hook 跟踪时，`hook-trace.log` 中的 `recall` 记录选卡策略、模式、耗时、路由耗时、是否共用首轮、选卡轮数和选中数。路由耗时包含在总耗时中。跟踪默认关闭，新增指标不会进入模型上下文。原日志含路径及会话 ID，分享前需脱敏。
- 在仓库根目录用 Python 3.10 或更高版本运行 `python -B scripts/codex_cache_report.py --days 7`。脚本只读扫描 Codex Desktop 使用 OpenAI 的主会话，只计入 `token_usage_record`，按首次、追问、压缩后等场景汇总实际输入 token。短间隔追问只统计 5 分钟内输入未缩短且未压缩的样本。报告包含缺失开场记忆的会话 ID，不输出聊天正文。两组追问不是随机分组，缓存差异不能单独归因于召回。
