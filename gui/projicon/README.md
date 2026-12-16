# gui/projicon — 项目图标识别

从项目目录里找出项目自己的图标，显示在记忆页左栏、项目列表和项目详情的标题旁。识别逻辑移植自 [vibe-atlas](https://github.com/Zker67/vibe-atlas)（`icons*.go`，MIT，同一作者），去掉了它的存储部分。

## 找的顺序

1. **应用配置里写的图标**：`mygo.config.ts/js/mjs`（只认字面量）、`mygo.json` 的 `icon`（本项目新增，Go 版 MyGo 用它）、Godot 的 `project.godot`、Unity 的 `ProjectSettings.asset`。
2. **入口页面声明的图标**：`index.html`、`public/index.html`、`app/root.tsx` 等里的 `<link rel="icon">`；Vite、React 这类模板自带的图标不算。
3. **常见位置**：`favicon`、`public/favicon`、`app/icon`、`src-tauri/icons/icon`、`resources/icon`（MyGo）、`build/appicon`（Wails）、`logo` 等，每个位置依次试 `.png`、`.webp`、`.svg`。
4. **iPhone 主屏图标**：`apple-touch-icon`。
5. 项目根目录没有，再看工作区（`package.json` 的 `workspaces`、`pnpm-workspace.yaml`）里的应用，最后看根目录下一层带应用标记（`package.json`、`index.html`、`mygo.json` 等）的文件夹。

角色是 Hub 的项目只看自己的根目录：Hub 下面的应用是它的子项目，有各自的图标。

## 安全边界

- 只读文件，不执行项目代码，不下载网络图片。
- 用 `os.OpenInRoot` 读文件，链接和 `..` 都不能跳出项目目录。
- 文件大小有上限：位图 4 MB、SVG 1 MB、入口页面 256 KB；遍历目录有条目数和时间上限。

## 文件

| 文件 | 作用 |
| --- | --- |
| `find.go` | 识别顺序、入口页面解析、图片类型判断 |
| `config.go` | MyGo、Godot、Unity 配置里的图标 |
| `workspace.go` | 工作区与应用文件夹 |
| `files.go` | 限定在项目目录内的读文件与列目录 |
| `image.go` | `Find(folder, hub)`；`Source(data)` 把图标转成界面能画的图（SVG 原样，位图缩到 64 像素，支持 PNG、JPEG、GIF、WebP） |

界面一侧：`model.WatchIcons` 在后台线程识别，结果放在 `Model.Icons`（按项目 key）。项目目录或角色变了才重新识别；找不到图标的项目继续用文件夹图标。
