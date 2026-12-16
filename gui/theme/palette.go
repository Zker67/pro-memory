// Package theme is the app's "paper and ink" look: a warm paper ground with ink text in light, a deep
// charcoal ground with chalk text in dark, hairline borders, and color only where it means something
// (warnings and destructive actions). Selection is shown with a ground and a heavier weight, never a
// bar at the edge.
package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Font is the interface font; Segoe UI Variable and Noto Sans SC ship real 400/500/600 weights.
const Font = "Segoe UI Variable Text, Noto Sans SC, Microsoft YaHei UI, PingFang SC, Segoe UI"

// Mono is the font of counts, paths, ids and Markdown sources.
const Mono = "Cascadia Code, JetBrains Mono, Consolas, monospace"

// Type sizes in DIPs.
const (
	TextXS   float32 = 11
	TextSM   float32 = 12
	TextMD   float32 = 13
	TextBase float32 = 14
	TextLG   float32 = 16
	TextXL   float32 = 20
)

// Radii in DIPs.
const (
	RadiusSM float32 = 4
	RadiusMD float32 = 6
	RadiusLG float32 = 8
	RadiusXL float32 = 12
)

func pair(light, dark string) s.Color { return s.LightDark(s.Hex(light), s.Hex(dark)) }

func ink(a float32) s.Color   { return s.RGBA(28, 25, 21, a) }
func chalk(a float32) s.Color { return s.RGBA(244, 240, 232, a) }

func shade(la, da float32) s.Color {
	l := ink(la)
	d := chalk(da)
	return s.LightDark(l, d)
}

// The colors, each a pair resolved by the appearance at paint time.
var (
	// Ground is the window's background (title bar, rail).
	Ground = pair("#f3f0e8", "#121110")
	// Paper is the raised work surface.
	Paper = pair("#fbfaf6", "#1a1917")
	// Sheet is a card or a field on the paper.
	Sheet = pair("#ffffff", "#21201d")
	// Ink is the text; InkSoft secondary text; InkFaint what is quieter still.
	Ink      = pair("#1f1c18", "#ece8df")
	InkSoft  = pair("#6a645a", "#a29d92")
	InkFaint = pair("#9a9488", "#6f6a61")
	// Line is a hairline; LineStrong where a hairline would be lost.
	Line       = shade(0.10, 0.09)
	LineStrong = shade(0.18, 0.17)
	// Hover, Pressed and Selected are grounds laid over the paper.
	Hover    = shade(0.05, 0.06)
	Pressed  = shade(0.09, 0.10)
	Selected = shade(0.075, 0.09)
	// Muted is a quiet area, as a code block or a toolbar well.
	Muted = shade(0.035, 0.045)
	// Primary is the ink of the main button, PrimaryText the text on it.
	Primary     = pair("#24201b", "#ece8df")
	PrimaryText = pair("#fbfaf6", "#191816")
	// Signal colors.
	Danger  = pair("#b4372c", "#e06c5f")
	Warning = pair("#a86a12", "#e0a84a")
	Success = pair("#3f7a46", "#7dbd84")
	Info    = pair("#3a5f8a", "#86a9d4")
	// Backdrop dims the window behind a dialog.
	Backdrop = s.LightDark(s.RGBA(24, 20, 14, 0.24), s.RGBA(0, 0, 0, 0.55))
	// Shadow is the color of drop shadows.
	Shadow = s.LightDark(s.RGBA(40, 30, 15, 0.16), s.RGBA(0, 0, 0, 0.7))
	// Ring is the keyboard focus ring.
	Ring = pair("#5b5449", "#bdb6a9")
)

// Names the workbench uses, laid over the colors above so that the three-pane layout keeps the look.
var (
	// Rail is the ground of a workbench's navigation column; Elevated and Accented are quiet grounds.
	Rail     = Ground
	Elevated = Hover
	Accented = Pressed
	// InkStrong, InkMuted: heading and secondary text.
	InkStrong = Ink
	InkMuted  = InkSoft
	// LineMuted separates rows; Rule underlines a chosen tab.
	LineMuted = Line
	Rule      = Ink
	// OnSelected and OnSelectedMuted are the text on a chosen row or item (the ground is Selected).
	OnSelected      = Ink
	OnSelectedMuted = InkSoft
)

// Tint is c at a part of its strength, for the ground of a chip in the color of its text.
func Tint(c s.Color, a float32) s.Color { return c.Alpha(a) }

func side(c s.Color, dark bool) s.Color {
	l, d, ok := c.Pair()
	if !ok {
		return c
	}
	if dark {
		return d
	}
	return l
}

func build(dark bool) *ui.Theme {
	var t ui.Theme
	if dark {
		t = *ui.DarkTheme()
	} else {
		t = *ui.LightTheme()
	}
	p := func(c s.Color) s.Color { return side(c, dark) }
	t.Background = p(Ground)
	t.Surface = p(Muted)
	t.SurfaceHover = p(Hover)
	t.SurfacePressed = p(Pressed)
	t.Border = p(Line)
	t.BorderStrong = p(LineStrong)
	t.Text = p(Ink)
	t.TextMuted = p(InkSoft)
	t.Accent = p(Primary)
	t.AccentHover = p(Primary).Alpha(0.86)
	t.AccentPressed = p(Primary).Alpha(0.76)
	t.AccentText = p(PrimaryText)
	t.InactiveAccent = p(Primary)
	t.Danger = p(Danger)
	t.Warning = p(Warning)
	t.Success = p(Success)
	t.Selection = p(Selected)
	t.Focus = p(Ring).Alpha(0.6)
	t.FocusRingWidth = 2
	t.Scrollbar = p(InkSoft).Alpha(0.35)
	t.ScrollbarWidth = 6
	t.Radius = RadiusMD
	t.FontSize = TextBase
	t.Font = Font
	t.TooltipDelay = 450 * time.Millisecond
	return &t
}

var (
	light = build(false)
	dark  = build(true)
)

// Light and Dark are the app's two themes.
func Light() *ui.Theme { return light }
func Dark() *ui.Theme  { return dark }

// Appearance modes.
const (
	ModeSystem = "system"
	ModeLight  = "light"
	ModeDark   = "dark"
)

// Apply gives the window the theme of mode: following the system, or locked light or dark.
func Apply(c *ui.Context, mode string) {
	switch mode {
	case ModeLight:
		c.SetTheme(light)
	case ModeDark:
		c.SetTheme(dark)
	default:
		c.SetThemes(light, dark)
	}
}
