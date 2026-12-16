# gui — Pro Memory 桌面工作台

pro-memory 的原生桌面图形界面。独立 Go 子模块（`github.com/Zker67/pro-memory/gui`），用 MyGo `v1.0.0-beta.13` 的原生 `ui` 包在 GPU 上直接绘制，不含 WebView、不需要 Node。所有读写都经过根模块的薄门面 `pkg/app`，与 `pro-memory` CLI 共用同一套引擎和同一个 `~/.pro-memory/` 数据目录；根模块的 `go.mod` 不因 GUI 增加任何依赖。

## 页面与入口

| 页面 / 入口 | 能做什么 |
| --- | --- |
页面用 `kit.Workbench` 分栏：记忆页是「范围 / 列表 / 详情」三栏，整理页和项目页不需要单独的目录，是「列表 / 详情」两栏，分类、类型、角色这些筛选放在列表上方的标签里。分隔线可拖动，宽度按页面记住；窗口窄于 1280 时记忆页的范围栏收进「目录」抽屉；详情可全屏。布局参考 [kioku](https://github.com/lonelyman0108/kioku)（见根目录 `NOTICE`）；配色、圆角和搜索框位置沿用原来的样子。选中态用浅底加粗，不用竖线；导航、列表、详情都有右键菜单。

| 页面 / 入口 | 能做什么 |
| --- | --- |
| 记忆 | 范围栏：筛选项目、全部记忆、全局、各项目（有场域时按场域分组，没有记忆的项目折叠），底部开场预算与待处理数，右键看开场笔记 / 回收站。列表：顶部固定该范围的开场笔记，分类与回收站标签、字面筛选、状态 / 场域筛选、排序、分页、多选批量（复核、改分类、移动、遗忘）。详情：笔记阅读（小节目录）与就地编辑（编辑 / 分栏 / 预览、`Ctrl+S`、后台改动冲突对比、快照还原，标「自动生成」）；事实就地编辑（写新版本取代旧版，墓碑 / 重复冲突可处理）、版本历史、相关记忆、复核续期、遗忘可撤销、回收站恢复 |
| 整理 | 列表上方三个页签：待处理（类型标签、重新体检、全选可批量）、后台整理（队列数字、立即整理 / 恢复挂起，待整理捕获 / 整理批次 / 整理日志标签）、瘦身提案（按项目）；列表底部显示整理进度。详情是审校台：近似重复选一条为准改好正文后合并，超长条目按空行拆分，过期计划续期或遗忘，低采纳遗忘或保留，失效项目清理；`A` 应用、`E` 改写、`D` 忽略（可撤销），`J/K` 换条 |
| 项目 | 列表：筛选、扫描目录、清理失效，全部 / 项目 / Hub / 参考仓库 / 已归档 / 目录不存在标签，场域和排序菜单，底部活跃 / Hub / 跨机数。详情：查看这个项目的记忆、改角色 / 场域 / 状态 / 别名 / 简介（Hub 改场域先确认级联影响）、跨机随行启用 / 同步 / 停用、生成画像 |
| 顶栏 | 三个页签（整理页签显示待处理数）、居中的「搜索或跳转」（`Ctrl+K`：记忆全文、项目、视图与操作）、后台整理状态与弹层（队列、错误、立即整理、恢复挂起、取消）、外观切换 |
| 设置（每页左下角弹窗） | 整理模型与召回配置、密钥（只显示来源，从不回显）、连通测试；6 个宿主 Hook 先预览 Diff 再写入（自动留 `.bak`）；预算与策略；健康诊断。设置项的说明收在悬停提示里 |
| 使用说明（每页左下角弹窗） | 分标签讲清每个页面、术语和快捷键 |

全局：`Ctrl+K` 搜索，`Ctrl+1..3` 切页，`F1` 使用说明，`Ctrl+,` 设置，`/` 聚焦列表筛选，顶部居中提示，浅色 / 深色 / 跟随系统，单实例（再次启动会唤起已有窗口），每秒检查磁盘变化，CLI 或后台整理改了数据时界面自动刷新；记忆变化后 1.5 秒自动重新体检。

## 目录

| 目录 | 作用 |
| --- | --- |
| `main.go` | 入口：单实例锁、打开 `pkg/app`、建窗口（隐藏系统标题栏，自绘标题栏） |
| `shell/` | 外壳：顶栏（页签、搜索 `search.go`、后台任务弹层 `tasks.go`、外观）、快捷键、页面懒挂载 |
| `model/` | 全局状态：当前页面 / 作用域 / 主题、项目列表与项目图标（`icons.go`，后台识别）、配置、同步状态、磁盘指纹轮询、跨页跳转 `Navigate(Target)`、待处理（`pending.go`：后台体检结果，顶栏、记忆页、整理页共用）、界面偏好（`%AppData%\Pro Memory\gui.json`：主题、各页栏宽与所选视图）、错误转大白话 |
| `views/` | 三个页面与设置、使用说明两个弹窗，见 [views/README.md](views/README.md) |
| `kit/` | 共用控件：三栏 / 两栏工作台与栏宽记忆（`workbench.go`）、目录项 / 分组 / 预算条（`nav.go`）、列表行样式与行图标 / 筛选条 / 标签条 `ChipBar` / 列表页签 `ListTabs` / 列表底栏 `ListFoot` / 批量条 / 骨架与空状态（`listrow.go`）、详情头 / 保存条 / 决策条（`bars.go`）、标签与提示条（`chips.go`）、按钮、对话框、确认框、提示、`Async`、Diff 视图 |
| `theme/` | 纸墨风格色板（`LightDark` 双主题）、字体、圆角；工作台用到的名称（`Rail`、`OnSelected` 等）映射到同一套颜色 |
| `icons/` | 内置 Lucide 图标（`lucide.txt`，ISC 许可） |
| `uitest/` | 测试夹具：在临时目录造一个带 Hub、跨机随行项目和事实的 pro-memory 数据目录 |
| `projicon/` | 项目图标识别（移植自 vibe-atlas）：从项目目录找出它自己的图标，见 [`projicon/README.md`](./projicon/README.md) |
| `brand/` | 应用图标的 SVG 源文件（顶栏左上角也用它）与生成 `resources/icon.png` 的 `go run ./brand/gen`，见 [`brand/README.md`](./brand/README.md) |
| `resources/` | 打包用的应用图标 `icon.png`，由 `brand/icon.svg` 生成 |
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
