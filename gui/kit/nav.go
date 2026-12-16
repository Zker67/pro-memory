package kit

// A workbench's navigation column: a three-level tree of views with counts, section titles, and the
// foot that stays at the bottom (budgets, what is pending, the usage guide and settings). After
// Kioku's MemoryIndexRail (apps/web/src/components/MemoryIndexRail.vue, layout.css .k-tree-*; see
// NOTICE). A chosen item has a quiet ground and a heavier weight, never a bar at its edge.

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

var (
	navItemBase = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(9), s.Padding(0, 9), s.Width(s.Fill), s.Radius(theme.RadiusMD),
		s.Cursor(s.CursorPointer), s.TextColor(theme.InkSoft), s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)),
		s.Pressed(s.Background(theme.Pressed)))
	navItemOn = s.Of(s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.FontWeight(s.Semibold),
		s.Hover(s.Background(theme.Selected), s.TextColor(theme.OnSelected)))
	navLevels = []s.Attr{
		s.Of(s.Height(34), s.FontSize(theme.TextBase)),
		s.Of(s.Height(32), s.FontSize(theme.TextMD)),
		s.Of(s.Height(30), s.FontSize(theme.TextMD)),
	}
	countStyle = s.Of(s.Font(theme.Mono), s.FontSize(theme.TextSM), s.FontFeatures("tnum"), NoWrap, s.NoShrink(true))
)

// NavItemOptions describe an item of a navigation tree.
type NavItemOptions struct {
	Level int    // 0, 1 or 2
	Icon  string // "" for none
	// Image is a picture shown instead of Icon while it gives one (a project's own icon); nil for none.
	Image    func() ui.ImageSource
	Label    string
	Mono     bool          // the label is a key or slug, set in the mono font
	Count    func() string // "" for none
	Selected func() bool
	Tone     func() s.Color // the count's color when it means something (nil for the quiet default)
	Tip      string
	OnClick  func()
	Menu     func(m *ui.Menu) // the context menu, nil for none
}

// NavItem makes an item of a navigation tree.
func NavItem(o NavItemOptions) ui.Element {
	level := min(max(o.Level, 0), 2)
	sel := o.Selected
	if sel == nil {
		sel = func() bool { return false }
	}
	b := ui.ButtonBase().Label(o.Label).FocusRing(false).Style(navItemBase, navLevels[level], s.When(sel, navItemOn)).
		Checked(sel).Children(func() {
		icon := func() {
			if o.Icon != "" {
				Icon(o.Icon, 16).Style(s.TextColor(func() s.Color {
					if sel() {
						return theme.Ink
					}
					return theme.InkSoft
				}))
			}
		}
		if o.Image != nil {
			ui.Dynamic(func() {
				if src := o.Image(); src != nil {
					Picture(src, 16)
					return
				}
				icon()
			})
		} else {
			icon()
		}
		label := ui.Text(o.Label).Style(Fill, OneLine)
		if o.Mono {
			label.Style(s.Font(theme.Mono), s.FontSize(12.5))
		}
		if o.Count != nil {
			ui.Text(o.Count).Style(countStyle, s.TextColor(func() s.Color {
				switch {
				case sel():
					return theme.OnSelectedMuted
				case o.Tone != nil:
					return o.Tone()
				}
				return theme.InkFaint
			}))
		}
	})
	if o.OnClick != nil {
		b.OnClick(o.OnClick)
	}
	if o.Tip != "" {
		b.Tooltip(o.Tip)
	}
	if o.Menu != nil {
		b.ContextMenu(o.Menu)
	}
	return b
}

// NavGroup indents the items fn makes under the item above them, with a guide line in line with its
// icon (level 1 under a top item, level 2 under a level 1 one).
func NavGroup(level int, fn func()) ui.Element {
	line := theme.Line
	return ui.Column().Style(s.MarginLeft(17), s.PaddingLeft(6), s.BorderWidth(0, 0, 0, 1), s.BorderColor(line), s.Gap(2)).Children(fn)
}

// NavSection is a titled group, under a rule, as the projects under the views.
func NavSection(title string, count func() string, fn func()) ui.Element {
	return ui.Column().Style(s.Gap(2), s.MarginTop(10), s.PaddingTop(10), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(func() {
		ui.Row().Style(Line, s.Height(26), s.Padding(0, 9)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.TextSM), s.FontWeight(s.Medium), s.TextColor(theme.InkMuted), Fill)
			if count != nil {
				ui.Text(count).Style(countStyle, s.TextColor(theme.InkFaint))
			}
		})
		fn()
	})
}

// NavColumn is the navigation pane's body: the tree scrolling over the foot, which stays.
func NavColumn(tree, foot func()) {
	ui.ScrollView().Style(Fill, s.Width(s.Fill), s.Padding(10, 10, 12, 10), s.Gap(2)).Children(tree)
	if foot != nil {
		ui.Column().Style(s.NoShrink(true), s.Width(s.Fill), s.Gap(6), s.Padding(10, 12, 12, 12),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line)).Children(foot)
	}
}

// BudgetMeter is a line naming a budget and how much of it is used, over a 4 DIP bar: ink while it
// fits, ochre once over. Clicking it runs click (nil for none).
func BudgetMeter(label string, used, total func() int, unit string, click func()) ui.Element {
	over := func() bool { return total() > 0 && used() > total() }
	b := ui.ButtonBase().Label(label).FocusRing(false).Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(5), s.Width(s.Fill),
		s.Cursor(s.CursorPointer), s.Padding(2, 0)).Children(func() {
		ui.Row().Style(Line, s.Gap(6)).Children(func() {
			Icon("Gauge", 13).Style(s.TextColor(func() s.Color {
				if over() {
					return theme.Warning
				}
				return theme.InkFaint
			}))
			ui.Text(label).Style(s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft), Fill, OneLine)
			ui.Text(func() string { return fmt.Sprintf("%d / %d %s", used(), total(), unit) }).Style(countStyle, s.TextColor(func() s.Color {
				if over() {
					return theme.Warning
				}
				return theme.InkMuted
			}))
		})
		ui.Box().Style(s.Height(4), s.Width(s.Fill), s.Radius(2), s.Overflow(s.Clip), s.Background(theme.Selected)).Children(func() {
			ui.Box().Style(s.Height(s.Fill), s.Background(func() s.Color {
				if over() {
					return theme.Warning
				}
				return theme.Ink
			}), s.Width(func() s.Length {
				t := total()
				if t <= 0 {
					return s.Percent(0)
				}
				return s.Percent(min(100, float32(used())*100/float32(t)))
			}))
		})
	})
	if click != nil {
		b.OnClick(click)
	}
	return b
}

// FootLink is a line in a navigation foot that goes somewhere: an icon, a label, and a value at the end.
func FootLink(icon, label string, value func() string, tone s.Color, click func()) ui.Element {
	return ui.ButtonBase().Label(label).FocusRing(false).Style(Line, s.Gap(6), s.Height(24), s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Hover(s.TextColor(theme.Ink))).OnClick(click).Children(func() {
		Icon(icon, 13).Style(s.TextColor(tone))
		ui.Text(label).Style(s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft), Fill, OneLine)
		ui.Text(value).Style(s.FontSize(theme.TextSM), s.FontWeight(s.Semibold), s.TextColor(tone), NoWrap)
	})
}

// NavTools is the line at the very bottom of every page's navigation: the usage guide and settings,
// both dialogs (F1, Ctrl+,).
func NavTools(help, settings *ui.Signal[bool]) ui.Element {
	item := func(icon, label, tip string, open *ui.Signal[bool]) {
		ui.ButtonBase().Label(label).FocusRing(false).Style(Line, s.Gap(6), s.Height(28), s.Padding(0, 8), Fill, s.Cursor(s.CursorPointer),
			s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), s.Hover(s.Background(theme.Accented), s.TextColor(theme.Ink)),
			s.When(open.Get, s.Background(theme.Selected), s.TextColor(theme.OnSelected))).
			Tooltip(tip).OnClick(func() { open.Set(true) }).Children(func() {
			Icon(icon, 15)
			ui.Text(label).Style(NoWrap, OneLine)
		})
	}
	return ui.Row().Style(Line, s.Gap(4), s.Width(s.Fill)).Children(func() {
		item("CircleHelp", "使用说明", "使用说明（F1）", help)
		item("Settings", "设置", "设置（Ctrl+,）", settings)
	})
}
