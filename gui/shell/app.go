// Package shell is the window's frame: the title bar drawn under the system's window controls, the
// rail of the three pages (with the usage guide and settings at its foot), the page host, the command palette (Ctrl+K), the global shortcuts and the
// watcher that refreshes every page when memory changes on disk.
package shell

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/help"
	"github.com/Zker67/pro-memory/gui/views/memories"
	"github.com/Zker67/pro-memory/gui/views/projects"
	"github.com/Zker67/pro-memory/gui/views/settings"
	"github.com/Zker67/pro-memory/gui/views/tidy"
)

// TitleBarHeight is the height of the title bar the view draws.
const TitleBarHeight = 44

// Narrow is the window width under which the rail shows icons only.
const Narrow = 1060

// SetAppearance tells the platform the appearance chosen (theme.ModeSystem, ModeLight or ModeDark), so
// that the window's own controls follow it; main sets it, tests leave it a no-op.
var SetAppearance = func(mode string) {}

var (
	rootStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Ground), s.Font(theme.Font), s.TextColor(theme.Ink))
	navItem   = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Gap(10), s.Height(36), s.Padding(0, 10), s.Radius(theme.RadiusMD),
		s.FontSize(theme.TextBase), s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)), s.Pressed(s.Background(theme.Pressed)))
	navOn   = s.Of(s.Background(theme.Selected), s.TextColor(theme.Ink), s.FontWeight(s.Semibold), s.Hover(s.Background(theme.Selected)))
	surface = s.Of(kit.Fill, s.Background(theme.Paper), s.BorderWidth(1, 0, 0, 1), s.BorderColor(theme.Line), s.Radius(theme.RadiusXL, 0, 0, 0), s.Overflow(s.Clip))
)

// View is the window's root view.
func View(m *model.Model) {
	c := ui.Current()
	ui.Effect(func() {
		mode := m.Mode.Get()
		theme.Apply(c, mode)
		SetAppearance(mode)
	})
	m.Watch(c)
	size := c.Size()
	narrow := ui.NewMemo(func() bool { return size.Get().Width < Narrow })
	pal := command.NewState()
	pal.Placeholder = "跳转页面、打开项目或执行操作…"
	pal.EmptyText = "没有匹配的命令"
	pal.Label = "命令面板"

	ui.Column().Style(rootStyle).Children(func() {
		titleBar(m, pal)
		ui.Row().Style(kit.Fill, s.Align(s.Stretch)).Children(func() {
			rail(m, narrow)
			ui.Column().Style(surface).Children(func() { pages(m) })
		})
	})
	settings.Dialog(m)
	help.Dialog(m)
	kit.Install(c)
	palette(m, pal)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { pal.Open.Set(!pal.Open.Peek()) })
	ui.Shortcut(0, ui.KeyF1, func() { m.HelpOpen.Set(true) })
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { m.SettingsOpen.Set(true) })
	for i := range model.PageNames {
		p := model.Page(i)
		ui.Shortcut(ui.Cmd, ui.Key1+ui.Key(i), func() { go2(m, p) })
	}
}

func go2(m *model.Model, p model.Page) {
	m.Page.Set(p)
	m.SavePrefs()
}

func titleBar(m *model.Model, pal *command.State) {
	c := ui.Current()
	bar := c.TitleBar()
	ui.Row().DragWindow().Style(kit.Line, s.NoShrink(true), s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, TitleBarHeight)), s.Padding(0, b.Right+10, 0, b.Left+16))
	})).Children(func() {
		ui.Row().Style(kit.Line, s.Gap(8)).Children(func() {
			ui.Box().Style(s.Width(18), s.Height(18), s.Radius(5), s.Background(theme.Primary), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text("P").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(theme.PrimaryText))
			})
			ui.Text("Pro Memory").Style(s.FontSize(theme.TextMD), s.FontWeight(s.Semibold), kit.NoWrap)
		})
		ui.Box().Style(s.Grow(1))
		ui.ButtonBase().Label("搜索或跳转").FocusRing(false).Style(kit.Line, s.Attach(s.AnchorCenter, s.AnchorCenter),
			s.Width(func() s.Length { return s.Px(min(340, max(200, c.Size().Get().Width-560))) }),
			s.Height(28), s.Padding(0, 10), s.Radius(theme.RadiusMD), s.Background(theme.Muted), s.BorderWidth(1), s.BorderColor(theme.Line),
			s.TextColor(theme.InkSoft), s.Hover(s.Background(theme.Hover)), s.Cursor(s.CursorPointer)).
			OnClick(func() { pal.Open.Set(true) }).Children(func() {
			kit.Icon("Search", 14)
			ui.Text("搜索或跳转…").Style(s.FontSize(theme.TextMD), kit.Fill, kit.OneLine)
			kit.Kbd("Ctrl K")
		})
		ui.Dynamic(func() {
			name, tip, next := "Monitor", "外观：跟随系统", theme.ModeLight
			switch m.Mode.Get() {
			case theme.ModeLight:
				name, tip, next = "Sun", "外观：浅色", theme.ModeDark
			case theme.ModeDark:
				name, tip, next = "Moon", "外观：深色", theme.ModeSystem
			}
			kit.IconButton(name, tip, func() { m.Mode.Set(next); m.SavePrefs() }).Style(kit.Soft)
		})
	})
}

func rail(m *model.Model, narrow *ui.Memo[bool]) {
	ui.Column().Style(s.NoShrink(true), s.Gap(2), s.Padding(4, 10, 12, 10),
		s.Width(func() s.Length {
			if narrow.Get() {
				return s.Px(60)
			}
			return s.Px(196)
		})).Children(func() {
		for i, name := range model.PageNames {
			p := model.Page(i)
			ui.ButtonBase().Label(name).FocusRing(false).Style(navItem, s.When(func() bool { return m.Page.Get() == p }, navOn), s.When(narrow.Get, s.Justify(s.Center))).
				Tooltip(fmt.Sprintf("%s（Ctrl+%d）", name, i+1)).OnClick(func() { go2(m, p) }).Children(func() {
				kit.Icon(model.PageIcons[i], 17)
				ui.Text(name).Style(kit.NoWrap).Hidden(narrow)
			})
		}
		ui.Box().Style(s.Grow(1))
		footItem("使用说明", "CircleHelp", "使用说明（F1）", m.HelpOpen, narrow)
		footItem("设置", "Settings", "设置（Ctrl+,）", m.SettingsOpen, narrow)
		status(m, narrow)
	})
}

// footItem opens a dialog from the foot of the rail.
func footItem(name, icon, tip string, open *ui.Signal[bool], narrow *ui.Memo[bool]) {
	ui.ButtonBase().Label(name).FocusRing(false).Style(navItem, s.When(open.Get, navOn), s.When(narrow.Get, s.Justify(s.Center))).
		Tooltip(tip).OnClick(func() { open.Set(true) }).Children(func() {
		kit.Icon(icon, 17)
		ui.Text(name).Style(kit.NoWrap).Hidden(narrow)
	})
}

// status is the pipeline's health at the foot of the rail.
func status(m *model.Model, narrow *ui.Memo[bool]) {
	type look struct {
		tone s.Color
		text string
	}
	l := ui.NewMemoFunc(func() look {
		ss := m.SyncStatus.Get()
		switch {
		case m.SyncBusy.Get() != "" || ss.Running:
			return look{theme.Info, "正在整理"}
		case ss.PausedJobs > 0:
			return look{theme.Warning, fmt.Sprintf("%d 个批次挂起", ss.PausedJobs)}
		case ss.LLMError != "":
			return look{theme.InkFaint, "整理模型未就绪"}
		case ss.PendingJobs+ss.PendingCaptures > 0:
			return look{theme.InkSoft, fmt.Sprintf("%d 条待整理", ss.PendingJobs+ss.PendingCaptures)}
		}
		return look{theme.Success, "记忆已同步"}
	}, nil)
	ui.ButtonBase().Label(func() string { return l.Get().text }).FocusRing(false).Style(navItem, s.Height(32), s.FontSize(theme.TextSM), s.When(narrow.Get, s.Justify(s.Center))).
		Tooltip(func() string { return "上次整理：" + kit.Ago(m.SyncStatus.Get().LastSyncAt) }).
		OnClick(func() { go2(m, model.PageTidy) }).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Margin(0, 4, 0, 4),
			s.Background(func() s.Color { return l.Get().tone }))
		ui.Text(func() string { return l.Get().text }).Style(kit.OneLine).Hidden(narrow)
	})
}

// pages mounts each page the first time it is shown and keeps it (and its drafts) while hidden.
func pages(m *model.Model) {
	visited := ui.NewSignalFunc(map[model.Page]bool{}, nil)
	ui.Watch(m.Page.Get, func(p, _ model.Page) {
		if !visited.Peek()[p] {
			next := map[model.Page]bool{p: true}
			for k := range visited.Peek() {
				next[k] = true
			}
			visited.Set(next)
		}
	})
	views := []func(*model.Model){memories.View, tidy.View, projects.View}
	for i, view := range views {
		p := model.Page(i)
		ui.Show(func() bool { return p == m.Page.Get() || visited.Get()[p] }, func() {
			ui.Column().Style(kit.Fill).Hidden(func() bool { return m.Page.Get() != p }).Children(func() { view(m) })
		})
	}
}

func palette(m *model.Model, pal *command.State) {
	items := ui.NewMemoFunc(func() []command.Item {
		var out []command.Item
		for i, name := range model.PageNames {
			out = append(out, command.Item{ID: fmt.Sprintf("page:%d", i), Title: "前往" + name, Keywords: "page go",
				Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.Key1 + ui.Key(i)}})
		}
		out = append(out,
			command.Item{ID: "add", Title: "新建记忆", Detail: "写入当前选中的范围", Keywords: "add new fact"},
			command.Item{ID: "sync", Title: "立即整理", Detail: "把新对话提炼进记忆", Keywords: "sync", Disabled: m.SyncBusy.Get() != ""},
			command.Item{ID: "retry", Title: "恢复挂起批次", Keywords: "retry failed", Disabled: m.SyncBusy.Get() != ""},
			command.Item{ID: "scan", Title: "扫描目录登记项目", Keywords: "scan projects"},
			command.Item{ID: "settings", Title: "打开设置", Keywords: "settings preferences config", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyComma}},
			command.Item{ID: "help", Title: "使用说明", Keywords: "help guide", Shortcut: command.Shortcut{Key: ui.KeyF1}},
			command.Item{ID: "theme", Title: "切换外观", Detail: "跟随系统 / 浅色 / 深色", Keywords: "theme dark light"},
			command.Item{ID: "global", Title: "打开全局档案", Keywords: "global profile"},
		)
		for _, p := range m.Projects.Get() {
			if p.Status != "active" {
				continue
			}
			out = append(out, command.Item{ID: "project:" + p.Key, Title: "打开项目：" + p.Name, Detail: p.Root, Keywords: p.Aliases + " " + p.Realm})
		}
		return out
	}, nil)
	c := ui.Current()
	command.Palette(pal, items, func(id string) {
		var page int
		switch {
		case id == "add":
			go2(m, model.PageMemories)
			m.AddFactOpen.Set(true)
		case id == "sync" || id == "retry":
			go2(m, model.PageTidy)
			m.StartSync(c, id == "retry", func(_ string, err error) {
				if err != nil {
					kit.Fail(c, "整理没有完成", fmt.Errorf("%s", model.HumanError(err)))
					return
				}
				kit.Done(c, "整理完成")
			})
		case id == "scan":
			go2(m, model.PageProjects)
			m.ScanOpen.Set(true)
		case id == "settings":
			m.SettingsOpen.Set(true)
		case id == "help":
			m.HelpOpen.Set(true)
		case id == "theme":
			next := map[string]string{theme.ModeSystem: theme.ModeLight, theme.ModeLight: theme.ModeDark, theme.ModeDark: theme.ModeSystem}
			m.Mode.Set(next[m.Mode.Peek()])
			m.SavePrefs()
		case id == "global":
			m.OpenScope("global")
		case len(id) > 8 && id[:8] == "project:":
			m.OpenScope(id[8:])
		default:
			if _, err := fmt.Sscanf(id, "page:%d", &page); err == nil {
				go2(m, model.Page(page))
			}
		}
	})
}
