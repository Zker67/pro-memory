package nativememory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSuggestedLocationsDoNotProbeOrGrant(t *testing.T) {
	home := t.TempDir()
	loc := SuggestedLocations("claude", home, `C:\Work Space\demo.x`)
	want := filepath.Join(home, ".claude", "projects", "C--Work-Space-demo-x", "memory")
	if len(loc.Choices) != 4 || loc.Choices[0].Path != want || filepath.Base(loc.Choices[3].Path) != "CLAUDE.local.md" {
		t.Fatalf("Claude project hint %+v", loc)
	}
	if n := len(SuggestedLocations("claude", home, "").Choices); n != 1 {
		t.Fatal("offered project paths without a selection")
	}
	if loc := SuggestedLocations("codex", home, ""); loc.Start != filepath.Join(home, ".codex") || len(loc.Choices) != 2 || loc.Choices[0].Path != filepath.Join(loc.Start, "rules") || loc.Choices[1].Path != filepath.Join(loc.Start, "AGENTS.md") {
		t.Fatalf("Codex hint %+v", loc)
	}
	if loc := SuggestedLocations("grok", home, ""); loc.Start != filepath.Join(home, ".grok") || len(loc.Choices) != 0 {
		t.Fatalf("Grok hint %+v", loc)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) > 0 {
		t.Fatal("created client files")
	}
}

func TestMemoryHintsRemainIndependentFromTranscriptRoots(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	project := filepath.Join(dir, "project")
	for _, tc := range []struct{ agent, path string }{
		{"codex", "home/.codex/AGENTS.md"},
		{"claude", "project/CLAUDE.local.md"},
		{"cursor", "project/.cursorrules"},
		{"cursor_ide", "project/.cursorrules"},
		{"hermes", "home/.hermes/memories/USER.md"},
		{"openclaw", "home/.openclaw/workspace/MEMORY.md"},
		{"openclaw", "home/.openclaw/workspace/memory"},
		{"codebuddy", "project/CODEBUDDY.local.md"},
		{"workbuddy", "project/.codebuddy/rules"},
		{"deepseek_harness", "home/.dsh/AGENTS.md"},
		{"factory", "home/.factory/AGENTS.md"},
		{"antigravity", "project/.agents/rules"},
		{"opencode", "home/.config/opencode/AGENTS.md"},
	} {
		locations := SuggestedLocations(tc.agent, home, project)
		want := filepath.Join(dir, filepath.FromSlash(tc.path))
		found := false
		for _, loc := range locations.Choices {
			if loc.Path == want && loc.Label != "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing %s", tc.agent, tc.path)
		}
	}
	gemini := SuggestedLocations("gemini", home, project)
	if gemini.Start != filepath.Join(home, ".gemini", "tmp") {
		t.Fatal(gemini)
	}
	for _, hint := range gemini.Choices {
		if filepath.Base(hint.Path) != "GEMINI.md" {
			t.Fatal("guessed Gemini private memory identity")
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("hints created data")
	}
}
