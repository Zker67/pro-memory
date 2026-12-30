package kit

// A workbench's list column: the filter bar, the meta line under it, the pills of the filters on,
// the rows (inverted when chosen), the batch bar at the bottom, and the loading and empty states.
// After Kioku's ListFilterBar, MemoryList and MemoryListRow (apps/web/src/components/; see NOTICE).

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

var (
	// ListRowStyle is the style of a workbench list's rows; give it to ui.List's RowStyle, with
	// ChosenRows for the inverted look of the rows chosen.
	ListRowStyle = s.Of(s.Padding(11, 14, 11, 14), s.Gap(5), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line), s.Radius(0),
		s.Hover(s.Background(theme.Hover)))
	filterBar = s.Of(Line, s.Gap(0), s.Height(40), s.NoShrink(true), s.Background(theme.Sheet), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line),
		s.FocusWithin(s.Background(theme.Paper)))
	metaRow = s.Of(Line, s.Gap(6), s.Height(30), s.NoShrink(true), s.Padding(0, 6, 0, 12), s.Background(theme.Rail),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line), s.FontSize(theme.TextSM), s.TextColor(theme.InkMuted))
	barButton = s.Of(Line, s.Gap(5), s.Height(s.Fill), s.Padding(0, 10), s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), s.NoShrink(true),
		s.Cursor(s.CursorPointer), s.BorderWidth(0, 0, 0, 1), s.BorderColor(theme.Line), s.Hover(s.Background(theme.Rail), s.TextColor(theme.Ink)))
	linkButton = s.Of(Line, s.Gap(4), s.Height(24), s.Padding(0, 6), s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft), s.NoShrink(true),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Elevated), s.TextColor(theme.Ink)))
)

// ChosenRows gives a list's rows their padding and separators, and chosen rows a quiet ground, with or
// without the focus. The row style goes last: MyGo's SelectionColor resets the rows to the list's
// own row style.
func ChosenRows[T any, K comparable](l *ui.ListElement[T, K]) *ui.ListElement[T, K] {
	return l.SelectionColor(theme.Selected).SelectionTextColor(theme.Ink).RowStyle(ListRowStyle)
}

// RowIcon is the icon at the start of a list row, in a small tinted square.
func RowIcon(icon string, tone s.Color) ui.Element {
	return ui.Box().Style(s.Width(28), s.Height(28), s.Radius(theme.RadiusMD), s.Background(tone.Alpha(0.12)), s.Align(s.Center),
		s.Justify(s.Center), s.NoShrink(true), s.MarginTop(1)).Children(func() {
		Icon(icon, 15).Style(s.TextColor(tone))
	})
}

// Picture shows an image, such as a project's own icon, n by n in its own colors.
func Picture(src ui.ImageSource, n float32) ui.Element {
	return ui.Image(func() ui.ImageSource { return src }).Style(s.Width(n), s.Height(n), s.NoShrink(true))
}

// RowPicture is a list row's leading mark: the picture img gives (a project's own icon) while it gives
// one, else RowIcon.
func RowPicture(img func() ui.ImageSource, icon string, tone s.Color) {
	ui.Dynamic(func() {
		if src := img(); src != nil {
			Picture(src, 28).Style(s.MarginTop(1))
			return
		}
		RowIcon(icon, tone)
	})
}

// OnRow picks a color for text in a list row: normal, or on when the row is chosen.
func OnRow(chosen func() bool, normal, on s.Color) s.Attr {
	return s.TextColor(func() s.Color {
		if chosen() {
			return on
		}
		return normal
	})
}

// FilterBar is the field filtering a list, with buttons at its end. "/" focuses it from anywhere on
// the page while active() is true; Escape empties it.
func FilterBar(query *ui.Signal[string], placeholder string, active func() bool, buttons func()) ui.Element {
	var input *ui.TextInputElement
	bar := ui.Row().Style(filterBar).Children(func() {
		// SearchField draws its own magnifier in its left padding.
		input = SearchField(query).Placeholder(placeholder)
		input.Label(placeholder)
		input.Style(Fill, s.Height(s.Fill), s.Background(s.Transparent), s.BorderWidth(0), s.PaddingLeft(30), s.MarginLeft(6),
			s.FontSize(theme.TextMD))
		input.OnTextKey(func(k ui.TextKey) bool {
			// Escape empties the field; on an empty field it goes on, to whatever closes next.
			if k.Key == ui.KeyEscape && query.Peek() != "" {
				query.Set("")
				return true
			}
			return false
		})
		if buttons != nil {
			buttons()
		}
	})
	ui.Shortcut(0, ui.KeySlash, func() {
		if active == nil || active() {
			input.Focus()
			input.SetTextSelection(0, len(query.Peek()))
		}
	})
	return bar
}

// BarButton is a button at the end of a filter bar: an icon, a label, and a count badge when count
// gives one.
func BarButton(icon, label string, click func(), count func() int) ui.Element {
	b := ui.ButtonBase().Label(label).FocusRing(false).Style(barButton).OnClick(click).Children(func() {
		Icon(icon, 14)
		ui.Text(label).Style(NoWrap)
		if count != nil {
			ui.Show(func() bool { return count() > 0 }, func() {
				ui.Text(func() string { return strconv.Itoa(count()) }).Style(s.FontSize(theme.TextXS), s.FontWeight(s.Semibold), s.Padding(0, 5), s.Height(16),
					s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.FontFeatures("tnum"))
			})
		}
	})
	return b
}

// MetaRow is the quiet line under a filter bar: what the list shows on the left, its tools on the right.
func MetaRow(left, right func()) ui.Element {
	return ui.Row().Style(metaRow).Children(func() {
		ui.Row().Style(Line, s.Gap(6), Fill).Children(left)
		if right != nil {
			ui.Row().Style(Line, s.Gap(2), s.NoShrink(true)).Children(right)
		}
	})
}

// LinkButton is a small quiet button, for a meta line or a navigation foot.
func LinkButton[V ui.StringValue](icon string, label V, click func()) ui.Element {
	return ui.ButtonBase().Label(label).FocusRing(false).Style(linkButton).OnClick(click).Children(func() {
		if icon != "" {
			Icon(icon, 13)
		}
		ui.Text(label).Style(NoWrap)
	})
}

// FilterPills lays out the pills of the filters on, under the meta line; it hides while there are none.
func FilterPills(any func() bool, fn func()) ui.Element {
	return ui.Row().Style(s.Wrap(true), s.Gap(4), s.GapY(5), s.Padding(7, 10), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).
		Hidden(func() bool { return !any() }).Children(fn)
}

var pillStyle = s.Of(Line, s.Gap(4), s.Height(22), s.Padding(0, 4, 0, 8), s.Background(theme.Selected), s.Radius(999),
	s.FontSize(theme.TextSM))

// FilterPill is one filter on, with the button that takes it off.
func FilterPill(label string, remove func()) ui.Element {
	return ui.Row().Style(pillStyle).Children(func() {
		ui.Text(label).Style(NoWrap)
		ui.ButtonBase().Label("移除 "+label).FocusRing(false).Style(s.Width(16), s.Height(16), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.TextColor(theme.InkMuted), s.Hover(s.TextColor(theme.Ink))).OnClick(remove).Children(func() { Icon("X", 11) })
	})
}

// FilterPillButton makes the entire label, icon and close mark one target.
func FilterPillButton(label string, lead, remove func()) ui.Element {
	return ui.ButtonBase().Label("移除 "+label).Style(pillStyle, s.PaddingRight(7), s.MaxWidth(s.Percent(100)),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover))).OnClick(remove).Children(func() {
		if lead != nil {
			lead()
		}
		ui.Text(label).Style(OneLine, s.MinWidth(0))
		Icon("X", 11).Style(s.NoShrink(true), s.TextColor(theme.InkMuted))
	})
}

// BatchBar is the bar at the bottom of a list while rows are being chosen for a batch.
func BatchBar(summary func() string, actions func()) ui.Element {
	return ui.Row().Style(Line, s.Gap(6), s.NoShrink(true), s.Padding(8, 10, 8, 14), s.Background(theme.Rail), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line),
		s.Enter(s.Y(12), s.Opacity(0)), s.Exit(s.Y(12), s.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 140_000_000}})).Children(func() {
		ui.Text(summary).Style(s.FontSize(theme.TextMD), s.FontWeight(s.Medium), Fill, OneLine)
		actions()
	})
}

// Skeleton fills a list's room with n quiet placeholder rows while it loads.
func Skeleton(n int) ui.Element {
	return ui.Column().Style(Fill, s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
		for range n {
			ui.Column().Style(s.Padding(12, 12, 12, 14), s.Gap(8), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.LineMuted)).Children(func() {
				ui.Box().Style(s.Height(12), s.Width(s.Percent(78)), s.Background(theme.Elevated))
				ui.Box().Style(s.Height(10), s.Width(s.Percent(46)), s.Background(theme.Rail))
			})
		}
	})
}

// EmptyState fills its parent with a quiet icon, a title and the ways out (actions, nil for none).
func EmptyState(icon, title string, actions func()) ui.Element {
	return ui.Column().Style(Fill, s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(24)).Children(func() {
		Icon(icon, 26).Style(s.TextColor(theme.InkFaint))
		ui.Text(title).Style(s.FontSize(theme.TextMD), s.TextColor(theme.InkMuted), s.TextAlign(s.Center))
		if actions != nil {
			ui.Row().Style(Line, s.Gap(8)).Children(actions)
		}
	})
}

// ChipOption is one choice of a ChipBar.
type ChipOption struct {
	Key, Label string
	// Count is shown after the label ("" for none).
	Count func() string
	// Tone colors the count (nil for the quiet default).
	Tone func() s.Color
}

// ChipBar is a row of chips under a list's filter bar, choosing one of its options (as a category).
// It wraps when the list is narrow.
func ChipBar(chosen *ui.Signal[string], options func() []ChipOption) ui.Element {
	return ui.Row().Style(s.Wrap(true), s.Gap(4), s.GapY(5), s.Padding(7, 10), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.Line)).Children(func() {
		ui.For(options, func(o ChipOption) string { return o.Key + "\x00" + o.Label }, func(o ChipOption) {
			on := func() bool { return chosen.Get() == o.Key }
			ui.ButtonBase().Label(o.Label).FocusRing(false).Checked(on).Style(Line, s.Gap(4), s.Height(24), s.Padding(0, 8), s.Radius(999),
				s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft), s.BorderWidth(1), s.BorderColor(theme.Line), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)),
				s.When(on, s.Background(theme.Selected), s.BorderColor(theme.LineStrong), s.TextColor(theme.Ink), s.FontWeight(s.Semibold))).
				OnClick(func() { chosen.Set(o.Key) }).Children(func() {
				ui.Text(o.Label).Style(NoWrap)
				if o.Count != nil {
					ui.Text(o.Count).Style(s.FontSize(theme.TextXS), s.FontFeatures("tnum"), NoWrap, s.TextColor(func() s.Color {
						if o.Tone != nil {
							return o.Tone()
						}
						return theme.InkFaint
					}))
				}
			})
		})
	})
}

// ListFoot is the bottom of a two-pane page's list: a status line, then the usage guide and settings.
func ListFoot(status func(), help, settings *ui.Signal[bool]) ui.Element {
	return ui.Column().Style(s.NoShrink(true), s.Width(s.Fill), s.Gap(6), s.Padding(8, 12, 10, 12), s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(theme.Line), s.Background(theme.Rail)).Children(func() {
		if status != nil {
			ui.Row().Style(Line, s.Gap(8), s.Wrap(true)).Children(status)
		}
		NavTools(help, settings)
	})
}

// ListTabs switches what a list shows (as 待处理 / 后台整理): a row of tabs at the top of the list.
func ListTabs(chosen func() string, choose func(string), options func() []ChipOption) ui.Element {
	return ui.Row().Style(Line, s.Gap(4), s.Padding(8, 10), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line),
		s.Background(theme.Rail)).Children(func() {
		ui.For(options, func(o ChipOption) string { return o.Key + "\x00" + o.Label }, func(o ChipOption) {
			on := func() bool { return chosen() == o.Key }
			ui.ButtonBase().Label(o.Label).FocusRing(false).Checked(on).Style(Line, s.Gap(6), s.Height(30), s.Padding(0, 12),
				s.Radius(theme.RadiusMD), s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)),
				s.When(on, s.Background(theme.Selected), s.TextColor(theme.Ink), s.FontWeight(s.Semibold))).
				OnClick(func() { choose(o.Key) }).Children(func() {
				ui.Text(o.Label).Style(NoWrap)
				if o.Count != nil {
					ui.Text(o.Count).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), NoWrap, s.TextColor(func() s.Color {
						if o.Tone != nil {
							return o.Tone()
						}
						return theme.InkFaint
					}))
				}
			})
		})
	})
}
