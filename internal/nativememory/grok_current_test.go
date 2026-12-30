package nativememory

import (
	"path/filepath"
	"testing"
)

func TestGrokCurrentProfile(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	base := filepath.Join(home, ".grok")
	bucket := grokBucket(project)
	legacy := writeFixture(t, base, "memory/MEMORY.md", "old personal")
	oldProject := writeFixture(t, base, "memory/"+bucket+"/MEMORY.md", "old project")
	modern := writeFixture(t, base, "memory-v2/global/MEMORY.md", "new personal")
	newProject := writeFixture(t, base, "memory-v2/workspaces/"+bucket+"/MEMORY.md", "new project")
	rules := writeFixture(t, base, "AGENTS.md", "common rule")
	writeFixture(t, base, "settings_cache.json", `{"payload":"{\"settings\":{\"memory_v2\":{\"enabled\":true}}}"}`)
	in := DiscoveryInput{Home: home, Agent: "grok", ProjectRoot: project, CurrentOnly: true, AutoOnly: true}
	for _, tc := range []struct {
		name, config, status string
		targets              []string
	}{
		{"ambiguous", "", "uncertain", nil},
		{"modern", "[memory_v2]\nenabled = true", "current", []string{modern, newProject}},
		{"legacy", "[memory]\nenabled = true\n[memory_v2]\nenabled = false", "current", []string{legacy, oldProject}},
		{"off", "[memory]\nenabled = false", "unavailable", nil},
		{"explicit opt-in", "[memory]\nenabled = false\n[memory_v2]\nenabled = true", "current", []string{modern, newProject}},
		{"shadow", "[memory_v2]\nenabled = true\nrollout = 'shadow'", "unavailable", nil},
		{"invalid", "[memory_v2]\nenabled = 'yes'", "uncertain", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFixture(t, base, "config.toml", tc.config)
			page, err := Discover(t.Context(), in)
			if err != nil || page.GrokStatus != tc.status || len(page.Items) != len(tc.targets)+1 {
				t.Fatalf("unexpected status or record count: %+v %v", page, err)
			}
			seen := map[string]bool{}
			for _, src := range page.Items {
				seen[src.Path] = true
			}
			want := map[string]bool{rules: true}
			for _, path := range tc.targets {
				want[path] = true
			}
			for _, path := range []string{legacy, oldProject, modern, newProject, rules} {
				if seen[path] != want[path] || CurrentGrokGrant(Grant{Agent: "grok", Path: path}, in) != want[path] {
					t.Fatalf("discovery and saved grants must agree for %s", path)
				}
			}
		})
	}
}

func TestGrokMissingSelectionCannotResurrectLegacy(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".grok")
	writeFixture(t, base, "config.toml", "[memory_v2]\nenabled=true")
	writeFixture(t, base, "memory/MEMORY.md", "old")
	in := DiscoveryInput{Home: home, Agent: "grok", CurrentOnly: true}
	page, err := Discover(t.Context(), in)
	if err != nil || page.GrokStatus != "unavailable" || len(page.Items) != 0 {
		t.Fatalf("missing v2 exposed old memory: %+v %v", page, err)
	}
	writeFixture(t, base, "memory-v2/global/other.txt", "unrelated")
	page, err = Discover(t.Context(), in)
	if err != nil || page.GrokStatus != "current" || len(page.Items) != 0 {
		t.Fatalf("empty v2 exposed old memory: %+v %v", page, err)
	}
	custom := writeFixture(t, home, "other/memory/ad-hoc.md", "explicit")
	if !CurrentGrokGrant(Grant{Agent: "grok", Path: custom}, in) {
		t.Fatal("source selection superseded an unrelated document")
	}
}
