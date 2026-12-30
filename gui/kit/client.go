package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/icons"
	"github.com/Zker67/pro-memory/gui/theme"
)

// ClientImage follows the window's actual theme, including system changes.
func ClientImage(host string) func() ui.ImageSource {
	c := ui.Current()
	return func() ui.ImageSource { return icons.Client(host, c.Theme().Dark) }
}

func ClientIcon(host string, size float32) {
	image := ClientImage(host)
	ui.Dynamic(func() {
		if src := image(); src != nil {
			Picture(src, size)
			return
		}
		Icon("Bot", size).Style(Soft)
	})
}

func ClientMeta(host, name string) {
	ui.Row().Style(Line, s.Gap(5), s.NoShrink(true)).Children(func() {
		ClientIcon(host, 15)
		ui.Text(name).Style(s.FontSize(theme.TextSM), s.TextColor(theme.InkMuted), NoWrap)
	})
}
