package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Zker67/pro-memory/gui/theme"
)

// CodeFont is the font of the editors and diffs.
var CodeFont = editor.Font{Family: theme.Mono, Size: 13}

// NewDiff compares old with new side by side; filename picks the highlighting ("notes.md",
// "settings.json"). With editable the new side can be edited in place.
func NewDiff(filename, old, new string, editable bool) *editor.DiffState {
	lang := editor.LanguageFor(filename)
	o, n := editor.NewBuffer(old), editor.NewBuffer(new)
	o.SetLanguage(lang)
	n.SetLanguage(lang)
	return &editor.DiffState{Old: o, New: n, Editable: editable, Wrap: true, Font: CodeFont, ContextLines: 4}
}

// DiffView shows d in a framed box that fills its parent.
func DiffView(d *editor.DiffState) ui.Element {
	return ui.Column().Style(Fill, s.BorderWidth(1), s.BorderColor(theme.Line), s.Radius(theme.RadiusMD), s.Overflow(s.Clip), s.Background(theme.Sheet)).Children(func() {
		editor.DiffView(d).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	})
}

// DiffStats describes how many lines a diff adds and removes.
func DiffStats(d *editor.DiffState) string {
	added, deleted := d.Stats()
	if added == 0 && deleted == 0 {
		return "没有差异"
	}
	return "+" + itoa0(added) + "  −" + itoa0(deleted)
}

func itoa0(n int) string {
	if n == 0 {
		return "0"
	}
	return itoa(n)
}
