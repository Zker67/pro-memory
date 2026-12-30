package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/shared"
)

func TestNativePickerLocations(t *testing.T) {
	home := t.TempDir()
	api := shared.Global(t.TempDir()).WithDiscoveryHome(home)
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, store := range []string{"memories", "memories_v2"} {
		write(".codex/"+store+"_1.sqlite", "metadata")
		write(".codex/"+store+"/memory_summary.md", "summary")
		write(".codex/"+store+"/extensions/ad_hoc/notes/note.md", "note")
	}
	write(".grok/memory/MEMORY.md", "legacy")
	write(".grok/memory-v2/global/MEMORY.md", "modern")
	write(".grok/memory-v2/workspaces/unbound/MEMORY.md", "another project")
	for _, tc := range []struct {
		name, agent, config string
		want                []string
	}{
		{"codex modern", "codex", "[memories]\nversion='v2'", []string{"memories_v2_1.sqlite", "memories_v2/memory_summary.md", "memories_v2/extensions/ad_hoc/notes"}},
		{"codex legacy", "codex", "[memories]\nversion='v1'", []string{"memories_1.sqlite", "memories", "memories/extensions/ad_hoc/notes"}},
		{"codex uncertain", "codex", "", nil},
		{"grok modern", "grok", "[memory_v2]\nenabled=true", []string{"memory-v2/global/MEMORY.md"}},
		{"grok legacy", "grok", "[memory_v2]\nenabled=false", []string{"memory/MEMORY.md"}},
		{"grok uncertain", "grok", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write("."+tc.agent+"/config.toml", tc.config)
			hints, err := NativePickerLocations(t.Context(), api, tc.agent, "")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, choice := range hints.Choices {
				rel, err := filepath.Rel(filepath.Join(home, "."+tc.agent), choice.Path)
				if err != nil || choice.Label == "" {
					t.Fatalf("invalid location %+v", choice)
				}
				got = append(got, filepath.ToSlash(rel))
			}
			slices.Sort(got)
			slices.Sort(tc.want)
			if !slices.Equal(got, tc.want) || len(got) == 0 && hints.Start != "" {
				t.Fatalf("unexpected picker locations %+v, want %v", hints, tc.want)
			}
		})
	}
	write(".grok/config.toml", "[memory_v2]\nenabled=true")
	page, err := api.Discover(t.Context(), SharedDiscoveryInput{Agent: "grok"})
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(page.Items, func(c SharedCandidate) bool { return c.Grant != "" && !c.ProjectOnly })
	if index == -1 {
		t.Fatal("missing global Grok source")
	}
	if err := api.Revoke(t.Context(), page.Items[index].Grant); err != nil {
		t.Fatal(err)
	}
	got, err := NativePickerLocations(t.Context(), api, "grok", "")
	if err != nil || len(got.Choices) != 0 || got.Start != "" {
		t.Fatalf("hidden or unbound location suggested: %+v %v", got, err)
	}
}
