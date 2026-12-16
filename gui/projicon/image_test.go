package projicon

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSourceShrinksBitmapsAndKeepsSVG(t *testing.T) {
	src, err := Source(pngOf(t, 512, 256, color.NRGBA{255, 0, 0, 255}))
	if err != nil {
		t.Fatal(err)
	}
	b, ok := src.(*ui.Bitmap)
	if !ok {
		t.Fatalf("a PNG becomes a bitmap, got %T", src)
	}
	if w, h := b.Size(); w != bitmapSize || h != bitmapSize/2 {
		t.Fatalf("shrunk to %dx%d, want %dx%d", w, h, bitmapSize, bitmapSize/2)
	}
	small, err := Source(pngOf(t, 16, 16, color.White))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := small.(*ui.Bitmap).Size(); w != 16 || h != 16 {
		t.Fatalf("a small icon keeps its size, got %dx%d", w, h)
	}
	svg, err := Source(svgData)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svg.(*ui.SVG); !ok {
		t.Fatalf("an SVG stays one, got %T", svg)
	}
	if _, err := Source([]byte("not a picture")); err == nil {
		t.Fatal("garbage is refused")
	}
}

func TestFindHubLooksInItsOwnFolderOnly(t *testing.T) {
	red := pngOf(t, 4, 4, color.NRGBA{255, 0, 0, 255})
	dir := project(t, map[string][]byte{
		"web/package.json": []byte("{}"),
		"web/icon.png":     red,
	})
	if _, rel := Find(dir, false); rel != "web/icon.png" {
		t.Fatalf("a project finds its app's icon, got %q", rel)
	}
	if _, rel := Find(dir, true); rel != "" {
		t.Fatalf("a hub's apps are its child projects, got %q", rel)
	}
	if _, rel := Find("", false); rel != "" {
		t.Fatal("no folder, no icon")
	}
}

// MyGo for Go declares its icon in mygo.json, and a folder with one is an app, as pro-memory keeps its in gui/.
func TestFindMyGoJSON(t *testing.T) {
	red := pngOf(t, 4, 4, color.NRGBA{255, 0, 0, 255})
	if _, rel := Find(project(t, map[string][]byte{
		"mygo.json":       []byte(`{"name":"x","icon":"art/app.png"}`),
		"art/app.png":     red,
		"public/logo.png": red,
	}), false); rel != "art/app.png" {
		t.Fatalf("the declared icon comes first, got %q", rel)
	}
	if _, rel := Find(project(t, map[string][]byte{
		"go.mod":                 []byte("module x"),
		"gui/mygo.json":          []byte(`{"name":"x"}`),
		"gui/resources/icon.png": red,
	}), false); rel != "gui/resources/icon.png" {
		t.Fatalf("a folder with mygo.json is an app, got %q", rel)
	}
	if _, rel := Find(project(t, map[string][]byte{
		"mygo.json": []byte(`{"icon":"../secret.png"}`),
	}), false); rel != "" {
		t.Fatalf("climbing out refused, got %q", rel)
	}
}
