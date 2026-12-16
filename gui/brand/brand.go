// Package brand holds the app's icon: icon.svg is its only source. The title bar shows it as Logo,
// and `go run ./brand/gen` draws resources/icon.png from it for the packaged app.
package brand

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// IconSVG is the icon's SVG document.
//
//go:embed icon.svg
var IconSVG []byte

// Logo is the icon, parsed once, in its own colors.
var Logo = ui.MustParseSVG(IconSVG)
