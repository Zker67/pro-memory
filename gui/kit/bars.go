package kit

// The fixed parts of a workbench's detail column: its header, the save bar of an edit, and the
// decision bar of a review (Kioku's MemoryEditor SaveBar and DreamSuggestionCard; see NOTICE).

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

var (
	paneHead = s.Of(s.Gap(6), s.Padding(16, 24, 14, 24), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line))
	editHead = s.Of(Line, s.Gap(8), s.Padding(6, 24), s.NoShrink(true), s.Background(theme.Rail), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line),
		s.FontSize(theme.TextSM), s.TextColor(theme.InkMuted))
	footBar = s.Of(Line, s.Gap(8), s.Padding(10, 24), s.NoShrink(true), s.Background(theme.Rail), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line))
	// PaneBody is the scrolling body of a detail column.
	PaneBody = s.Of(Fill, s.Width(s.Fill), s.Padding(18, 24, 32, 24), s.Gap(16))
	// HeadTitle is the title in a detail's header.
	HeadTitle = s.Of(s.FontSize(17), s.FontWeight(s.Medium), s.TextColor(theme.InkStrong), s.LineHeight(1.5))
)

// PaneHead is a detail's header: the title row (title, then actions that fold under it when there is
// no room), and the lines under it.
func PaneHead(title func(), actions func(), lines func()) ui.Element {
	return ui.Column().Style(paneHead).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Gap(12), s.GapY(8), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(200), s.MinWidth(0), s.Gap(6)).Children(title)
			if actions != nil {
				ui.Row().Style(Line, s.Gap(6), s.NoShrink(true)).Children(actions)
			}
		})
		if lines != nil {
			lines()
		}
	})
}

// EditHead is the slim header of a detail being edited.
func EditHead(text func() string, actions func()) ui.Element {
	return ui.Row().Style(editHead).Children(func() {
		Icon("PenLine", 13)
		ui.Text(text).Style(Fill, OneLine)
		if actions != nil {
			actions()
		}
	})
}

// SaveBar is the bar at the bottom of an edit: what is unsaved, then discarding and saving. extra
// (nil for none) goes between them.
func SaveBar(status func() string, dirty func() bool, discard, save func(), extra func()) ui.Element {
	return ui.Row().Style(footBar).Children(func() {
		ui.Row().Style(Line, s.Gap(6), Fill).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Background(func() s.Color {
				if dirty() {
					return theme.Warning
				}
				return theme.LineStrong
			}))
			ui.Text(status).Style(s.FontSize(theme.TextMD), s.TextColor(theme.InkSoft), OneLine)
		})
		if extra != nil {
			extra()
		}
		Button("放弃", discard, ButtonOptions{Variant: Ghost}).Disabled(func() bool { return !dirty() })
		Button("保存", save, ButtonOptions{Variant: Primary, Icon: "Save", Tip: "保存（Ctrl+S）"}).Disabled(func() bool { return !dirty() })
	})
}

// DecisionBar is the bar at the bottom of a review: the actions, then where the item is in its list.
func DecisionBar(actions func(), position func() string) ui.Element {
	return ui.Row().Style(footBar).Children(func() {
		ui.Row().Style(Line, s.Gap(6), Fill, s.Wrap(true), s.GapY(6)).Children(actions)
		if position != nil {
			ui.Text(position).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), s.TextColor(theme.InkMuted), NoWrap)
		}
	})
}

// KeyButton is a button with the key that runs it after its label, as 「应用 A」; its name is the label.
func KeyButton(label, key string, click func(), options ...ButtonOptions) ui.Element {
	o := first(options)
	b := ui.ButtonBase().FocusRing(false).Style(buttonBase, buttonLooks[o.Variant]).Label(label).Tooltip(label + "（" + key + "）")
	if click != nil {
		b.OnClick(click)
	}
	return b.Children(func() {
		if o.Icon != "" {
			Icon(o.Icon, 15)
		}
		ui.Text(label).Style(NoWrap)
		ui.Text(key).Style(s.Font(theme.Mono), s.FontSize(theme.TextXS), s.Opacity(0.6), NoWrap)
	})
}

// SectionHead is the title of a part of a detail, with an optional count and tools at its end.
func SectionHead(title string, count func() string, tools func()) ui.Element {
	return ui.Row().Style(Line, s.Gap(6)).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.TextMD), s.FontWeight(s.Semibold), s.TextColor(theme.Ink), NoWrap)
		if count != nil {
			ui.Text(count).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), s.TextColor(theme.InkFaint), NoWrap)
		}
		ui.Box().Style(s.Grow(1))
		if tools != nil {
			tools()
		}
	})
}
