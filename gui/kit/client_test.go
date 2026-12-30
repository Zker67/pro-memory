package kit_test

import (
	"bytes"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
)

func TestClientMarkTracksSystemTheme(t *testing.T) {
	tt := ui.NewTester(func() {
		// Use a fixed background so only the image can change the pixels.
		ui.Box().Style(s.Width(32), s.Height(32), s.Background(s.Hex("#888888"))).Children(func() {
			kit.ClientIcon("cursor_ide", 24)
		})
	}, 32, 32)
	defer tt.Close()
	tt.SetDark(false)
	light := bytes.Clone(tt.Image().Pix)
	tt.SetDark(true)
	if bytes.Equal(light, tt.Image().Pix) {
		t.Error("monochrome logo did not change on a live theme switch")
	}
	tt.SetDark(false)
	if !bytes.Equal(light, tt.Image().Pix) {
		t.Error("light logo did not return")
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
