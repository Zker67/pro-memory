package projicon

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	_ "image/gif" // decoders of the pictures image.Decode reads
	_ "image/jpeg"
	_ "image/png"
	"net/http"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"
)

// bitmapSize is the most pixels a bitmap icon keeps on each side: the window shows it at 28 at most, on
// screens of up to twice the density.
const bitmapSize = 64

// Find returns the project's own icon in folder and where it is, relative to the folder; nil when there
// is none. A hub looks in its own folder only: the apps inside it are its child projects.
func Find(folder string, hub bool) ([]byte, string) {
	if folder == "" {
		return nil, ""
	}
	if hub {
		return findIconIn(folder)
	}
	return findProjectIcon(folder)
}

// Source turns an icon Find returned into what ui.Image shows: an SVG as it is, a bitmap shrunk to
// bitmapSize. It is safe off the main thread.
func Source(data []byte) (ui.ImageSource, error) {
	if http.DetectContentType(data) != "image/webp" && isSVG(data) {
		return ui.ParseSVG(data)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	small := shrink(src)
	if small == nil {
		return nil, errors.New("empty picture")
	}
	return ui.NewBitmap(small), nil
}

// shrink returns src at most bitmapSize pixels a side, each pixel the average of those it covers (as
// Vibe Atlas's shrinkIcon); nil for an empty picture.
func shrink(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil
	}
	dw, dh := w, h
	if w > bitmapSize || h > bitmapSize {
		if w >= h {
			dw, dh = bitmapSize, max(1, h*bitmapSize/w)
		} else {
			dw, dh = max(1, w*bitmapSize/h), bitmapSize
		}
	}
	// Premultiplied, so transparent pixels do not darken the edges.
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	if dw == w && dh == h {
		return rgba
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		y0, y1 := y*h/dh, max((y+1)*h/dh, y*h/dh+1)
		for x := range dw {
			x0, x1 := x*w/dw, max((x+1)*w/dw, x*w/dw+1)
			var r, g, bl, a, n uint32
			for sy := y0; sy < y1; sy++ {
				i := rgba.PixOffset(x0, sy)
				for sx := x0; sx < x1; sx++ {
					r += uint32(rgba.Pix[i])
					g += uint32(rgba.Pix[i+1])
					bl += uint32(rgba.Pix[i+2])
					a += uint32(rgba.Pix[i+3])
					i += 4
					n++
				}
			}
			j := out.PixOffset(x, y)
			out.Pix[j], out.Pix[j+1], out.Pix[j+2], out.Pix[j+3] = uint8(r/n), uint8(g/n), uint8(bl/n), uint8(a/n)
		}
	}
	return out
}
