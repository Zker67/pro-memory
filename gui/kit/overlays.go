package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

// PopoverPanel is the look of a popover's panel.
var PopoverPanel = s.Of(s.Background(theme.Paper), s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusLG),
	s.Overflow(s.Clip), s.Shadow(s.BoxShadow{Y: 12, Blur: 36, Spread: -10, Color: theme.Shadow}))

var (
	raised = s.Of(s.Background(theme.Paper), s.TextColor(theme.Ink), s.BorderWidth(1), s.BorderColor(theme.Line),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 36, Spread: -10, Color: theme.Shadow}))
	dialogPanel = s.Of(raised, s.Radius(theme.RadiusXL), s.Padding(0), s.Gap(0), s.MaxWidth(10000),
		s.Enter(s.Opacity(0), s.Scale(0.98)), s.Exit(s.Opacity(0), s.Scale(0.98)),
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 140 * time.Millisecond}}))
	dialogHead = s.Of(s.Gap(4), s.Padding(18, 20, 12, 20), s.NoShrink(true))
	dialogBody = s.Of(s.MinHeight(0), s.MinWidth(0), s.Padding(4, 20, 16, 20), s.Gap(12))
	dialogFoot = s.Of(Line, s.Justify(s.End), s.Padding(12, 20), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Line))
	toastStyle = s.Of(raised, s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Padding(10, 12), s.Radius(theme.RadiusLG),
		s.FontSize(theme.TextMD), s.Width(s.Fill),
		s.Enter(s.Y(-8), s.Opacity(0)), s.Exit(s.Y(-8), s.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 160 * time.Millisecond}}))
)

// Install sets the window's toasts at the top center. Call once in the root view.
func Install(c *ui.Context) {
	size := c.Size()
	ui.ToastViewportBase(func(v ui.Element) {
		v.Style(s.Position(s.Absolute), s.Top(52), s.Gap(8),
			s.Left(func() s.Length { return s.Px(max(16, (size.Get().Width-400)/2)) }),
			s.Width(func() s.Length { return s.Px(min(400, max(0, size.Get().Width-32))) }))
	}, toast)
}

func toast(t ui.ToastParts) {
	t.Root.Style(toastStyle)
	switch t.Type {
	case "loading":
		Spinner(15)
	case "success":
		Icon("CircleCheck", 16).Style(s.TextColor(theme.Success))
	case "warning":
		Icon("TriangleAlert", 16).Style(s.TextColor(theme.Warning))
	case "error":
		t.Root.Style(s.BorderColor(theme.Danger.Alpha(0.4)))
		Icon("OctagonX", 16).Style(s.TextColor(theme.Danger))
	default:
		Icon("Info", 16).Style(s.TextColor(theme.InkSoft))
	}
	ui.Column().Style(Fill, s.Gap(2)).Children(func() {
		ui.Text(t.Title).Style(s.FontWeight(s.Medium))
		if t.Description != "" {
			ui.Text(t.Description).Style(Small, s.MaxLines(4))
		}
	})
	if t.Action != "" {
		t.ActionButton().Style(buttonBase, buttonLooks[Secondary], small).Children(func() { ui.Text(t.Action).Style(NoWrap) })
	}
	t.CloseButton().Label("关闭").Style(buttonBase, buttonLooks[Ghost], s.Width(24), s.Height(24), s.Padding(0), s.Justify(s.Center)).Children(func() {
		Icon("X", 13)
	})
}

// Done shows a success toast.
func Done(c *ui.Context, title string, detail ...string) {
	c.AddToast(ui.Toast{Title: title, Description: join(detail), Type: "success"})
}

// Fail shows an error toast that stays a little longer.
func Fail(c *ui.Context, title string, err error) {
	d := ""
	if err != nil {
		d = err.Error()
	}
	c.AddToast(ui.Toast{Title: title, Description: d, Type: "error", Timeout: 7 * time.Second})
}

// Note shows a neutral toast.
func Note(c *ui.Context, title string, detail ...string) {
	c.AddToast(ui.Toast{Title: title, Description: join(detail)})
}

func join(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

// DialogOptions gives a dialog its title, width, body and footer. The body scrolls; the footer stays.
type DialogOptions struct {
	Title, Description string
	Width, Height      float32
	Body, Footer       func()
	// Dismissable lets an outside press close the dialog (Escape always does).
	Dismissable bool
}

// Dialog shows a panel over the dimmed window while open is true.
func Dialog(open *ui.Signal[bool], o DialogOptions) {
	size := ui.Current().Size()
	ui.DialogBase(open, func(back, panel ui.Element) {
		back.Style(s.Background(theme.Backdrop))
		if !o.Dismissable {
			back.OnClick(func() {})
		}
		w := o.Width
		if w <= 0 {
			w = 420
		}
		panel.Label(o.Title).Style(dialogPanel, s.Width(w),
			s.MaxWidth(func() s.Length { return s.Px(max(0, size.Get().Width-48)) }),
			s.MaxHeight(func() s.Length { return s.Px(max(0, size.Get().Height-48)) }))
		if o.Height > 0 {
			panel.Style(s.Height(func() s.Length { return s.Px(min(o.Height, max(0, size.Get().Height-48))) }))
		}
		ui.Column().Style(dialogHead).Children(func() {
			ui.Text(o.Title).Style(Title, s.PaddingRight(28))
			if o.Description != "" {
				ui.Text(o.Description).Style(Small)
			}
		})
		if o.Body != nil {
			// A zero flex basis collapses an auto-sized form to just its
			// padding. Let it measure its contents up to the panel limit.
			var body ui.Element
			if o.Height <= 0 {
				body = ui.ScrollView().Style(dialogBody)
			} else {
				body = ui.Column().Style(dialogBody, Fill)
			}
			body.Children(o.Body)
		}
		if o.Footer != nil {
			ui.Row().Style(dialogFoot).Children(o.Footer)
		}
		IconButton("X", "关闭", func() { open.Set(false) }, ButtonOptions{Variant: Ghost, Small: true}).
			Style(s.Position(s.Absolute), s.Top(12), s.Right(12), Soft)
	})
}

// ConfirmOptions describes a decision. OnConfirm runs after the dialog closes.
type ConfirmOptions struct {
	Title, Text  string
	ConfirmLabel string // a verb and its object, as 「删除这条记忆」
	Destructive  bool
	Body         func()
	OnConfirm    func()
}

// Confirm asks before acting; an outside press does not dismiss it.
func Confirm(open *ui.Signal[bool], o ConfirmOptions) {
	variant := Primary
	if o.Destructive {
		variant = Danger
	}
	Dialog(open, DialogOptions{Title: o.Title, Description: o.Text, Width: 420, Body: o.Body, Footer: func() {
		cancel := Button("取消", func() { open.Set(false) })
		ok := Button(o.ConfirmLabel, func() {
			open.Set(false)
			if o.OnConfirm != nil {
				o.OnConfirm()
			}
		}, ButtonOptions{Variant: variant})
		if o.Destructive {
			cancel.Focus()
		} else {
			ok.Focus()
		}
	}})
}

// Async runs work on a goroutine, then done with its result on the window's main thread. c is taken
// in a view or a handler, never in the goroutine.
func Async[T any](c *ui.Context, work func() (T, error), done func(T, error)) {
	go func() {
		v, err := work()
		c.Post(func() { done(v, err) })
	}()
}

// Sheet is a large dialog that lays itself out (settings, the usage guide): body fills a panel of up to
// maxW×maxH, kept 24 away from the window's edges, laid out in a row. Escape closes it; SheetHead draws
// its close button.
func Sheet(open *ui.Signal[bool], label string, maxW, maxH float32, body func()) {
	size := ui.Current().Size()
	ui.DialogBase(open, func(back, panel ui.Element) {
		back.Style(s.Background(theme.Backdrop))
		back.OnClick(func() {})
		panel.Label(label).Style(dialogPanel, s.Direction(s.Horizontal), s.Align(s.Stretch), s.Overflow(s.Clip),
			s.Width(func() s.Length { return s.Px(min(maxW, max(0, size.Get().Width-48))) }),
			s.Height(func() s.Length { return s.Px(min(maxH, max(0, size.Get().Height-48))) }))
		body()
	})
}

// SheetHead is the title row over a Sheet's content, with the button that closes it.
func SheetHead(title func() string, open *ui.Signal[bool]) {
	ui.Row().Style(Line, s.NoShrink(true), s.Padding(14, 14, 6, 28)).Children(func() {
		ui.Text(title).Style(Title, Fill, OneLine)
		IconButton("X", "关闭", func() { open.Set(false) }, ButtonOptions{Variant: Ghost, Small: true}).Style(Soft)
	})
}
