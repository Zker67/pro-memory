package nativememory

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoveryProbeIsolation(t *testing.T) {
	home := t.TempDir()
	in := DiscoveryInput{Home: home, AutoOnly: true, Agent: "claude"}
	if page, err := Discover(t.Context(), in); err != nil || len(page.Items) != 0 {
		t.Fatal(page, err)
	}
	file := writeFixture(t, home, ".claude/CLAUDE.md", "fixture")
	writeFixture(t, home, ".claude/agent-memory/bot/MEMORY.md", "fixture")
	got, err := Discover(t.Context(), in)
	if err != nil || len(got.Items) != 2 {
		t.Fatalf("negative probe retained: %+v, %v", got, err)
	}
	for _, limit := range []int{0, 1, 3, 6} {
		page, err := discover(t.Context(), in, limit)
		if err != nil || !reflect.DeepEqual(page, got) {
			t.Fatalf("probe budget %d: %+v vs %+v, %v", limit, page, got, err)
		}
	}
	if err := os.Rename(file, filepath.Join(home, "moved.md")); err != nil {
		t.Fatal(err)
	}
	if page, err := Discover(t.Context(), in); err != nil || len(page.Items) != 1 {
		t.Fatal("positive probe retained", page, err)
	}
}

func TestDiscoveryProbeRejectsLinkedParent(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	writeFixture(t, outside, "CLAUDE.md", "private")
	writeFixture(t, outside, "agent-memory/bot/MEMORY.md", "private")
	if err := os.Symlink(outside, filepath.Join(home, ".claude")); err != nil {
		t.Skip(err)
	}
	page, err := Discover(t.Context(), DiscoveryInput{Home: home, Agent: "claude", AutoOnly: true})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("followed client profile link: %+v, %v", page, err)
	}
}

func TestDiscoveryAutoInstructionAliases(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "work")
	for _, rel := range []string{"AGENTS.md", "GEMINI.md", "CODEBUDDY.md", ".cursor/rules/style.mdc"} {
		writeFixture(t, project, rel, "directive")
	}
	aliases := map[string]bool{"cursor": true, "cursor_ide": true, "gemini": true, "antigravity": true, "workbuddy": true, "codebuddy": true}
	for _, auto := range []bool{false, true} {
		page, err := Discover(t.Context(), DiscoveryInput{Home: home, ProjectRoot: project, AutoOnly: auto})
		if err != nil {
			t.Fatal(err)
		}
		count := map[string]int{}
		generic := 0
		for _, c := range page.Items {
			if filepath.Base(c.Path) == "AGENTS.md" {
				generic++
				continue
			}
			if !aliases[c.Agent] || c.Kind != "instruction" || !c.ProjectOnly {
				t.Fatal(c)
			}
			count[c.Agent]++
		}
		if generic != 1 || !auto && len(count) != 3 {
			t.Fatalf("repeated overview %+v", page)
		}
		if auto {
			for agent := range aliases {
				if count[agent] != 1 {
					t.Fatalf("missing %s: %+v", agent, page)
				}
			}
		}
	}
}
