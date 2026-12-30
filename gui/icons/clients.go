package icons

import (
	"embed"
	"image/png"
	"strings"
	"sync"

	"github.com/Zker67/pro-memory/pkg/app"
	"github.com/egoist/mygo/ui"
)

// Bundled marks keep the sidebar independent of installed apps and the
// network. The same bitmap is shared by all rows and all windows.
//
//go:embed clients
var clientFiles embed.FS

var clientMarks = sync.OnceValue(func() map[string]func() ui.ImageSource {
	marks := make(map[string]func() ui.ImageSource)
	entries, _ := clientFiles.ReadDir("clients")
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".png")
		if !ok {
			continue
		}
		marks[name] = sync.OnceValue(func() ui.ImageSource {
			f, err := clientFiles.Open("clients/" + entry.Name())
			if err != nil {
				return nil
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				return nil
			}
			return ui.NewBitmap(img)
		})
	}
	return marks
})

// Client returns the mark for a source ID. Two storage locations can belong
// to one product. No host name is interpreted as a path.
func Client(host string, dark bool) ui.ImageSource {
	host = app.SourceBase(host)
	switch host {
	case "cursor_ide":
		host = "cursor"
	case "kilocode":
		host = "kilo"
	case "qwen_legacy":
		host = "qwen_work"
	}
	marks := clientMarks()
	if !dark {
		if light := marks[host+"-light"]; light != nil {
			return light()
		}
	}
	if mark := marks[host]; mark != nil {
		return mark()
	}
	return nil
}
