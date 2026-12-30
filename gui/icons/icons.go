// Package icons holds client logos and the Lucide icons (ISC license, https://lucide.dev) the app shows, by their
// Lucide names. lucide.txt keeps one icon per line: its name, a tab, and the elements inside <svg>.
package icons

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed lucide.txt
var lucide string

const (
	head = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">`
	tail = `</svg>`
)

var (
	once   sync.Once
	mu     sync.Mutex
	source map[string]string
	parsed = map[string]*ui.SVG{}
)

// Get returns the icon of that name; an unknown name gives a dashed circle so a view never fails.
func Get(name string) *ui.SVG {
	once.Do(func() {
		source = map[string]string{}
		for line := range strings.SplitSeq(lucide, "\n") {
			if n, body, ok := strings.Cut(strings.TrimRight(line, "\r"), "\t"); ok {
				source[n] = body
			}
		}
	})
	mu.Lock()
	defer mu.Unlock()
	if svg, ok := parsed[name]; ok {
		return svg
	}
	body, ok := source[name]
	if !ok {
		body = source["CircleDashed"]
	}
	svg := ui.MustParseSVG([]byte(head + body + tail))
	parsed[name] = svg
	return svg
}

// Has tells whether the icon exists.
func Has(name string) bool {
	Get("CircleDashed")
	_, ok := source[name]
	return ok
}
