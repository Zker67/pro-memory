// Package help is the usage guide, a dialog opened from the foot of the rail (F1): one tab per part of
// the app, in plain words, with the shortcuts last.
package help

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
)

type section struct {
	label, icon, lead string
	body              func()
}

// Sections are the guide's tabs, in reading order.
var sections = []section{
	{"开始使用", "Rocket", "Pro Memory 给 Claude Code、Codex 等 AI 编程助手提供一份本地长期记忆：开会话时注入你的习惯和项目要点，提问时补上相关的几条记忆。", start},
	{"记忆", "BookOpenText", "左边选范围，右边看这个范围的开场笔记和原子事实。", memories},
	{"整理", "ListChecks", "核对体检发现的问题，查看后台整理的进度和失败原因。", tidy},
	{"项目", "FolderTree", "管理登记过的项目：它们的角色、场域，以及要不要跨电脑同步。", projects},
	{"设置", "Settings", "整理模型、召回、宿主 Hook 和各项上限都在这里改。", settings},
	{"快捷键", "Keyboard", "软件内的快捷键，不能修改。", keys},
}

var (
	navItem = s.Of(kit.Line, s.Justify(s.Start), s.Gap(10), s.Height(34), s.Padding(0, 10), s.Radius(theme.RadiusMD), s.TextColor(theme.InkSoft),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)))
	navOn   = s.Of(s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.FontWeight(s.Semibold), s.Hover(s.Background(theme.Selected), s.TextColor(theme.OnSelected)))
	prose   = s.Of(s.FontSize(theme.TextBase), s.TextColor(theme.Ink), s.LineHeight(1.65), s.MinWidth(0))
	leadTxt = s.Of(s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), s.LineHeight(1.6), s.MinWidth(0))
	term    = s.Of(s.FontSize(theme.TextBase), s.FontWeight(s.Semibold), s.TextColor(theme.Ink), s.Width(128), s.NoShrink(true), s.LineHeight(1.65))
)

// Dialog is the usage guide.
func Dialog(m *model.Model) {
	kit.Sheet(m.HelpOpen, "使用说明", 860, 640, func() { View(m) })
}

// View is the content of the guide: the tabs and the article of the one chosen.
func View(m *model.Model) {
	tab := ui.NewSignal(0)
	ui.Column().Style(s.Width(180), s.NoShrink(true), s.Gap(2), s.Padding(16, 10), s.Background(theme.Muted), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Text("使用说明").Style(kit.PageHead, s.Padding(0, 10, 10, 10))
		for i, sec := range sections {
			ui.ButtonBase().Label(sec.label).FocusRing(false).Style(navItem, s.When(func() bool { return tab.Get() == i }, navOn)).
				OnClick(func() { tab.Set(i) }).Children(func() {
				kit.Icon(sec.icon, 16)
				ui.Text(sec.label).Style(kit.NoWrap)
			})
		}
	})
	ui.Column().Style(kit.Fill).Children(func() {
		kit.SheetHead(func() string { return sections[tab.Get()].label }, m.HelpOpen)
		var panels []func()
		for _, sec := range sections {
			panels = append(panels, func() {
				ui.ScrollView().Style(kit.Fill, s.Padding(4, 28, 28, 28), s.Gap(18)).Children(func() {
					ui.Text(sec.lead).Style(leadTxt)
					sec.body()
				})
			})
		}
		ui.TabPanels(tab, panels...)
	})
}

// block is a titled group of terms or paragraphs.
func block(title string, fn func()) {
	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Text(title).Style(kit.Heading, s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft))
		ui.Column().Style(kit.Card, s.Gap(10)).Children(fn)
	})
}

// def is a term and what it means.
func def(name, text string) {
	ui.Row().Style(s.Gap(16), s.Align(s.Start)).Children(func() {
		ui.Text(name).Style(term)
		ui.Text(text).Style(prose, kit.Fill)
	})
}

func para(text string) { ui.Text(text).Style(prose) }

func key(combo, text string) {
	ui.Row().Style(kit.Line, s.Gap(16)).Children(func() {
		ui.Row().Style(s.Width(128), s.NoShrink(true)).Children(func() { kit.Kbd(combo) })
		ui.Text(text).Style(prose, kit.Fill)
	})
}

func start() {
	block("三个页面", func() {
		def("记忆", "查看和编辑注入给 AI 的内容。")
		def("整理", "逐条核对体检发现的问题，查看后台整理。")
		def("项目", "管理项目的角色、场域和跨电脑同步。")
		def("分栏", "记忆页左边是项目，中间是列表，右边是详情；整理页和项目页是列表加详情。分隔线可以拖动，宽度会记住。")
	})
	block("记忆从哪来", func() {
		para("装好宿主 Hook 后，对话结束一会儿，后台会用你配置的整理模型把对话提炼成记忆。也可以在记忆页点「新建」手动写一条。")
		para("命令行 pro-memory 和这个窗口用的是同一份数据（默认在 ~/.pro-memory），在命令行或后台改动后，这里一秒内自动刷新。")
	})
	block("先做什么", func() {
		def("1. 配置模型", "在「设置 › 模型与召回」填整理模型和密钥，点「测试连通」确认能用。")
		def("2. 安装 Hook", "在「设置 › 宿主 Hook」给你用的 AI 工具点「预览安装」，看过改动再确认写入。")
		def("3. 登记项目", "在项目页点「扫描目录」，一次登记一整个工作目录。")
	})
}

func memories() {
	block("左栏", func() {
		def("全部记忆", "所有项目的记忆放在一起看。")
		def("全局", "所有项目共享的偏好和习惯。")
		def("项目", "点一个项目只看它的记忆；项目多时用上面的筛选框找。没有记忆的项目收在每组最后。")
	})
	block("中栏", func() {
		def("开场笔记", "选了项目后排在最前面：每次开会话都会整篇注入给 AI。")
		def("分类", "全部 / 决策 / 踩坑 / 流程 / 偏好 / 计划 / 事实，点一下只看这一类。")
		def("回收站", "遗忘的记忆，可以恢复。")
	})
	block("开场笔记", func() {
		def("全局档案", "所有项目共享的习惯和偏好，每次开会话都会注入。")
		def("项目笔记", "只在这个项目里注入的要点。")
		def("自动生成", "增删改记忆或后台整理后，笔记会按记忆重新生成；手改的内容会先存进快照。")
		def("上限", "行数和字节有上限，顶部的「行」「字节」显示用了多少；超出的部分保存时会被截掉。")
		def("快照", "每次保存前自动留一份旧版本，最近 5 份可以在「快照历史」里对比和还原。")
		def("冲突", "编辑时后台整理改了同一份笔记，会先让你对比两边再决定保存哪一份。")
	})
	block("原子事实", func() {
		def("筛选", "按原文筛当前列表，适合 IP、端口、配置项、报错码；状态和场域在「筛选」里选。")
		def("编辑", "改动会写成新版本，旧版本标为「已取代」，在「历史」里能看到每一版。")
		def("复核续期", "确认这条还对；计划类记忆会延长有效期。")
		def("遗忘", "移入回收站，可以撤销或之后恢复。之后一段时间（默认 180 天）后台整理不会再把它写回来。")
		def("批量", "按住 Ctrl 或 Shift 多选，或点「批量」，一次复核、改分类、移动或遗忘。")
		def("召回预演", "在搜索里选「召回预演」，模拟一次提问会注入哪些记忆。")
		def("状态", "活跃的会被注入；过期计划、已取代、已删除的只留作记录。")
	})
}

func tidy() {
	block("待处理", func() {
		para("记忆一有变化就会自动体检，不调用模型、不花钱。顶栏「整理」旁的数字是待处理的数量。列表上方的标签按类型筛选：红色的要逐条核对，绿色的可以多选一次处理。")
		def("近似重复", "内容几乎一样的几条记忆。选一条为准，改好合并后的正文再合并；其余标为「已取代」。")
		def("超长条目", "一条记忆写得太长。按空行分段，拆成几条。")
		def("过期计划", "超过有效期的计划：还要做就续期，做完了就遗忘。")
		def("低采纳", "被注入很多次却从没被 AI 用上，多半是噪音。")
		def("失效项目", "临时目录或已删除的目录留下的登记。")
		def("忽略", "这次不处理。相关记忆改动后会重新出现；可以撤销。")
	})
	block("瘦身提案", func() {
		para("在整理页列表上方切到「瘦身提案」，选一个项目点「生成提案」。整理模型会给出合并和退役建议，你可以先看、改笔记，再点「应用提案」。被合并或退役的记忆标为「已取代」，不会真的删掉。这一步会调用模型，可能产生费用。")
	})
	block("后台整理", func() {
		def("待整理捕获", "还没整理的新对话。")
		def("整理批次", "排队或连续失败后挂起的批次，原因写在整理日志里；处理好后点「恢复挂起」重试。")
		def("立即整理", "不等空闲，马上整理一次。会调用模型，可能产生费用。顶栏右侧可以看进度和取消。")
	})
}

func projects() {
	block("角色", func() {
		def("项目", "一个普通代码仓库。")
		def("Hub", "放着很多项目的工作目录。子项目默认继承它的场域。")
		def("参考仓库", "只拿来参考的仓库。对话提到它时会告诉 AI 它在哪，但记忆不会写进它。")
	})
	block("场域", func() {
		para("用来隔开不同的工作，比如个人和公司。不同场域的项目之间不会互相召回、互相写入。")
		para("改 Hub 的场域时，会先告诉你有几个继承它的子项目要一起改；单独设过场域的子项目不受影响。")
	})
	block("跨电脑同步", func() {
		para("开启后，项目的笔记和记忆会存进项目里的 .pro-memory/ 目录，随 Git 提交带到另一台电脑，拉取后自动合并。")
	})
	block("清理失效项目", func() {
		para("目录已经不在的项目：还有记忆的只归档，不删记忆；临时目录的登记直接删掉。清理前会先列出来让你确认。")
	})
}

func settings() {
	block("模型与召回", func() {
		def("整理模型", "把对话提炼成记忆、生成瘦身提案时用。")
		def("召回", "提问时挑出相关记忆。「本地词法召回」不联网；「决策模型」更准，失败时可以退回本地。")
		def("密钥", "优先读环境变量；也可以粘贴保存到本机凭据文件。保存后界面只显示来源，不会再显示密钥本身。")
	})
	block("宿主 Hook", func() {
		para("Hook 让 Claude Code、Codex、Cursor 等工具在开会话、提问时读到记忆，在对话结束时交给后台整理。")
		para("安装、更新、卸载都会先显示配置文件改动前后的对比，确认后才写入，并在同一目录留一份 .bak 备份。")
	})
	block("预算与策略", func() {
		para("调整开场笔记的行数和字节上限、每次提问最多注入几条、计划的有效期、遗忘后多久不再写回，以及后台整理的等待时间。把鼠标停在设置项名称上可以看到说明。")
	})
	block("健康诊断", func() {
		para("检查配置、数据库、对话来源、整理模型和 Hook 是否正常。「复制诊断信息」复制的内容不含密钥，可以直接发给别人帮忙看。")
	})
}

func keys() {
	block("全局", func() {
		key("Ctrl K", "搜索记忆、跳转、打开项目或执行操作")
		key("Ctrl 1 / 2 / 3", "切换到记忆 / 整理 / 项目")
		key("F1", "打开使用说明")
		key("Ctrl ,", "打开设置")
		key("Esc", "关闭弹窗、退出全屏或编辑")
		key("/", "聚焦当前列表的筛选框")
	})
	block("列表", func() {
		key("J / K", "下一条 / 上一条")
		key("Ctrl A", "全选（多选后显示批量操作）")
	})
	block("记忆页", func() {
		key("E", "编辑选中的记忆或笔记")
		key("Delete", "遗忘选中的记忆")
		key("Ctrl S", "保存")
	})
	block("整理页", func() {
		key("A", "应用：合并、拆分、续期、遗忘或清理")
		key("E", "改写合并或拆分后的正文")
		key("D", "忽略或保留")
	})
}
