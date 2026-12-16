package kit

// Tags and chips: tinted pills, color only where it means something.

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

// Tag is a state label in a pill tinted with c; theme.InkSoft makes a neutral one.
func Tag[V ui.StringValue](text V, c s.Color) ui.Element {
	return ui.Row().Style(Line, s.Gap(4), s.Height(20), s.Padding(0, 7), s.Radius(999), s.NoShrink(true), s.Background(c.Alpha(0.12))).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.TextXS), s.FontWeight(s.Medium), s.TextColor(c), NoWrap)
	})
}

// TopicTag is a tag of a memory: no border, a raised ground, a leading #.
func TopicTag(text string, chosen func() bool) ui.Element {
	if chosen == nil {
		chosen = func() bool { return false }
	}
	return ui.Row().Style(Line, s.Height(20), s.Padding(0, 6), s.Radius(theme.RadiusSM), s.MaxWidth(120), s.NoShrink(true), s.Background(func() s.Color {
		if chosen() {
			return theme.OnSelected.Alpha(0.14)
		}
		return theme.Elevated
	})).Children(func() {
		ui.Text("#"+text).Style(s.FontSize(theme.TextSM), OneLine, OnRow(chosen, theme.InkSoft, theme.OnSelected))
	})
}

// InlineChip is a chip in a detail's header that opens something (a popover, a menu): an icon, its
// text and a caret. Read-only, it has a dashed border and no caret.
func InlineChip[V ui.StringValue](icon string, text V, readOnly bool) ui.Element {
	b := ui.ButtonBase().Label(text).FocusRing(false).Style(Line, s.Gap(5), s.Height(24), s.Padding(0, 8), s.Radius(theme.RadiusMD), s.NoShrink(true),
		s.Background(theme.Sheet), s.BorderWidth(1), s.BorderColor(theme.Line), s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft))
	if readOnly {
		b.Style(s.BorderStyle(s.Dashed), s.Cursor(s.CursorDefault))
	} else {
		b.Style(s.Cursor(s.CursorPointer), s.Hover(s.BorderColor(theme.LineStrong), s.TextColor(theme.Ink)))
	}
	b.Children(func() {
		if icon != "" {
			Icon(icon, 13)
		}
		ui.Text(text).Style(NoWrap)
		if !readOnly {
			Icon("ChevronDown", 12).Style(s.TextColor(theme.InkFaint))
		}
	})
	return b
}

// MetaItem is an icon and a short text in a detail's quiet meta line.
func MetaItem[V ui.StringValue](icon string, text V) ui.Element {
	return ui.Row().Style(Line, s.Gap(4), s.NoShrink(true)).Children(func() {
		Icon(icon, 13).Style(s.TextColor(theme.InkFaint))
		ui.Text(text).Style(s.FontSize(theme.TextSM), s.TextColor(theme.InkMuted), NoWrap)
	})
}

// CopyID shows a short id in the mono font with a button that copies it; the icon turns into a check
// for a moment after.
func CopyID[V ui.StringValue](label string, id V, full func() string) ui.Element {
	c := ui.Current()
	done := ui.NewSignal(false)
	return ui.ButtonBase().Label("复制 "+label).FocusRing(false).Style(Line, s.Gap(4), s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.TextColor(theme.InkMuted), s.Hover(s.TextColor(theme.Ink))).OnClick(func() {
		c.WriteClipboard(full())
		done.Set(true)
		c.After(1200_000_000, func() { done.Set(false) })
	}).Children(func() {
		ui.Text(label+"：").Style(s.FontSize(theme.TextSM), NoWrap)
		ui.Text(id).Style(s.Font(theme.Mono), s.FontSize(theme.TextSM), NoWrap)
		ui.Dynamic(func() {
			if done.Get() {
				Icon("Check", 12).Style(s.TextColor(theme.Success))
			} else {
				Icon("Copy", 12)
			}
		})
	}).Tooltip("复制")
}

// Notice is a strip across a detail that tells of a state with its ways out.
func Notice(icon string, tone s.Color, text func() string, actions func()) ui.Element {
	return ui.Row().Style(Line, s.Gap(8), s.Padding(8, 10, 8, 12), s.NoShrink(true), s.Background(tone.Alpha(0.08)),
		s.Radius(theme.RadiusMD)).Children(func() {
		Icon(icon, 14).Style(s.TextColor(tone))
		ui.Text(text).Style(s.FontSize(theme.TextMD), Fill)
		if actions != nil {
			ui.Row().Style(Line, s.Gap(6), s.NoShrink(true)).Children(actions)
		}
	})
}
