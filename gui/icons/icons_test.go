package icons

import "testing"

func TestEveryIconParses(t *testing.T) {
	for _, n := range []string{"BookOpenText", "Stethoscope", "FolderTree", "Settings", "Search", "Sun", "Moon", "Monitor", "LoaderCircle", "CircleHelp", "Keyboard", "Rocket"} {
		if !Has(n) || Get(n) == nil {
			t.Fatalf("icon %s", n)
		}
	}
}
