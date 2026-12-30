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

### 版本核对与日常召回验收

本机安装、程序版本号与正式发布分别核对。安装脚本会使用当前工作区编译，不创建 Git 标签或 GitHub Release。CLI 与独立历史命令共用 [CLI 版本](../internal/version/version.go)，桌面端使用[桌面版本](../gui/mygo.json)。同一版本号可有多次本机构建。核对具体构建要比较文件的 SHA-256，已发布版本可查[发布记录](https://github.com/Zker67/pro-memory/releases)。

在仓库根目录运行以下 PowerShell 命令。测试需要 Python 3.9 或更高版本。

```powershell
$exe = (Get-Command pro-memory -CommandType Application | Select-Object -First 1).Source
$history = (Get-Command pro-memory-history -CommandType Application | Select-Object -First 1).Source
& $exe version
& $history version
$desktop = Join-Path $env:LOCALAPPDATA 'Programs\Pro Memory\Pro Memory.exe'
(Get-Item -LiteralPath $desktop).VersionInfo.ProductVersion
Get-FileHash -LiteralPath $exe, $history, $desktop
python -B scripts/check_recall.py --exe $exe
```

此处并发按同一时刻提交的独立会话数计。打开多个窗口、保持多个会话或启用多个来源，都不会自行触发同等数量的召回。下表是测试场景的选取，不代表软件限制或用户实测使用分布。

| 场景 | 同时提问 | 默认轮次 |
| --- | ---: | ---: |
| 单个客户端提问 | 1 | 5 |
| 两个会话恰好重叠 | 2 | 5 |
| 多个客户端短时集中提交 | 4 | 5 |

[验收脚本](../scripts/check_recall.py)每轮同步启动独立 CLI 进程，向不同会话发送同一条可核验的问题，随后逐会话重复同一输入。每档分别统计首次与重复请求的进程总耗时（包括启动）和内部超时。首投必须命中，重复输入必须为空，回执要准确落库。任何超时、缺失跟踪、错误预算、回执异常或事实、采集、任务条数变化都不能通过。保留 150 毫秒本地召回预算。少量样本的 P95 仅描述本轮表现。

默认使用临时项目和合成数据。可在得到相应数据授权后附加 `--state-db <state.db 的路径>`，只读在线备份到临时目录，在副本中加入一条标记事实。测试不复制宿主配置、笔记或凭据，固定本地召回，关闭采集和自动整理，只输出统计。临时副本含本地记录，需确保临时目录有足够空间并受保护。

多开上限为 **16 路**。显式追加 `--stress 8` 或 `--stress 16` 时，只跑所选档位，默认一轮。另加 `--hold-writer` 可在首次提交期间持续占用测试库写锁。保留这些结果以定位并发问题，单独报告，不和日常验收合并。历史实验中的 32、48 路和预启动后同步送入请求的场景已退出当前验收，见[历史压力复核](../plans/2026-12-29-cross-client-memory/26-release-gate.md#召回压力复核)。

## 本机安装

[Windows x64 二进制安装与升级](releases/v0.4.2.md)提供完整压缩包和独立桌面安装程序。下列命令从源码构建。主模块需要 Go 1.26.0+，桌面模块需要 Go 1.27.4+。离线环境需预先缓存依赖及工具链，只有主模块依赖时可在 Windows 安装命令后加 `-SkipGui`。

- Windows PowerShell: `.\install\install.ps1`
- macOS / Linux: `bash install/install.sh`

## 运行态数据位置

- 默认数据目录：`~/.pro-memory/`（可通过环境变量 `PRO_MEMORY_HOME` 覆盖，测试与隔离环境推荐设置此变量），包含 `config.json`、`credentials.json`、`state.db`、`memory/` 与 `snapshots/`。
- 跨机随行项目目录：`<project-root>/.pro-memory/`（仅含 `notes.md` 与 `facts.jsonl`，通过 `pro-memory repo enable` 按需启用）。

- 桌面工作台的界面偏好（主题、上次打开的页面与作用域）：`%AppData%\Pro Memory\gui.json`；窗口位置由 MyGo 按 `StateKey` 保存。

## 全局档案与原生记忆

在「记忆 → 共享记忆」查看开场全局档案。点顶栏「原生记忆」查看客户端资料，或点「搜索或跳转」（`Ctrl+K`）聚合查找。用 `Tab` 切换类型，选择「统一检索」可进一步筛选。CLI 用 `pro-memory memory profile` 读取相同档案。跨端查找用 `pro-memory memory find "关键词" --limit 4`。先看来源和短片段，再按需打开。标准位置中归属明确的原生来源自动可读，默认查看当前项目和全局。缺少来源时先检查所选项目、客户端账号及「管理来源」中的隐藏项，按需补充自定义位置。恢复来源后重新获取引用。详见[读取范围、工具和纠错流程](shared-memory.md)。

本机 `state.db` 保存来源管理设置、外部建议开关与审核证据，请将包含该库的备份视作私有数据。跨机使用时按目标机实际路径重新核对。工作台编辑受支持的文件时逐次确认，无需开持久写权限。CLI 和 MCP 写回须先在本机按来源开启 `memory native-access --grant <来源ID> --write`，MCP 另需 `--memory --native-write`。写入前核对文件归属、版本和预览。恢复会覆盖整份原文件。原件备份保留在本机 `snapshots/native/`，请与私有数据一同保护。

随包分发 `skills/pro-memory/` 时需同时包含 `SKILL.md`、`references/history.md` 和 `references/shared-memory.md`。仅安装轻量历史命令时没有记忆管理或 MCP 服务。

## 升级与采集设置

**同一数据目录只用一套版本。** 升级前等后台整理结束，退出桌面端（包括托盘）、MCP 及后台进程，暂停会启动旧命令的宿主。核对 PATH、Hook 和 MCP 指向的路径。旧 CLI 的 `config set` 和旧桌面端保存设置会丢掉新版的来源及采集起点。分开试用时请使用独立的 `PRO_MEMORY_HOME`。不要让跳过更新的旧 GUI 连接新版数据目录。

Windows 脚本会先备齐所选组件，在替换前检查进程。保留脚本打印的 `.pm-update-*/previous` 路径和上一版桌面安装包。脚本可恢复已替换的 CLI 和 Skill。若桌面安装器已经启动，需另行核实程序、快捷方式和注册信息，必要时用上一版安装包修复。链接形式的 Skill 不随脚本覆盖。其他系统的安装流程独立。

新版独立读取客户端原生会话文件，无需安装或运行 Wake。旧版 `auto` 和 `wake` 迁移为 `native`，`hook` 迁移为 `off`。首次保存旧配置时会在旁边备份 `config.json.pre-native.bak`。升级保留原有会话目录、提炼与 Hook 设置。旧版没有配置原生目录时，可运行 `pro-memory setup --enable-local-sources` 一次补齐识别到的来源。该操作不替换已选目录，也不会自行打开已关闭的采集服务。

全新数据目录首次运行 `setup` 或打开桌面工作台时，启用每个已识别来源的首个标准目录。其他账号需另行添加。移除后不会在普通启动时自动加回。各来源默认参与提炼，各宿主 Hook 默认关闭。

| 操作 | 效果 |
| --- | --- |
| `pro-memory config set collector.extract.claude false` | Claude 的所有已选账号继续收录和检索，停止送入整理流程。设为 `true` 恢复，关闭期间的新消息不补提。 |
| `pro-memory hooks enable --host claude` | 允许已安装的 Claude Hook 参与注入和召回。用 `disable` 关闭。两者均不改变会话来源或提炼。 |
| 移除会话目录 | 停止采集该目录，同时撤销工作台、CLI 和 MCP 对该来源的访问。 |

首次正常打开旧版状态库时，程序先将数据库及其已提交的 WAL 内容、本机全局档案和项目笔记备份到数据目录下的 `backups/before-native-v9-*/`。备份不含凭据和外部仓库文件。备份失败会阻止迁移。Hook 可继续使用 v8 状态库，等待桌面或 CLI 完成升级。旧版待处理和挂起任务继续保留，旧 Hook 输入仅尝试关联会话，匹配不明的记录由自检提示。升级切换时间及以前的消息只收录，不因打开历史选项再次送给模型。

工作台和 CLI 可以把预览库 v9 至 v11 升级为 v12。依次补齐消息来源索引、来源可见性和会话收藏、置顶状态，保留原切换时间、进度和任务归属。Hook 可直接使用 v8 至 v12，前台召回不负责升级旧库。

**首次启用来源时决定是否补齐间隔。** 默认只整理启用后的新消息。若旧库已记录切换时间，要整理从切换后到启用前仍留存的近期消息，请在首次保存这些来源时同时打开「也提炼近期历史」。切换时间及以前的记录只供浏览，已删除的客户端原件无法补回。设置之后再打开此选项不会重新提炼已收录的记录。

**回退到原安装版前**，先退出所有写入进程，另存当前完整数据目录，保留升级后新增的数据。将旧程序、Skill、配置、数据库和档案作为一套恢复。对 v8 旧库，用升级前的 `before-native-v9-*` 快照恢复 `state.db` 及对应档案，用匹配的 `config.json.pre-native.bak` 或升级前的配置恢复设置。请在空目录验证，勿把旧库与新库的 `-wal`、`-shm` 或历史索引混用。快照不含凭据、外部项目文件或切换后的新增数据。先用旧版 `status` 确认库和配置可用，再恢复宿主。

若只想验证本地采集，请在授权前关闭自动整理（`pro-memory config set sync.auto_trigger false`），再按下述步骤运行 `sync --scan-only`。确认后可用 `pro-memory config set sync.auto_trigger true` 恢复自动整理。

1. 用 `pro-memory config list` 核对配置。需要采集时开启 `pro-memory config set collector.mode native`，确认全局服务已启用。会话采集不要求开启任何 Hook。
2. 先决定历史范围。默认 `collector.history=false`，授权前的消息不自动整理。需要在首次授权时整理近期历史才设置 `pro-memory config set collector.history true`。此设置影响后续首次授权的宿主，受 `collector.max_message_age_days` 限制。旧版已处理过的内容可能无法逐条匹配，升级切换前的记录只供本地留存。
3. 运行 `pro-memory config set collector.root.codex "$HOME/.codex/sessions"` 或指定实际会话目录。只授权需要的宿主和目录，避免将整个用户目录作为来源。先运行 `pro-memory sync --scan-only`，再用 `pro-memory doctor` 查看 `collector_native` 的扫描状态。扫描会写入本地状态库。请保护好该目录和备份。
4. 运行 `pro-memory sync` 补扫并整理。模型可能接收到过滤后的会话内容。`--dry-run` 只预览待处理任务，不补扫，仍可能调用模型。桌面工作台驻留时负责监听和定期补扫，退出后可手动同步，或等下次启动补扫尚存的文件。
5. 运行 `pro-memory config set collector.mode off` 暂停所有原生采集。撤销主目录时将对应的 `collector.root.<host>` 设为空字符串。另有账号时，也需将 `collector.extra_roots.<host>` 设为 `[]` 才能全部撤销。重新授权或恢复采集时从新的时间边界开始整理。关闭采集不会清空已有记忆或卸载 Hook。

### 按工作目录控制记忆

打开「设置 → 排除目录 → 添加目录」，选择项目或它的父文件夹，点击「保存设置」。新规则默认「仅保留历史」并开启「包含子目录」。取消勾选后只匹配该目录本身。多个规则同时匹配时，路径最具体的规则优先，列表顺序无关。

| 模式 | 新会话收录 | 自动提炼 | 开场注入与动态召回 |
| --- | --- | --- | --- |
| 仅保留历史 `history` | 沿用来源设置 | 关闭 | 关闭 |
| 完全关闭 `off` | 关闭 | 关闭 | 关闭 |
| 正常使用 `normal` | 沿用原设置 | 沿用原设置 | 沿用原设置 |

规则在本机跨客户端生效，按客户端报告的工作目录匹配，不向上折叠到 Git 根目录。只在别处的会话中提到该路径、编辑该目录的文件，或来源未提供可识别的工作目录，都不能据此匹配。目录规则不会开启原本关闭的服务、来源或 Hook。

保存后，新的 Hook 调用和后台采集、提炼使用这些限制。已注入的上下文和已发出的请求无法撤回。完全关闭仍需解析已授权的客户端日志来识别工作目录、记录扫描进度。已有历史和记忆保留，手动查询不受影响。移除规则后恢复上级规则或原设置，之前的待处理消息可能重新参与提炼，全量重读的来源也可能重新收录停用期间的消息。

CLI 用 `config list` 查看 `folder_rules`，用 `config set` **整体替换**规则数组。使用本机绝对路径，省略 `recursive` 时默认开启。以下示例让游戏目录只保留历史，其中的工具项目照常使用。

```powershell
pro-memory config set folder_rules '[{"path":"C:/Dev/Games","mode":"history"},{"path":"C:/Dev/Games/Tools","mode":"normal"}]'
```

### 会话目录和可识别格式

从会话页左下角进入「管理对话来源」，点击「查找本机来源」。查找只核对常用位置的文件名，跳过链接，每个候选目录最多检查 20,000 项。点「填入」或「全部填入」后核对目录，点「保存设置」才授权并触发后台补扫。没有找到时，可在「设置 → 对话来源」手动选择目录，或将下表中的宿主名用于 `collector.root.<host>`。下表为常见位置，`~` 表示用户主目录。CLI 需要展开后的绝对路径。每项可选一个主目录。Cursor、Kilo 和千问办公各有两项，可同时授权。相同会话的镜像处理见[客户端核对表](../plans/2026-12-29-cross-client-memory/12-client-coverage.md)。

| 宿主 | 目录示例 | 会话文件 |
| --- | --- | --- |
| `codex` | `~/.codex` 或 `~/.codex/sessions` | `*.jsonl`、`*.jsonl.zst`，选择前者同时收录 `archived_sessions` |
| `claude` | `~/.claude/projects` | Claude Code 会话 `*.jsonl` |
| `gemini` | `~/.gemini` | `session-*.json`、`session-*.jsonl` |
| `cursor` | `~/.cursor/projects` | `agent-transcripts` 的 JSONL，保留旧配置直接指定 IDE 目录的兼容性 |
| `cursor_ide` | Windows 的 `%APPDATA%/Cursor/User` | `globalStorage` 与 `workspaceStorage/<id>` 下的 `state.vscdb` |
| `factory` | `~/.factory/sessions` | Droid 会话 `*.jsonl`，含 Mission、子任务、旁问和有父链证据的分叉 |
| `antigravity` | `~/.gemini`、单端目录或其 `brain` 目录 | `antigravity`、`antigravity-ide`、`antigravity-cli` 的 `transcript.jsonl` 和 `transcript_full.jsonl`。授权上级目录时可读对应实例的 `conversation_summaries.db` 项目索引 |
| `hermes` | `~/.hermes` 或 Windows 的 `%LOCALAPPDATA%/hermes` | 根目录和 `profiles/<档案>` 下的 `state.db` |
| `opencode` | `~/.local/share/opencode` | `opencode.db`、`opencode-next.db`，包括按顺序存储的 `session_part` 正文和旧版会话、消息与分段 JSON |
| `kilo`、`kilocode` | `~/.local/share/kilo`、编辑器的 `kilocode.kilo-code/tasks` | CLI 数据库和 IDE 任务 JSON，按已知迁移标识与可见内容核对 |
| `copilot` | `~/.copilot` | GitHub Copilot CLI 的 `session-store.db` |
| `openclaw` | `~/.openclaw/agents` | `openclaw-agent.sqlite` 与旧会话 JSONL |
| `pi`、`omp` | `~/.pi/agent/sessions`、`~/.omp/agent/sessions` | JSONL，Oh My Pi 兼容 gzip 归档 |
| `deepseek_harness` | `~/.dsh/sessions` | DeepSeek Harness 分代日志和 Zstandard 压缩文件 |
| `kimi` | `~/.kimi-code` | Kimi Code 的 `wire.jsonl`，目录内项目索引 |
| `workbuddy`、`codebuddy` | `~/.workbuddy/projects`、`~/.codebuddy/projects` | 项目 JSONL |
| `kiro` | `~/.kiro/sessions` | 旧 CLI 的 `cli` 子目录、Kiro 3 / IDE 的工作区、`session.json`、`messages.jsonl` 和子任务。仅授权 `cli` 时不访问同级目录 |
| `alma` | Windows 的 `%APPDATA%/Alma` 或专用导出目录 | 根目录的 `chat_threads.db` 与当前分支，跳过隐身、删除和工具子消息。支持指定名称的 JSON 和 ZIP 导出 |
| `finch` | `~/.finch/pi/sessions` | JSONL 单个事件或数组，回溯当前分支，只取已提交的消息 |
| `qoder` | `~/.qoder/projects` | 会话 JSONL 和当前分支 |
| `qwen_work` | `~/.qwenworkcn/projects` 或 `~/.qwen/projects` | 千问办公项目日志和可识别的会话 JSON |
| `qwen_legacy` | `~/.qoderworkcn/projects` | 旧版 QoderWork 国内版的项目会话 |
| `grok`、`grok_bot` | `~/.grok/sessions`、`%APPDATA%/Grok Bot/sand-client-persistence` 或 `~/.grokbot/exports` | Grok Build 流式事件，Grok Bot 近期本地缓存或导出。缓存可能不完整 |
| `zcode` | `~/.zcode` 或 `~/.zcode/cli/db` | `db.sqlite`，选择前者可用 `v2/tasks-index.sqlite` 过滤已删除或迁入的任务 |
| `mimo`、`devin` | `~/.local/share/mimocode`、Devin 的 `cli` 目录 | 分别读取 `mimocode.db`、`sessions.db` |
| `trae_cn` | `~/.trae-cn/memodock` | 仅已有交接文件，支持 Markdown 和 JSONL。无交接文件时无法读取客户端私有历史 |
| `craft` | `~/.craft-agent/workspaces` | 桌面工作区的 `session.jsonl`。已标明 Claude SDK 来源的镜像只用于浏览 |
| `doubao` | 本机工作区的 `agent_mode/workspace/.sessions` | 豆包工作本机任务，读取 `assignment.md` 首问和 `trajectory.jsonl`。云任务未落盘时不可读 |

Claude Code 和 Antigravity 各可额外授权最多 20 个独立目录。在设置中分别添加或移除，也可用 `collector.extra_roots.claude` 或 `collector.extra_roots.antigravity` 设置绝对路径的 JSON 数组。各目录独立保存进度和授权时间。清空主目录不会撤销其他目录。仅凭两个账号会话 ID 相同不会合并原文，确认是同一段对话的副本才共用提炼认领记录。

Alma 导出请放在授权目录或其 `exports` 子目录。可用 `threads.json`、`alma-export.json`、`alma-backup.zip` 等[可识别文件名](../internal/native/alma.go)。ZIP 只读唯一的 `threads.json`，不展开附件。没有可信本地工作区的历史归入「未归属」，不会进入项目提炼。不要将整个下载目录设成来源。

文件名只用于筛选候选来源。若客户端版本改变记录结构、尚未写完消息、目录不可访问或文件已经删除，补扫可能无法恢复内容。请检查 `collector_native` 中的最近扫描时间、文件数、错误和未归属数量。`host_coverage` 只反映 Hook 使用情况。

### 会话工作台

用 `Ctrl+4` 打开会话。窄窗口通过「目录」切换范围。原文是本地保留的脱敏问答，排除工具输入、隐藏推理和注入内容。

- 左栏可以组合筛选收藏、客户端和项目。客户端与收藏数统计已授权且可见的会话，项目数随所选客户端变化。收起分组仍保留筛选。右键会话或点详情中的星标、图钉可分别切换收藏和置顶。标记按客户端、授权根目录和会话区分，留在当前工作台，不写回客户端。
- 点击任一筛选标签即可单独移除该条件。「只看我的提问」先在整场会话中筛选，再分页。遇到跨页的长回答会回到上一问。点击「查看上下文」可回到对应原话，按 Esc 退出提问模式。
- 在详情中可跳到可验证的父会话、分支或子任务。返回时恢复阅读窗口、查找命中和提问模式。只有双方仍在当前授权和项目范围内且关系明确时才提供跳转。
- 在会话菜单查看原始文件状态，按需复制路径、续聊命令或链接。点标题旁的「选择续聊方式」查看本机可用目标，确认后才会打开。Windows 支持已注册的 Codex、Alma 桌面链接，或在 PowerShell 中运行原客户端的命令。选择 IDE 会打开项目并复制命令，需在内置终端粘贴执行。近期选择按客户端和来源类型记住。额外账号、备份和无法确认原目录的记录会限制直接打开，避免进错账号或项目。
- Claude Code 主会话按文件修改时间提前 7 天提示清理风险。授权包含配置目录时，读取支持的清理期限、桌面豁免和托管覆盖。只授权 `projects` 则按默认 30 天估算，不越过授权查设置。以客户端实际清理规则为准。
- 点击「查看工具摘要」时才检查受支持的本机记录。只展示类别与成功、失败、未知次数，命令、参数、工具输出均不写入历史。单次最多 8 个来源，日志读取合计上限 32 MiB，单行最多 2 MiB。SQLite 只读查询所选会话，工具行上限 16,384，数据上限 32 MiB。两秒内无法完整核对时提示部分统计或不可用。
- 列表支持时间、消息数量和升降序。时间倒序按置顶和本地日历分组。归档筛选目前识别 Codex 的 `archived_sessions`。输入标题、双字词或文件名，正文命中会定位到对应消息。只有标题包含关键词时单独提示。
- 首次打开会话从最新消息开始。滚动会自动补充相邻内容，底栏有上文、下文和首尾跳转。`Ctrl+F` 查找当前会话，`Enter` 和 `Shift+Enter` 切换命中。排序、后台更新会尽量保留当前会话与阅读位置。最近 128 个会话和检索位置仅保留到本次运行结束或授权变化。
- 刷新按钮或 `Ctrl+R` 在后台增量核对当前客户端。未选客户端时检查全部已授权来源。可停止当前补扫，已收录的消息会保留。只有新增的合格内容按现有规则进入整理。已知缺口会在来源或具体会话旁标注。
- 仅在本机记录提供时展示原生标题、模型、来源、Git 分支和用量。没有原生标题时优先显示首问。授权 Codex 主目录后才会核对其 `session_index.jsonl` 和 `state_5.sqlite`。只授权 `sessions` 时不会读取上级目录的索引。

从「管理对话来源」查看上次检查、新增、待整理消息和未归属消息，或对单个已授权目录重新扫描。文件事件期间，文件数和错误数以最近补扫为基准，下一次完整核对时校准。关闭采集、停用记忆服务或移除目录后隐藏相关历史和待整理正文，保留本地进度和已生效记忆。关闭某个来源的提炼时仅隐藏该来源的待整理正文，历史仍可查询。切换宿主 Hook 不影响这两类视图。明确支持撤回的完整快照会在最后一个可见来源撤回消息后将它隐藏。普通文件丢失或目录暂时不可用不视作撤回。

### 采集与提炼的边界

- 分段读取大文件时，未完成的分段暂不交给整理器。文件发生变化或进程退出后，可从已提交的进度重试。原生 ID 相同的正文修订更新已有消息，不重新派发已交接任务。
- Gemini 项目标记或 Cursor 工作区信息稍后出现时，补扫重新判断归属。Cursor 文本目录只匹配已登记且能唯一确定的项目，重名冲突保留未归属。Kimi 和 Antigravity 的外层索引变更可通过定期或手动补扫核对。Cursor 的旧会话在会话头稳定时可跳过气泡正文，曾复用过摘要的库在 6 小时后的下一次补扫重新核对。活动的 SQLite 日志文件不完整时等待后续补扫。
- 当原生记录缺少可信时间或项目路径时，只保留本机历史。部分 Cursor 文本会话和 Antigravity 日志属于这种情况。缺少项目的记录可在自检里核对。

### 诊断召回延迟

开启 Hook 跟踪后，用 `stage_us` 查看各步骤微秒数，`active_stage` 标记完成或预算截止时的步骤。即使系统的定时通知延迟，也按工作线程的实际完成时间判断是否超时。优先区分 `open`（数据库打开）、`dedup`（会话去重）、`recall`（检索）、`deliver`（投递记录）与 `close`（连接关闭）。`elapsed_ms` 从 Hook 执行开始计算，宿主启动进程和配置加载另计。日志含会话标识及工作目录，排查后应关闭，外发前请脱敏。

本地 Prompt 仍有 150 毫秒默认预算。若结果已在预算内生成，后续记账或关闭连接达到截止时间时可直接返回完整结果。此时 `timed_out` 与 `response_ready` 可同时为真。通过 `has_additional_context` 和实际宿主回执核对是否注入。Cursor 的卡片仍由工具事件领取。

Windows 只在同一数据库的 Prompt 连接初始化期间限制并发。等候时间计入原有预算，检索与模型调用不占用该名额。首次启动使用一笔事务建立空库，旧库仍走原有备份与迁移。

有会话标识的直接召回先预留 `prompt-*.json`。截止时还没有可返回的正文就关闭本次投递，重试仍能召回。选中正文后才确认回执，仅含提示哈希和最多 64 个记忆 ID。已有待写回的回执会保留到新结果被选中。若进程中断留下空文件，下次同会话请求会清理。记账成功后移除回执。`receipt_deferred` 为真表示当时还有待合并的回执，可能由 SQLite 写锁或交付后记账超时引起。后续同会话提示或正常整理会尝试写回数据库。请勿将回执文件作为会话来源重新导入。

## 故障排查

1. 运行 `pro-memory doctor` 与 `pro-memory config list` 检查配置（`sync.*`、`collector.*`）、SQLite FTS5、原生采集状态（`collector_native`）、LLM 凭据、六宿主 Hook 状态与近 7 天宿主活跃覆盖率（`host_coverage`）；`doctor` 全程只读打开数据库，不会建库或迁移版本。
2. 如 `doctor` 的 `host_coverage` 报某已装宿主 0 触发，或 `hooks status` 提示 `Codex: review pro-memory commands in /hooks`（如 `trusted_hash mismatch` / `untrusted` / `features.hooks=false`）：在 Codex 中运行 `/hooks` 重新审核信任，或将可执行文件放到无空格路径 / 重新运行 `pro-memory hooks install --host codex`（Windows 含空格路径会自动加 PowerShell `&` 调用符）；深度排障可设置 `PRO_MEMORY_HOOK_TRACE=1` 或创建 `~/.pro-memory/hook-trace.enabled` 查看 `hook-trace.log`。
3. 如需排查 Hook 输出，可将样例 JSON 管道喂给 `pro-memory hook --host claude --event session-start` 观察 stdout 与耗时。
4. 若后台整理模型误改 `profile.md` 或 `notes.md`，可从 `~/.pro-memory/snapshots/` 找到覆写前自动保留的最近 5 份滚动快照手工恢复。
5. 所有宿主 Hook 安装都会在同目录生成 `*.pro-memory-<timestamp>.bak` 备份文件，随时可回滚或运行 `pro-memory hooks uninstall --host all`。
6. `doctor` 报告挂起批次时，先用 `pro-memory sync --list-paused` 查看 `failure_kind`、脱敏预览和游标。无法匹配日志时会省略分类。`content_rejection` 表示输入已被拒绝，保留隔离即可。确认原因已消除后再用 `pro-memory sync --retry-failed` 恢复延迟和可重试的挂起任务。`outcome_unknown` 和 `apply_failed` 需要先核对模型请求和本地结果，自动整理和批量重试均跳过这些批次。仅在确定要丢弃某批时使用 `pro-memory sync --drop-paused <id>`，操作会记入 `sync.log`。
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
