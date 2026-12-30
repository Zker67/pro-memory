package nativememory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestAllClientsCanReadExplicitMarkdown(t *testing.T) {
	root := t.TempDir()
	path := writeFixture(t, root, "references/policy.md", "Only selected documents")
	writeFixture(t, root, "references/other/private.md", "hidden")
	writeFixture(t, root, "references/credentials.md", "hidden")
	writeFixture(t, root, "references/.hidden.md", "hidden")
	writeFixture(t, root, "references/capture.jsonl", "hidden")
	for _, agent := range config.SourceIDs() {
		t.Run(agent, func(t *testing.T) {
			g := Grant{Agent: agent, ID: "directory", Path: filepath.Dir(path), ProjectKey: "demo"}
			if _, err := Validate(g); err != nil {
				t.Fatal(err)
			}
			entry := only(t, g, "")
			if entry.Grant != g.ID || entry.Title != "policy.md" || entry.Kind != "document" || entry.Snippet != "" || entry.CharOffset != 0 {
				t.Fatal(entry)
			}
			single := Grant{Agent: agent, ID: "single", Path: path, ProjectKey: g.ProjectKey}
			if _, err := Validate(single); err != nil {
				t.Fatal(err)
			}
			hit := only(t, single, "selected")
			if hit.DedupeKey() == "" || hit.DedupeKey() != entry.DedupeKey() || hit.Ref == entry.Ref || hit.Snippet != "Only selected documents" {
				t.Fatal(hit)
			}
			wire, err := json.Marshal(hit)
			if err != nil || strings.Contains(string(wire), hit.DedupeKey()) || strings.Contains(string(wire), root) {
				t.Fatal("exposed internal identity")
			}
			if _, err := Read(t.Context(), single, entry.Ref, 0, 10); err == nil {
				t.Fatal("reference reused across grants")
			}
		})
	}
}

func TestExplicitClientFormats(t *testing.T) {
	for _, tc := range []struct{ agent, path, scope, kind string }{
		{"hermes", ".hermes/memories/MEMORY.md", "", "memory"},
		{"hermes", ".hermes/profiles/red/memories/USER.md", "", "memory"},
		{"openclaw", ".openclaw/workspace/MEMORY.md", "", "memory"},
		{"openclaw", ".openclaw/workspace/USER.md", "", "memory"},
		{"openclaw", "workspace-beta/memory/2026-01-01-topic.md", "demo", "memory"},
		{"gemini", ".gemini/tmp/x-42/memory/choice.md", "demo", "memory"},
		{"codebuddy", ".codebuddy/CODEBUDDY.md", "", "instruction"},
		{"codebuddy", "CODEBUDDY.local.md", "demo", "instruction"},
		{"codebuddy", ".codebuddy/rules/test.md", "demo", "instruction"},
		{"workbuddy", ".codebuddy/rules/test.mdc", "demo", "instruction"},
		{"deepseek_harness", ".dsh/AGENTS.md", "", "instruction"},
		{"factory", ".factory/AGENTS.md", "", "instruction"},
		{"antigravity", ".gemini/config/rules/style.md", "", "instruction"},
		{"cursor_ide", ".cursor/rules/style.mdc", "demo", "instruction"},
		{"opencode", "AGENTS.md", "demo", "instruction"},
		{"grok", "AGENTS.md", "demo", "instruction"},
		{"grok", ".grok/memory/MEMORY.md", "", "memory"},
		{"grok", ".grok/memory/project-name/MEMORY.md", "demo", "memory"},
		{"grok", "unverified/MEMORY.md", "demo", "document"},
		{"pi", ".pi/agent/AGENTS.md", "", "instruction"},
	} {
		t.Run(tc.agent+"-"+tc.path, func(t *testing.T) {
			f := writeFixture(t, t.TempDir(), tc.path, "已核对")
			g := Grant{ID: "g", Agent: tc.agent, Path: f, ProjectKey: tc.scope}
			if _, err := Validate(g); err != nil {
				t.Fatal(err)
			}
			if hit := only(t, g, "已核对"); hit.Kind != tc.kind {
				t.Fatal(hit)
			}
			if directoryKind(g, filepath.Dir(f)) != "" {
				g.Path = filepath.Dir(f)
				if hit := only(t, g, "已核对"); hit.Kind != tc.kind {
					t.Fatal(hit)
				}
			}
		})
	}
}

func TestCustomGrantBoundaries(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"sessions/notes.md", "archived_sessions/notes.md", ".ssh/note.md", "transcripts/file.md", "credentials/notes.md", "docs/secret.md.exe", "docs/log.json", "docs/credentials.md", "docs/.secret.md", "docs/.env", "docs/cache.sqlite", "docs/file.md.lnk", ".pro-memory/notes.md"} {
		f := writeFixture(t, root, name, "PRIVATE")
		if _, err := Validate(Grant{Agent: "hermes", ID: "denied", Path: f}); err == nil {
			t.Errorf("granted %s", name)
		}
	}
	for _, tc := range []struct{ agent, path string }{
		{"claude", "memory/private.md"}, {"gemini", "tmp/agent/memory/private.md"}, {"kiro", ".kiro/steering/test.md"}, {"codebuddy", "CODEBUDDY.local.md"},
	} {
		f := writeFixture(t, root, tc.path, "PRIVATE")
		if _, err := Validate(Grant{Agent: tc.agent, ID: "unscoped", Path: f}); err == nil {
			t.Fatalf("project-only grant escaped %s", tc.path)
		}
	}
	for _, name := range []string{"workspace", ".codex", "projects", "empty"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if name != "empty" {
			writeFixture(t, dir, "readme.md", "PRIVATE")
		}
		if _, err := Validate(Grant{Agent: "opencode", ID: "dir", Path: dir}); err == nil {
			t.Errorf("granted %s", name)
		}
	}
	path := writeFixture(t, root, "picks/one.md", "content")
	g := Grant{ID: "docs", Agent: "opencode", Path: filepath.Dir(path)}
	if _, err := Validate(g); err != nil {
		t.Fatal(err)
	}
	before := only(t, g, "")
	writeFixture(t, g.Path, ".git/HEAD", "repo")
	if _, err := Validate(g); err == nil {
		t.Fatal("granted a repository root")
	}
	if _, err := Read(t.Context(), g, before.Ref, 0, 100); err == nil {
		t.Fatal("folder scope changed after granting")
	}
}

func TestNativeSearchBoundedPrefixAndReadOffset(t *testing.T) {
	root := t.TempDir()
	body := strings.Repeat("K界🌴", 50) + "\npassword=sample-secret\n" + "MixedTerm" + strings.Repeat("o", 200)
	for i := 0; i < 55; i++ {
		writeFixture(t, root, fmt.Sprintf("notes/%d.md", i), body)
	}
	big := writeFixture(t, root, "notes/too-large.md", "")
	if err := os.Truncate(big, maxDocument+1); err != nil {
		t.Fatal(err)
	}
	g := Grant{Agent: "opencode", ID: "group", Path: filepath.Dir(big)}
	page, err := Prefix(t.Context(), g, "mixedterm", maxEntries+2)
	if err != nil || len(page.Items) != 55 || page.Total != 55 || page.Skipped != 1 {
		t.Fatal(err, page.Total, page.Skipped)
	}
	row := page.Items[0]
	if row.CharOffset <= 0 || utf8.RuneCountInString(row.Snippet) > 180 || !strings.Contains(row.Snippet, "MixedTerm") || strings.Contains(row.Snippet, "sample-secret") {
		t.Fatal(row)
	}
	document, err := Read(t.Context(), g, row.Ref, row.CharOffset, utf8.RuneCountInString(row.Snippet))
	if err != nil || document.Body != row.Snippet {
		t.Fatal(err, document)
	}
	if _, err := List(t.Context(), g, Query{Limit: 51}); err == nil {
		t.Fatal("public limit increased")
	}
}

func TestCodexVersionedStoreIsNotARepositoryGrant(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"MEMORY.md", "memory_summary.md", "raw_memories.md", ".git/HEAD", "credentials.md", "AGENTS.md", "README.md", "rollout_summaries/file.md"} {
		writeFixture(t, root, ".codex/memories/"+rel, rel)
	}
	g := Grant{ID: "versioned", Agent: "codex", Path: filepath.Join(root, ".codex", "memories")}
	if _, err := Validate(g); err != nil {
		t.Fatal(err)
	}
	page, err := List(t.Context(), g, Query{})
	if err != nil || page.Total != 3 {
		t.Fatal(page, err)
	}
	for _, row := range page.Items {
		switch row.Title {
		case "MEMORY.md", "memory_summary.md", "raw_memories.md":
		default:
			t.Fatal(row)
		}
	}
	g.Agent = "opencode"
	if _, err := Validate(g); err == nil {
		t.Fatal("broadened Codex exception to unrelated client")
	}
	g.Agent = "codex"
	g.Path = filepath.Dir(writeFixture(t, root, "repo/memories/MEMORY.md", "unrelated"))
	writeFixture(t, g.Path, ".git/HEAD", "unrelated")
	if _, err := Validate(g); err == nil {
		t.Fatal("broadened Codex exception to unrelated repository")
	}
}
