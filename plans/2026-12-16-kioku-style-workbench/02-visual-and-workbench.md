# 阶段 2：视觉令牌与工作台骨架

- **状态**：`[done]`：已实施，自动检查通过，见 [09-implementation-report.md](./09-implementation-report.md)
- **涉及**：`gui/theme/palette.go`、`gui/kit/`（新增 `workbench.go`、`nav.go`、`listrow.go`、`chips.go`、`bars.go`）、`NOTICE`

## 目标

1. 把纸墨色板换成 Kioku 已经调好的那套值，同时换掉圆角、阴影和选中态的整体做法。
2. 在 `kit` 里做出三个页面共用的工作台骨架和基础组件。之后各页面只负责往里填内容，布局规则只写这一份（对应上游 `components/WorkbenchShell.vue`、`assets/css/layout.css`）。

## 1. 视觉令牌

来源：上游 `assets/css/main.css:8-197`、`theme.ts:178-217`、`primitives.css`、`surfaces.css`。`palette.go` 文件头注明上游路径、commit 和 `Apache-2.0`，并在 `NOTICE` 追加一行。

| 本项目令牌 | 用途 | 浅色 | 深色 | 上游 |
| --- | --- | --- | --- | --- |
| `Rail`（新） | 导航栏底色 | `#ebe9dc` | `#171c1f` | `--ui-bg-muted` |
| `Paper` | 列表、详情底色 | `#f1efe4` | `#14181b` | `--ui-bg` |
| `Sheet` | 输入框、筛选栏、源码区 | `#f8f7f0` | `#1c2226` | `--ui-bg-bright` |
| `Elevated`（新） | 标签底、导航栏底部条 | `#e6e3d4` | `#22282d` | `--ui-bg-elevated` |
| `Ground` | 标题栏 | 同 `Paper` | 同 `Paper` | — |
| `Ink` / `InkStrong` | 正文 / 标题 | `#2a2b26` | `#e3e4dd` / `#f0f1eb` | `--ui-text(-highlighted)` |
| `InkSoft` / `InkMuted` / `InkFaint` | 次要文字 | `#44453c` / `#5b5c51` / `#66675c` | `#c5c8c3` / `#a2a6a3` / `#8f9491` | `toned` / `muted` / `dimmed` |
| `Line` / `LineMuted` / `LineStrong` | 边框 / 行间分隔 / 栏间分隔 | `#d6d3c2` / `#e0ddcd` / `#828071` | `#2b3135` / `#252b2e` / `#6b7277` | `border(-muted / -accented)` |
| `Rule`（新） | 结构墨线（页签下划线、聚焦下划线） | `#2a2b26` | `#7e8483` | `--ui-rule` |
| `Selected` / `OnSelected` / `OnSelectedMuted` | 选中整行反色 | `#2a2b26` / `#f1efe4` / `#c9c7ba` | `#333b40` / `#f0f1eb` / `#bcc0bc` | `--ui-selected*` |
| `Danger` / `Warning` / `Success` / `Info` | 语义色 | `#a5442c` / `#7f5e14` / `#3f6b4f` / `#3a6478` | `#e88b6e` / `#d8b56b` / `#8fc2a1` / `#94bacd` | error / warning / success / info |
| `Hover` | 悬停底色 | 同 `Rail` | 同 `Rail` | `hover:bg-muted` |

- **圆角**：`RadiusSM/MD/LG/XL` 全部改为 0。弹窗和 `Sheet` 也是 0（上游 `--ui-radius: 0`）。
- **阴影**：去掉。浮层靠 1px `LineStrong` 边框和背景色区分（上游 `--shadow-*: initial`）。只保留弹窗后面的遮罩 `Backdrop`。
- **焦点**：2px `Rule` 描边，间隔 2px，替换现在的光晕阴影。
- **字号**：最小 12px（`TextXS` 从 11 改为 12）；正文 14px，行高 1.7；数字一律等宽（`tnum`）。
- **等宽字体只用于**：项目 key、短 ID、路径、版本和计数、Markdown 源码区。
- 字体仍然用系统字体（`Segoe UI Variable` / `Noto Sans SC`），和上游「只用系统字体」的原则一致。

**改令牌会影响所有页面。** 设置和使用说明弹窗、`DiffView`、`kit.Card` 等现有组件跟着令牌走，不单独改样式。上线前浅色、深色两套都要过一遍（阶段 5 统一交给用户验收）。

## 2. 工作台骨架 `kit.Workbench`

```go
type Workbench struct {
    Key        string               // 在 gui.json 里保存宽度时用的键：memories / organize / projects
    Nav        func()
    List       func()
    Detail     func()
    NavWidth   *ui.Signal[float32]  // 默认 216，范围 180–300
    ListWidth  *ui.Signal[float32]  // 默认 340，范围 280–480（上游 clamp(304px, 24vw, 356px)）
    Fullscreen *ui.Signal[bool]     // 详情全屏：收起导航和列表
    NavDrawer  *ui.Signal[bool]     // 窄窗口下，导航以左侧抽屉的形式打开
}
func (w Workbench) View()
```

- 结构：`Split(NavWidth, Nav, func(){ Split(ListWidth, List, Detail) })`；分隔线 1px `LineStrong`，`Reset` 可以双击复位；拖完写入 `gui.json`（`model.Prefs.Panes[key]`）。
- 分级收窄（窗口最小宽度 920）：
  - `≥1280`：三栏。
  - `<1280`：`Collapsed(NavHidden)`，变成两栏；列表 meta 行左边出现「目录」按钮，点开后导航以左侧抽屉的形式盖在列表上（宽 288，`Esc` 或点外面关闭，有入场和退场动画）。
  - `Fullscreen`：导航和列表都收起；`Esc` 退出。
- 每一栏自己滚动，栏顶的工具条固定；空状态和加载态都要撑满整栏（`zker67-ui-way` layout.md「列底露空」「加载态没占位」）。
- **先做原型**：只用占位内容搭好嵌套 `Split`，用 `ui.Tester` 验证拖动、收起、全屏、窗口缩放后三栏的宽度都对、没有抖动，然后再接真数据（对应 00 §10 的风险）。

## 3. 基础组件

| 组件 | 规格 | 上游对照 |
| --- | --- | --- |
| `kit.NavItem(level, icon, label, count, selected, onClick)` | 三级：30 / 28 / 26px 高，字号 13 / 12.5 / 12；子级缩进 16px，用一条 1px 引导线对齐父级图标中心；计数右对齐、等宽、`InkFaint`；选中时整行 `Selected` 底色、`OnSelected` 文字、字重 600；**不加左竖线** | `layout.css:64-217` `.k-tree-*` |
| `kit.NavSection(title, count)` | 分组标题，上方 1px 分隔线 | 「项目」分区 |
| `kit.NavFoot(children)` | 底部固定条，`Elevated` 底色、上边框 1px `LineStrong`；内容超出时显示 18px 渐隐遮罩 | `MemoryIndexRail.vue:433-500` |
| `kit.BudgetMeter(label, used, max)` | 一行「标签 · used / max」+ 4px 进度条（墨色填充，超出时变 `Warning`） | 全局常驻预算 |
| `kit.FilterBar(query, placeholder, actions)` | 40px 高，`Sheet` 底；聚焦时底部 2px `Rule`；右边按钮组用 1px 竖线隔开；`/` 键聚焦并全选；按 `Esc` 先清空，再按一次失焦；输入防抖 250ms | `ui/ListFilterBar.vue` |
| `kit.MetaRow(left, right)` | 30px 高，`Rail` 底，12px `InkMuted`；用来放「视图名 · N 条」、清除筛选、批量、排序 | 同上第二行 |
| `kit.FilterPill(label, onRemove)` | 1px 墨线边框 + `Elevated` 底 + × | `.k-filter-pill` |
| `kit.Tag(text, tone)` | 20px 高，1px 边框；语义色用 45% 混色边框 + 8% 混色底 | `.k-tag` |
| `kit.TopicTag(text)` | 没有边框，`Elevated` 底，前缀 `#` | `.k-tag-topic` |
| `kit.InlineChip(icon, text, onClick)` | 22px 高，`Sheet` 底，1px 边框，带 ▾；只读时虚线边框 | `.k-inline-chip` |
| `kit.ListRow` | 内边距 10 / 12 / 10 / 14；行之间用 1px `LineMuted` 分隔；悬停 `Rail` 底；选中时整行反色，行里的标签、次要文字都换成反色版本 | `MemoryListRow.vue` |
| `kit.BatchBar(count, actions)` | 列表底部固定，上边框 1px `Rule`，`Rail` 底 | 批量条 |
| `kit.SaveBar(dirty, summary, onDiscard, onSave)` | 详情底部固定：「N 处未保存」+「放弃」+「保存 Ctrl+S」；可以展开查看改动 Diff | `MemoryEditor.vue` SaveBar |
| `kit.DecisionBar(primary, actions, position)` | 整理页详情底部固定：主按钮 + 快捷键提示 +「第 i / n 条」 | `DreamSuggestionCard.vue` |
| `kit.ConfirmConsequence(title, consequence, action)` | 确认框写明后果，例如「移入回收站后不再参与召回和开场注入」 | `ConsequenceModal` |
| `kit.Skeleton(rows)` | 列表加载时显示 7 行骨架 | — |
| `kit.EmptyState(title, actions)` | 不写说明文字，只给出路，例如「清除筛选」「随手记」 | — |

动效：列表选中、导航切换、抽屉、详情切换都要有过渡（入场和退场都要），沿用现有的 `kit` 动画时长。

## 测试

- `ui.Tester`：骨架在 1440 / 1280 / 1100 / 920 四种宽度下各栏的宽度；拖动后写入偏好、重启后恢复；双击复位；全屏和 `Esc`；抽屉打开、关闭和焦点归还。
- `NavItem` / `ListRow` 选中时文字颜色切换（读取元素样式断言）。
- 主题：浅色和深色下各令牌都能解析（现有 `theme` 测试扩展）。

## 成功标准

骨架原型通过测试；所有现有页面在新令牌下能编译、测试能过（这一步只换令牌，不要求现有页面的布局好看）。

## 失败分支

嵌套 `Split` 有问题时，导航栏改用固定宽度的 `Column`（只在 `<1280` 时变成抽屉），只保留列表和详情之间那一个 `Split`；在 `09-implementation-report.md` 里记下这处偏差。
