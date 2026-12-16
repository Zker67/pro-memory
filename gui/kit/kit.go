// Package kit is the app's small set of controls in the paper-and-ink look: buttons, chips, cards,
// dialogs, confirmations, toasts at the top center, empty states, and a helper that runs slow work
// off the main thread.
package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/icons"
	"github.com/Zker67/pro-memory/gui/theme"
)

// Text styles.
var (
	Title    = s.Of(s.FontSize(theme.TextLG), s.FontWeight(s.Semibold), s.TextColor(theme.Ink), s.LineHeight(1.3))
	PageHead = s.Of(s.FontSize(theme.TextXL), s.FontWeight(s.Semibold), s.TextColor(theme.Ink), s.LineHeight(1.2))
	Heading  = s.Of(s.FontSize(theme.TextBase), s.FontWeight(s.Semibold), s.TextColor(theme.Ink))
	Body     = s.Of(s.FontSize(theme.TextBase), s.TextColor(theme.Ink), s.LineHeight(1.5))
	Small    = s.Of(s.FontSize(theme.TextSM), s.TextColor(theme.InkSoft), s.LineHeight(1.45))
	Faint    = s.Of(s.FontSize(theme.TextSM), s.TextColor(theme.InkFaint))
	Label    = s.Of(s.FontSize(theme.TextSM), s.FontWeight(s.Medium), s.TextColor(theme.InkSoft))
	Meta     = s.Of(s.Font(theme.Mono), s.FontSize(theme.TextXS), s.TextColor(theme.InkSoft), s.FontFeatures("tnum"))
	Mono     = s.Of(s.Font(theme.Mono), s.FontSize(theme.TextSM))
	Soft     = s.TextColor(theme.InkSoft)
	OneLine  = s.Of(s.SingleLine(true), s.MinWidth(0))
	NoWrap   = s.NoWrap(true)
)

// Layout helpers.
var (
	Fill    = s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(0))
	Line    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8))
	Stack   = s.Of(s.Gap(8))
	Spread  = s.Of(Line, s.Justify(s.SpaceBetween))
	Card    = s.Of(s.Background(theme.Sheet), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusLG), s.Padding(14), s.Gap(10))
	Well    = s.Of(s.Background(theme.Muted), s.Radius(theme.RadiusMD), s.Padding(10, 12))
	Divider = s.Of(s.Height(1), s.Background(theme.Line), s.NoShrink(true))
)

var focusRing = s.FocusVisible(s.Shadow(s.BoxShadow{Spread: 3, Color: theme.Ring.Alpha(0.35)}))

// Variant is a button's emphasis.
type Variant int

const (
	Secondary Variant = iota // a hairline button, the default
	Primary                  // ink, for the main action of a view
	Ghost                    // a ground on hover only
	Danger                   // a destructive action
)

var (
	buttonBase = s.Of(s.FontSize(theme.TextMD), s.FontWeight(s.Medium), s.TextColor(theme.Ink), s.Height(30),
		s.Gap(6), s.Padding(0, 12), s.Radius(theme.RadiusMD), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorNotAllowed)), focusRing)
	buttonLooks = map[Variant]s.Attr{
		Secondary: s.Of(s.Background(theme.Sheet), s.BorderWidth(1), s.BorderColor(theme.LineStrong), s.Hover(s.Background(theme.Hover)), s.Pressed(s.Background(theme.Pressed))),
		Primary:   s.Of(s.Background(theme.Primary), s.TextColor(theme.PrimaryText), s.Hover(s.Background(theme.Primary.Alpha(0.86))), s.Pressed(s.Background(theme.Primary.Alpha(0.76)))),
		Ghost:     s.Of(s.Hover(s.Background(theme.Hover)), s.Pressed(s.Background(theme.Pressed))),
		Danger:    s.Of(s.Background(theme.Tint(theme.Danger, 0.1)), s.TextColor(theme.Danger), s.Hover(s.Background(theme.Tint(theme.Danger, 0.18))), s.Pressed(s.Background(theme.Tint(theme.Danger, 0.24)))),
	}
	small = s.Of(s.Height(26), s.Padding(0, 9), s.FontSize(theme.TextSM), s.Gap(5))
)

// ButtonOptions sets a button's variant, a leading icon, smallness and a tooltip.
type ButtonOptions struct {
	Variant Variant
	Icon    string
	Small   bool
	Tip     string
}

func first(o []ButtonOptions) ButtonOptions {
	if len(o) > 0 {
		return o[0]
	}
	return ButtonOptions{}
}

// Icon shows a Lucide icon n DIPs wide.
func Icon(name string, n float32) ui.Element {
	return ui.Icon(icons.Get(name)).Style(s.Width(n), s.Height(n), s.NoShrink(true))
}

// Button makes a text button. label may be a string, signal or func giving one.
func Button[V ui.StringValue](label V, click func(), options ...ButtonOptions) ui.Element {
	o := first(options)
	b := ui.ButtonBase().FocusRing(false).Style(buttonBase, buttonLooks[o.Variant]).Label(label)
	if o.Small {
		b.Style(small)
	}
	if click != nil {
		b.OnClick(click)
	}
	b.Children(func() {
		if o.Icon != "" {
			n := float32(15)
			if o.Small {
				n = 13
			}
			Icon(o.Icon, n)
		}
		ui.Text(label).Style(NoWrap)
	})
	if o.Tip != "" {
		b.Tooltip(o.Tip)
	}
	return b
}

// IconButton makes a square ghost button showing an icon, named by label (also its tooltip).
func IconButton(name, label string, click func(), options ...ButtonOptions) ui.Element {
	o := first(options)
	if len(options) == 0 {
		o.Variant = Ghost
	}
	n, icon := float32(30), float32(16)
	if o.Small {
		n, icon = 26, 14
	}
	b := ui.ButtonBase().FocusRing(false).Style(buttonBase, buttonLooks[o.Variant], s.Width(n), s.Height(n), s.Padding(0), s.Justify(s.Center)).Label(label)
	if click != nil {
		b.OnClick(click)
	}
	b.Children(func() { Icon(name, icon) })
	tip := label
	if o.Tip != "" {
		tip = o.Tip
	}
	return b.Tooltip(tip)
}

// Chip is a short label in a pill tinted with c (theme.InkSoft for a neutral one).
func Chip[V ui.StringValue](text V, c s.Color) ui.Element {
	return ui.Row().Style(s.Height(20), s.Padding(0, 7), s.Radius(999), s.Background(c.Alpha(0.12)), s.NoShrink(true)).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.TextXS), s.FontWeight(s.Medium), s.TextColor(c), NoWrap)
	})
}

// Kbd shows a key chord in a key cap.
func Kbd(keys string) ui.Element {
	return ui.Row().Style(s.Height(20), s.Padding(0, 6), s.Radius(theme.RadiusSM), s.Background(theme.Muted),
		s.BorderWidth(1), s.BorderColor(theme.Line), s.NoShrink(true)).Children(func() {
		ui.Text(keys).Style(Meta, NoWrap)
	})
}

// Spinner is the turning mark of work of unknown length.
func Spinner(n float32) ui.Element {
	return ui.Spinner().Style(s.Width(n), s.Height(n), s.TextColor(theme.InkSoft), s.NoShrink(true))
}

// Empty fills its parent with a quiet icon, a title and an optional detail.
func Empty(icon, title, detail string) ui.Element {
	return ui.Column().Style(Fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
		Icon(icon, 28).Style(s.TextColor(theme.InkFaint))
		ui.Text(title).Style(Heading, s.TextColor(theme.InkSoft), s.TextAlign(s.Center))
		if detail != "" {
			ui.Text(detail).Style(Small, s.TextAlign(s.Center), s.MaxWidth(360))
		}
	})
}

// Loading fills its parent with a spinner.
func Loading() ui.Element {
	return ui.Column().Style(Fill, s.Align(s.Center), s.Justify(s.Center)).Children(func() { Spinner(20) })
}

// Section is a titled group on a page.
func Section(title string, fn func()) ui.Element {
	return ui.Column().Style(s.Gap(10)).Children(func() {
		ui.Text(title).Style(Label, s.LetterSpacing(0.2))
		fn()
	})
}

// Stat is a large number over a small caption.
func Stat[V ui.StringValue](value V, caption string, tone s.Color) ui.Element {
	return ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
		ui.Text(value).Style(s.FontSize(22), s.FontWeight(s.Semibold), s.TextColor(tone), s.FontFeatures("tnum"), NoWrap)
		ui.Text(caption).Style(Small, NoWrap)
	})
}

// Ago writes how long ago t was, in Chinese.
func Ago(t time.Time) string {
	if t.IsZero() {
		return "从未"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return itoa(int(d.Minutes())) + " 分钟前"
	case d < 24*time.Hour:
		return itoa(int(d.Hours())) + " 小时前"
	case d < 30*24*time.Hour:
		return itoa(int(d.Hours()/24)) + " 天前"
	}
	return t.Format("2006-01-02")
}

// Date writes a unix time as a short local date and time.
func Date(unix int64) string {
	if unix <= 0 {
		return ""
	}
	t := time.Unix(unix, 0)
	if t.Year() == time.Now().Year() {
		return t.Format("01-02 15:04")
	}
	return t.Format("2006-01-02")
}

func itoa(n int) string {
	if n <= 0 {
		return "1"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
