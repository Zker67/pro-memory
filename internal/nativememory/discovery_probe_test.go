package nativememory

import (
	"context"
	"fmt"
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

func TestDiscoveryProbeBoundsHandlesAndMissingProfiles(t *testing.T) {
	base := t.TempDir()
	p := discoveryProbe{limit: 32}
	defer p.close()
	for i := range 40 {
		_, err := p.stat(filepath.Join(base, fmt.Sprintf("absent-%d", i)))
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(base, "visible")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := writeFixture(t, dir, "MEMORY.md", "ok")
	if _, err := p.stat(name); err != nil || p.dirs[dir].root == nil {
		t.Fatalf("missing profiles displaced checked parent: %v", err)
	}
	for i := range 150 {
		_, _ = p.stat(filepath.Join(base, fmt.Sprintf("missing-%d", i)))
	}
	if p.opened > p.limit || len(p.dirs) > 4*p.limit {
		t.Fatalf("probe limit exceeded: %d, %d", p.opened, len(p.dirs))
	}
	if _, err := p.stat(name); err != nil {
		t.Fatal(err)
	}
}

func TestClientInventoryOrderAndVisibility(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "alpha")
	for _, rel := range []string{
		"alpha/AGENTS.md", "alpha/.cursor/rules/shared.mdc", "alpha/GEMINI.md", "alpha/CODEBUDDY.md",
		".hermes/memories/USER.md", ".codex/memories/MEMORY.md", ".codex/memories_v2/memory_summary.md",
		".grok/memory/MEMORY.md", ".openclaw/workspace/USER.md",
	} {
		writeFixture(t, home, rel, "fixture")
	}
	in := DiscoveryInput{Home: home, ProjectRoot: project, CurrentOnly: true, AutoOnly: true, LocationsOnly: true}
	serial, err := discover(t.Context(), in, 0)
	if err != nil || serial.CodexStatus != "uncertain" || len(serial.Items) < 5 {
		t.Fatal(serial, err)
	}
	for range 4 {
		got, err := Discover(t.Context(), in)
		if err != nil || !reflect.DeepEqual(serial, got) {
			t.Fatalf("inventory differs from serial: %+v vs %+v: %v", got, serial, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if page, err := Discover(ctx, in); err != context.Canceled || len(page.Items) > 0 {
		t.Fatal("canceled inventory returned data")
	}
}
