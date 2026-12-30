package kit

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

var (
	tabStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(7), s.Height(32), s.Padding(0, 12), s.NoShrink(true), s.Radius(theme.RadiusMD),
		s.FontSize(theme.TextBase), s.TextColor(theme.InkSoft), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)), s.Pressed(s.Background(theme.Pressed)))
	tabOn = s.Of(s.Background(theme.Selected), s.TextColor(theme.Ink), s.FontWeight(s.Semibold), s.Hover(s.Background(theme.Selected)))
)

// TitleTab is one destination in the draggable window header.
func TitleTab(name, icon, key string, dense s.Attr, on func() bool, click func(), count func() int) {
	tip := name
	if key != "" {
		tip += "（" + key + "）"
	}
	ui.ButtonBase().Label(name).FocusRing(false).Style(tabStyle, dense, s.When(on, tabOn)).Checked(on).
		Tooltip(tip).OnClick(click).Children(func() {
		Icon(icon, 16)
		ui.Text(name).Style(NoWrap)
		if count != nil {
			ui.Show(func() bool { return count() > 0 }, func() {
				ui.Text(func() string { return fmt.Sprint(count()) }).Style(s.FontSize(theme.TextMD), s.FontWeight(s.Medium),
					s.TextColor(theme.Danger), s.FontFeatures("tnum"), NoWrap)
			})
		}
	})
}
