// Package shell is the window's frame: the title bar drawn under the system's window controls, with
// the tabs of the three pages (记忆, 整理 with what waits for a decision, 项目), the search field in its
// middle (Ctrl+K) and the background tasks and appearance at its end, the page host, the
// dialogs every page shares, the global shortcuts, and the watchers that refresh every page when
// memory changes on disk. The usage guide and settings open from the foot of each page's navigation.
package shell

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/brand"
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
const TitleBarHeight = 48

// SetAppearance tells the platform the appearance chosen (theme.ModeSystem, ModeLight or ModeDark), so
// that the window's own controls follow it; main sets it, tests leave it a no-op.
var SetAppearance = func(mode string) {}

var (
	rootStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Ground), s.Font(theme.Font), s.TextColor(theme.Ink))
	tabStyle  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(7), s.Height(32), s.Padding(0, 12), s.NoShrink(true), s.Radius(theme.RadiusMD),
		s.FontSize(theme.TextBase), s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)), s.Pressed(s.Background(theme.Pressed)))
	tabOn   = s.Of(s.Background(theme.Selected), s.TextColor(theme.Ink), s.FontWeight(s.Semibold), s.Hover(s.Background(theme.Selected)))
	surface = s.Of(kit.Fill, s.Width(s.Fill), s.Background(theme.Paper), s.BorderWidth(1, 0, 0, 1), s.BorderColor(theme.Line),
		s.Radius(theme.RadiusXL, 0, 0, 0), s.Overflow(s.Clip))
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
	m.WatchPending(c)
	m.WatchIcons(c)
	pal := command.NewState()
	pal.Placeholder = "搜索记忆、项目，或跳转、执行操作…"
	pal.EmptyText = "没有匹配的结果"
	pal.Label = "搜索"
	pal.Width = 620
	pal.Height = 400

	ui.Column().Style(rootStyle).Children(func() {
		titleBar(m, pal)
		ui.Column().Style(surface).Children(func() { pages(m) })
	})
	settings.Dialog(m)
	help.Dialog(m)
	memories.RecallDialog(m)
	kit.Install(c)
	search(m, pal)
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
	ui.Row().DragWindow().Style(kit.Line, s.Gap(0), s.NoShrink(true), s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, TitleBarHeight)), s.Padding(0, b.Right+12, 0, b.Left+16))
	})).Children(func() {
		ui.Row().Style(kit.Line, s.Gap(8), s.MarginRight(24)).Children(func() {
			ui.Image(brand.Logo).Style(s.Width(20), s.Height(20), s.NoShrink(true))
			ui.Text("Pro Memory").Style(s.FontSize(theme.TextMD), s.FontWeight(s.Semibold), kit.NoWrap)
		})
		ui.Row().Style(kit.Line, s.Gap(4)).Children(func() {
			for i, name := range model.PageNames {
				tab(m, model.Page(i), name)
			}
		})
		ui.Box().Style(s.Grow(1))
		ui.ButtonBase().Label("搜索或跳转").FocusRing(false).Style(kit.Line, s.Attach(s.AnchorCenter, s.AnchorCenter),
			s.Width(func() s.Length { return s.Px(min(340, max(200, c.Size().Get().Width-760))) }),
			s.Height(28), s.Padding(0, 10), s.Radius(theme.RadiusMD), s.Background(theme.Muted), s.BorderWidth(1), s.BorderColor(theme.Line),
			s.TextColor(theme.InkSoft), s.Hover(s.Background(theme.Hover)), s.Cursor(s.CursorPointer)).
			OnClick(func() { pal.Open.Set(true) }).Children(func() {
			kit.Icon("Search", 14)
			ui.Text("搜索或跳转…").Style(s.FontSize(theme.TextMD), kit.Fill, kit.OneLine)
			kit.Kbd("Ctrl K")
		})
		ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
			tasks(m)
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
	})
}

// tab is a page's tab in the title bar; the organize tab carries what waits for a decision.
func tab(m *model.Model, p model.Page, name string) {
	on := func() bool { return m.Page.Get() == p }
	ui.ButtonBase().Label(name).FocusRing(false).Style(tabStyle, s.When(on, tabOn)).Checked(on).
		Tooltip(fmt.Sprintf("%s（Ctrl+%d）", name, int(p)+1)).OnClick(func() { go2(m, p) }).Children(func() {
		kit.Icon(model.PageIcons[p], 16)
		ui.Text(name).Style(kit.NoWrap)
		if p == model.PageOrganize {
			ui.Show(func() bool { return m.PendingCount() > 0 }, func() {
				ui.Text(func() string { return fmt.Sprint(m.PendingCount()) }).Style(s.FontSize(theme.TextMD), s.FontWeight(s.Medium),
					s.TextColor(theme.Danger), s.FontFeatures("tnum"), kit.NoWrap)
			})
		}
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
			ui.Column().Style(kit.Fill, s.Width(s.Fill)).Hidden(func() bool { return m.Page.Get() != p }).Children(func() { view(m) })
		})
	}
}
