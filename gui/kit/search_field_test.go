package kit

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/theme"
)

// Measure the visible glyphs, not just the input box. Ignore the border,
// sample the clear space after the text as background, and discard the
// faint edge of antialiasing. Coordinates are returned relative to center.
func inkY(t *testing.T, im *image.RGBA, r ui.Rect, left, right, scale float32) float64 {
	t.Helper()
	px := func(val float32) int { return int(math.Round(float64(val * scale))) }
	x0, x1 := px(r.X+left), px(r.X+right)
	y0, y1 := px(r.Y+2), px(r.Y+r.H-2)
	bg := im.RGBAAt(px(r.X+128), px(r.Y+r.H/2))
	top, bottom := y1, y0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := im.RGBAAt(x, y)
			if math.Abs(float64(c.G)-float64(bg.G)) > 42 {
				top = min(top, y)
				bottom = max(bottom, y)
			}
		}
	}
	if top > bottom {
		t.Fatalf("missing ink in %v x=%.1f..%.1f scale %.2f image %v", r, left, right, scale, im.Bounds())
	}
	return float64(top+bottom+1)/2/float64(scale) - float64(r.Y+r.H/2)
}

func TestSearchFieldAlignment(t *testing.T) {
	// Fractional display scales can round the two edges independently.
	const tolerance = 1.0 + 1e-4 // DIPs
	heights := []float32{29, 30, 32, 40}
	values := []string{"导出", "", "Codex", "查找项目"}
	for _, mode := range []string{theme.ModeLight, theme.ModeDark} {
		tt := ui.NewTester(func() {
			theme.Apply(ui.Current(), mode)
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Paper), s.Gap(6), s.Padding(8), s.Font(theme.Font)).Children(func() {
				for _, h := range heights {
					ui.Row().Style(Line, s.Gap(6)).Children(func() {
						for i, text := range values {
							field := SearchField(ui.NewSignal(text)).Placeholder("筛选客户端")
							field.Label(fmt.Sprintf("f%.0f.%d", h, i)).Style(s.Width(165), s.Height(h))
							if h == 29 || h == 40 {
								field.Style(s.FontSize(theme.TextMD))
							}
						}
					})
				}
			})
		}, 694, 166)
		defer tt.Close()
		for _, sc := range []float32{1, 1.25, 1.5, 2} {
			tt.SetScale(sc)
			tt.Advance(time.Second)
			im := tt.Image()
			if out := os.Getenv("PRO_MEMORY_ALIGN"); out != "" {
				f, err := os.Create(filepath.Join(out, fmt.Sprintf("aligned-%s-%.2f.png", mode, sc)))
				if err != nil {
					t.Fatal(err)
				}
				if err = png.Encode(f, im); err != nil {
					t.Fatal(err)
				}
				f.Close()
			}
			for _, h := range heights {
				for i, v := range values {
					r, ok := tt.Find(fmt.Sprintf("f%.0f.%d", h, i))
					if !ok {
						t.Fatal("missing field")
					}
					glass := inkY(t, im, r, 6, 24, sc)
					mid := inkY(t, im, r, 26, 115, sc)
					if math.Abs(mid-glass) > tolerance || math.Abs(mid) > tolerance {
						t.Errorf("scale %.2f h %.0f %q ink %.2f icon %.2f", sc, h, v, mid, glass)
					}
					if v != "" {
						clear := inkY(t, im, r, r.W-24, r.W-3, sc)
						if math.Abs(mid-clear) > tolerance {
							t.Errorf("scale %.2f h %.0f %q ink %.2f clear %.2f", sc, h, v, mid, clear)
						}
					}
				}
			}
		}
	}
}
