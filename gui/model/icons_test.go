package model_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/uitest"
)

// Each project with its own icon gets it; a project without one, or whose folder is gone, has none.
func TestWatchIconsFindsProjectIcons(t *testing.T) {
	f := uitest.New(t)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10" fill="#F54EA2"/></svg>`)
	if err := os.MkdirAll(filepath.Join(f.Alpha.Root, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Alpha.Root, "public", "favicon.svg"), svg, 0o644); err != nil {
		t.Fatal(err)
	}
	f.Model.Reload()
	tt := ui.NewTester(func() {
		f.Model.WatchIcons(ui.Current())
		ui.Text("x")
	}, 400, 300)
	for i := 0; i < 100 && f.Model.Icons.Peek()[f.Alpha.Key] == nil; i++ {
		time.Sleep(10 * time.Millisecond)
		uitest.Settle(tt)
	}
	icons := f.Model.Icons.Peek()
	if _, ok := icons[f.Alpha.Key].(*ui.SVG); !ok {
		t.Fatalf("alpha's favicon.svg is its icon: %#v", icons)
	}
	if icons[f.Beta.Key] != nil {
		t.Fatal("beta has no icon")
	}
}
