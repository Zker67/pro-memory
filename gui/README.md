# gui — Pro Memory 桌面工作台

pro-memory 的原生桌面图形界面。独立 Go 子模块（`github.com/Zker67/pro-memory/gui`），用 MyGo `v1.0.0-beta.13` 的原生 `ui` 包在 GPU 上直接绘制，不含 WebView、不需要 Node。所有读写都经过根模块的薄门面 `pkg/app`，与 `pro-memory` CLI 共用同一套引擎和同一个 `~/.pro-memory/` 数据目录；根模块的 `go.mod` 不因 GUI 增加任何依赖。

## 页面与入口

| 页面 / 入口 | 能做什么 |
| --- | --- |
| 记忆 | 场域 → Hub → 项目树；编辑全局档案 / 项目笔记（行数、字节水位，`Ctrl+S` 保存，后台改动时冲突对比）；快照历史对比与还原；开场索引预览；原子事实的召回 / 精确搜索、复核续期、遗忘、新建 |
| 体检与整理 | 零模型体检（近重复、过期计划、高注入未采纳、超长条目、失效项目）；整理模型生成瘦身提案，在可编辑 Diff 里审阅后应用；同步队列、`sync.log`、立即整理 / 恢复挂起批次 |
| 项目 | 项目表格与详情：改角色、场域、状态、别名、简介（Hub 改场域先确认级联影响）；扫描目录先预览再登记；跨机随行启用 / 同步 / 停用；生成画像；清理失效项目 |
| 设置（左下角弹窗） | 整理模型与召回配置、密钥（只显示来源，从不回显）、连通测试；6 个宿主 Hook 先预览 Diff 再写入（自动留 `.bak`）；预算与策略；健康诊断。设置项的说明收在悬停提示里 |
| 使用说明（左下角弹窗） | 分标签讲清每个页面、术语和快捷键 |

全局：`Ctrl+K` 命令面板，`Ctrl+1..3` 切页，`F1` 使用说明，`Ctrl+,` 设置，顶部居中提示，浅色 / 深色 / 跟随系统，单实例（再次启动会唤起已有窗口），每秒检查磁盘变化，CLI 或后台整理改了数据时界面自动刷新。

## 目录

| 目录 | 作用 |
| --- | --- |
| `main.go` | 入口：单实例锁、打开 `pkg/app`、建窗口（隐藏系统标题栏，自绘标题栏） |
| `shell/` | 外壳：标题栏、侧栏导航（窄于 1060 只留图标，左下角是使用说明、设置和同步状态）、命令面板、快捷键、页面懒挂载 |
| `model/` | 全局状态：当前页面 / 作用域 / 主题、项目列表、配置、同步状态、磁盘指纹轮询、界面偏好（`%AppData%\Pro Memory\gui.json`）、错误转大白话 |
| `views/` | 三个页面与设置、使用说明两个弹窗，见 [views/README.md](views/README.md) |
| `kit/` | 共用控件：按钮、标签、空状态、对话框、大弹窗（`Sheet`）、确认框、提示、`Async`、Diff 视图 |
| `theme/` | 纸墨风格色板（`LightDark` 双主题）、字体、圆角 |
| `icons/` | 内置 Lucide 图标（`lucide.txt`，ISC 许可） |
| `uitest/` | 测试夹具：在临时目录造一个带 Hub、跨机随行项目和事实的 pro-memory 数据目录 |
| `resources/` | 应用图标 |
| `.agents/skills/mygo-skills/` | `mygo init` 生成的 MyGo 指引 Skill 入口 |

## 构建与运行

在仓库根目录执行：

```bash
go -C gui tool mygo dev            # 开发运行（热重载）
go -C gui tool mygo build          # 打包到 gui/build/windows-amd64/
```

产物：

- `gui/build/windows-amd64/Pro Memory.exe`：便携版，直接双击运行。
- `gui/build/windows-amd64/pro-memory-setup-<version>-amd64.exe`：MyGo 顺带生成的安装包。

「立即整理」和宿主 Hook 会调用 `pro-memory` CLI：优先找 exe 同目录的 `pro-memory.exe`，其次找 `PATH`。没装 CLI 时这两处会提示，其余功能照常可用。数据目录同 CLI：默认 `~/.pro-memory/`，可用 `PRO_MEMORY_HOME` 覆盖。

## 测试

```bash
cd gui
gofmt -l .
go vet ./...
go tool mygo vet ./...
CGO_ENABLED=0 go test ./...
```

页面测试用 `ui.NewTester` 在内存里点击、输入，数据写在临时目录，不碰真实的 `~/.pro-memory/` 和宿主配置。整理模型用本地 `httptest` 假服务器，不产生费用。
