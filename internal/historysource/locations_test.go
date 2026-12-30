package historysource

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestSuggestDirectoriesForAllSources(t *testing.T) {
	home := t.TempDir()
	none := func(k string) string { return "" }
	for _, spec := range config.Sources() {
		roots := sourceLocations(spec.ID, home, none)
		if len(roots) == 0 {
			t.Errorf("%s missing directory hints", spec.ID)
		}
		for _, root := range roots {
			if rel, err := filepath.Rel(home, root); err != nil || !filepath.IsLocal(rel) || rel == "." {
				t.Fatalf("invalid base for %s", spec.ID)
			}
		}
	}
	env := func(k string) string {
		switch k {
		case "MIMOCODE_HOME", "QODER_CONFIG_DIR", "HERMES_HOME":
			return filepath.Join(home, "override")
		case "CODEX_HOME":
			return "../relative"
		default:
			return ""
		}
	}
	for host, want := range map[string]string{"mimo": "override/data", "qoder": "override/projects", "hermes": "override", "codex": ".codex"} {
		if got := sourceLocations(host, home, env); len(got) < 1 || got[0] != filepath.Join(home, want) {
			t.Errorf("bad %s override %v", host, got)
		}
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatal("suggestions must not create user directories")
	}
}
