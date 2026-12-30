package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/brand"
	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/gui/views/memories"
)

// Keep the original page numbers and keyboard shortcuts independent of
// visual grouping. The reserved system controls may be on either edge.
func titleBar(m *model.Model, pal *command.State) {
	c := ui.Current()
	bar := c.TitleBar()
	room := func() float32 {
		b := bar.Get()
		return c.Size().Get().Width - b.Left - b.Right
	}
	compact := func() bool { return room() < 1040 }
	dense := s.Of(s.When(compact, s.Padding(0, 7), s.Gap(5)),
		s.When(func() bool { return room() < 860 }, s.Padding(0, 4), s.Gap(4)))
	tab := func(p model.Page) {
		on := func() bool {
			if m.Page.Get() != p {
				return false
			}
			if p != model.PageMemories {
				return true
			}
			active := m.MemoryView.Get()
			return active == "" || active == "shared"
		}
		var count func() int
		if p == model.PageOrganize {
			count = m.PendingCount
		}
		kit.TitleTab(model.PageNames[p], model.PageIcons[p], ui.ShortcutText(ui.Cmd, ui.Key1+ui.Key(p)), dense, on, func() { go2(m, p) }, count)
	}
	ui.Row().DragWindow().Style(kit.Line, s.Gap(0), s.NoShrink(true), s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, TitleBarHeight)), s.Padding(0, b.Right+12, 0, b.Left+16))
	})).Children(func() {
		ui.Row().Style(kit.Line, s.Gap(8), s.MarginRight(22), s.NoShrink(true), s.When(compact, s.MarginRight(12))).Children(func() {
			ui.Image(brand.Logo).Style(s.Width(20), s.Height(20), s.NoShrink(true))
			ui.Show(func() bool { return !compact() }, func() {
				ui.Text("Pro Memory").Style(s.FontSize(theme.TextMD), s.FontWeight(s.Semibold), kit.NoWrap)
			})
		})
		group := s.Of(kit.Line, s.NoShrink(true), s.Gap(3))
		ui.Row().Label("记忆管理").Style(group).Children(func() {
			tab(model.PageMemories)
			tab(model.PageOrganize)
			tab(model.PageProjects)
		})
		ui.Box().Style(s.Width(1), s.Height(18), s.Background(theme.LineStrong), s.Margin(0, 12), s.NoShrink(true), s.When(compact, s.Margin(0, 8)))
		ui.Row().Label("客户端资料").Style(group).Children(func() {
			memories.NativeTab(m, dense)
			tab(model.PageHistory)
		})
		// Center the sole search entry in the space left by navigation and
		// status, keeping a draggable strip even when either count grows.
		ui.Row().Style(kit.Line, kit.Fill, s.Justify(s.Center), s.Padding(0, 26)).Children(func() {
			commandButton(pal)
		})
		ui.Row().Label("工具与状态").Style(kit.Line, s.Gap(4), s.NoShrink(true), s.When(compact, s.Gap(1))).Children(func() {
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

func commandButton(pal *command.State) {
	key := ui.ShortcutText(ui.Cmd, ui.KeyK)
	button := ui.ButtonBase().Label("搜索或跳转").Tooltip("搜索或跳转（"+key+"）").FocusRing(false).
		Style(kit.Line, s.Width(s.Fill), s.MaxWidth(340), s.Height(30), s.Gap(7), s.Padding(0, 10), s.Radius(theme.RadiusMD), s.Cursor(s.CursorPointer),
			s.Background(theme.Muted), s.BorderWidth(1), s.BorderColor(theme.Line), s.TextColor(theme.InkSoft),
			s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)), s.When(pal.Open.Get, s.Background(theme.Pressed))).
		OnClick(func() { pal.Open.Set(true) })
	size := button.Size()
	button.Children(func() {
		kit.Icon("Search", 15)
		ui.Text("搜索或跳转…").Style(s.FontSize(theme.TextMD), kit.Fill, kit.OneLine)
		ui.Show(func() bool { return size.Get().Width >= 194 }, func() { kit.Kbd(key) })
	})
}
