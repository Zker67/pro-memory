// Package shell owns the window frame, retained pages, command palette,
// global shortcuts and background watchers.
package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/help"
	"github.com/Zker67/pro-memory/gui/views/history"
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
	surface   = s.Of(kit.Fill, s.Width(s.Fill), s.Background(theme.Paper), s.BorderWidth(1, 0, 0, 1), s.BorderColor(theme.Line),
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
	pal.Placeholder = "搜索记忆、会话、项目或执行命令…"
	pal.EmptyText = "没有匹配的结果"
	pal.Label = "搜索或跳转"
	pal.Width = 680
	pal.Height = 536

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
	// Modal layers suppress shell shortcuts. Leave focused editors and
	// search fields alone even if they don't handle this key themselves.
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyF, func() {
		if !pal.Open.Peek() && !c.FocusTakesText() {
			openLibrary(m, "unified", "")
		}
	})
	ui.Shortcut(0, ui.KeyF1, func() { m.HelpOpen.Set(true) })
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { m.SettingsOpen.Set(true) })
	for i := range model.PageNames {
		p := model.Page(i)
		ui.Shortcut(ui.Cmd, ui.Key1+ui.Key(i), func() { go2(m, p) })
	}
}

func go2(m *model.Model, p model.Page) {
	if p == model.PageMemories {
		openLibrary(m, "memory-home", "")
		return
	}
	m.Page.Set(p)
	m.SavePrefs()
}

func openLibrary(m *model.Model, view, query string) {
	m.Navigate(model.Target{Page: model.PageMemories, View: view, Query: query})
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
	views := []func(*model.Model){memories.View, tidy.View, projects.View, history.View}
	for i, view := range views {
		p := model.Page(i)
		ui.Show(func() bool { return p == m.Page.Get() || visited.Get()[p] }, func() {
			ui.Column().Style(kit.Fill, s.Width(s.Fill)).Hidden(func() bool { return m.Page.Get() != p }).Children(func() { view(m) })
		})
	}
}
