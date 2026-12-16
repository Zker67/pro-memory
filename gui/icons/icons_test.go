package icons

import (
	"strings"
	"testing"
)

// Every bundled icon parses, so a view never falls back to the placeholder by accident.
func TestEveryIconParses(t *testing.T) {
	n := 0
	for line := range strings.SplitSeq(lucide, "\n") {
		name, _, ok := strings.Cut(strings.TrimRight(line, "\r"), "\t")
		if !ok {
			continue
		}
		n++
		if !Has(name) || Get(name) == nil {
			t.Fatalf("icon %s", name)
		}
	}
	for _, name := range []string{"Brain", "ListChecks", "FolderTree", "PenLine", "Search", "Pin", "Bookmark", "BookOpen", "Trash2", "Gauge", "Lock", "ShieldCheck"} {
		if !Has(name) {
			t.Fatalf("missing icon %s", name)
		}
	}
	if n < 90 {
		t.Fatalf("only %d icons", n)
	}
}
