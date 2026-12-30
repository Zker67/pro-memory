package nativememory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixture(t *testing.T, root, rel, body string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func only(t *testing.T, g Grant, query string) Item {
	t.Helper()
	page, err := List(t.Context(), g, Query{Query: query})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.NextOffset != 0 {
		t.Fatalf("expected one accessible document: %+v %v", page, err)
	}
	return page.Items[0]
}

func TestNativeFilesAndGrantIsolation(t *testing.T) {
	root := t.TempDir()
	path := writeFixture(t, root, "memories/MEMORY.md", "开发周记🐻\npassword=sample-secret\n<pro-memory-context>PRIVATE</pro-memory-context>\nC:\\PRIVATE FOLDER\\nested\nhttps://example.test/PRIVATE\n/home/PRIVATE/details\n正文尾部")
	other := writeFixture(t, root, "memories/memory_summary.md", "工作复盘")
	writeFixture(t, root, "memories/rollout_summaries/PRIVATE.md", "PRIVATE")
	writeFixture(t, root, "memories/PRIVATE.jsonl", "PRIVATE")
	if err := os.Chtimes(other, time.Unix(10, 0), time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	g := Grant{ID: "sample", Agent: "codex", Path: filepath.Dir(path)}
	first, err := List(t.Context(), g, Query{Limit: 1})
	if err != nil || first.Total != 2 || first.NextOffset != 1 || len(first.Items) != 1 || first.Items[0].Kind != "memory" {
		t.Fatal(first, err)
	}
	last, err := List(t.Context(), g, Query{Limit: 1, Offset: first.NextOffset})
	if err != nil || len(last.Items) != 1 || last.Items[0].Kind != "summary" || last.NextOffset != 0 || last.Items[0].UpdatedAt != 10 {
		t.Fatal(last, err)
	}
	row := only(t, g, "正文尾部")
	if row.Ref != first.Items[0].Ref || row.ProjectKey != "" || row.Agent != "codex" || row.Title != "MEMORY.md" {
		t.Fatal(row)
	}
	for _, q := range []string{"sample-secret", "PRIVATE", "example.test"} {
		if got, err := List(t.Context(), g, Query{Query: q}); err != nil || got.Total != 0 {
			t.Fatalf("sensitive text can be probed: %s %+v %v", q, got, err)
		}
	}
	start, err := Read(t.Context(), g, row.Ref, 0, 5)
	if err != nil || start.Body != "开发周记🐻" || start.NextChar != 5 || len(start.Version) != 64 {
		t.Fatal(start, err)
	}
	end, err := Read(t.Context(), g, row.Ref, start.NextChar, 4096)
	if err != nil || end.NextChar != 0 || end.Version != start.Version || !strings.Contains(end.Body, "正文尾部") {
		t.Fatal(end, err)
	}
	out, _ := json.Marshal(end)
	for _, bad := range []string{"PRIVATE", "sample-secret", "example.test", "pro-memory-context", root} {
		if strings.Contains(string(out), bad) {
			t.Fatal("private content escaped", bad)
		}
	}
	for _, alt := range []Grant{
		{ID: "new", Agent: "codex", Path: g.Path},
		{ID: g.ID, Agent: g.Agent, Path: g.Path, ProjectKey: "other"},
		{ID: g.ID, Agent: g.Agent, Path: path},
	} {
		if _, err := Read(t.Context(), alt, row.Ref, 0, 10); err == nil {
			t.Fatal("old reference still usable")
		}
	}
	writeFixture(t, root, "memories/MEMORY.md", "changed")
	changed, err := Read(t.Context(), g, row.Ref, 0, 0)
	if err != nil || changed.Ref != row.Ref || changed.Version == start.Version || changed.Body != "changed" {
		t.Fatal(changed, err)
	}
}

func TestNativeApprovedFormats(t *testing.T) {
	for _, tc := range []struct{ agent, rel, project, kind string }{
		{"claude", "projects/bucket/memory/topics.md", "proj", "memory"},
		{"claude", "MEMORY.md", "proj", "memory"},
		{"claude", "CLAUDE.md", "", "instruction"},
		{"claude", "CLAUDE.local.md", "proj", "instruction"},
		{"codex", "raw_memories.md", "", "memory"},
		{"codex", "AGENTS.md", "", "instruction"},
		{"codex", "rules/allow.rules", "", "instruction"},
		{"codex", "memories/CLAUDE.md", "proj", "instruction"},
		{"zcode", "cli/memories/projects/x/memory/topics.md", "proj", "memory"},
		{"gemini", "GEMINI.md", "", "instruction"},
		{"cursor", ".cursor/rules/style.mdc", "proj", "instruction"},
		{"cursor", ".cursorrules", "proj", "instruction"},
		{"kiro", ".kiro/steering/app.md", "proj", "instruction"},
		{"copilot", ".github/copilot-instructions.md", "proj", "instruction"},
	} {
		t.Run(tc.agent+"-"+filepath.Base(tc.rel), func(t *testing.T) {
			root := t.TempDir()
			f := writeFixture(t, root, tc.rel, "Preference: UTF-8")
			g := Grant{ID: "g", Agent: tc.agent, Path: f, ProjectKey: tc.project}
			got := only(t, g, "utf-8")
			if got.Kind != tc.kind || got.ProjectKey != tc.project {
				t.Fatal(got)
			}
			if directoryKind(g, filepath.Dir(f)) != "" {
				g.Path = filepath.Dir(f)
				if fromDir := only(t, g, "UTF"); fromDir.Kind != tc.kind || fromDir.Ref == got.Ref {
					t.Fatal(fromDir)
				}
			}
		})
	}
}

func TestNativeScopeAndLimits(t *testing.T) {
	root := t.TempDir()
	f := writeFixture(t, root, "memory/sample.md", "abc")
	private := writeFixture(t, root, ".pro-memory/MEMORY.md", "PRIVATE")
	g := Grant{ID: "g", Agent: "claude", Path: filepath.Dir(f), ProjectKey: "project"}
	for _, denied := range []Grant{
		{ID: "g", Agent: "claude", Path: g.Path}, {ID: "g", Agent: "claude", Path: f},
		{ID: "g", Agent: "codex", Path: root}, {ID: "g", Agent: "codex", Path: private},
		{ID: "g", Agent: "codex", Path: "memories"}, {ID: "g", Agent: "claude", Path: g.Path + "/../memory", ProjectKey: "project"},
		{ID: "g", Agent: "untrusted", Path: f}, {ID: "g", Agent: "claude", Path: f, ProjectKey: "../a"},
	} {
		if _, err := Validate(denied); err == nil || strings.Contains(err.Error(), root) {
			t.Fatalf("unsafe authorization: %#v, %v", denied, err)
		}
	}
	row := only(t, g, "")
	for _, q := range []Query{{Limit: -1}, {Limit: 51}, {Offset: -1}, {Query: " "}, {Query: strings.Repeat("极", 257)}} {
		if _, err := List(t.Context(), g, q); err == nil {
			t.Fatal(q)
		}
	}
	for _, c := range [][2]int{{-1, 1}, {4, 1}, {0, 4097}, {0, -1}} {
		if _, err := Read(t.Context(), g, row.Ref, c[0], c[1]); err == nil {
			t.Fatal(c)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := List(cancelled, g, Query{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Truncate(f, maxDocument+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(t.Context(), g, row.Ref, 0, 1); !errors.Is(err, errLarge) {
		t.Fatal(err)
	}
}

func TestNativeLinkedFiles(t *testing.T) {
	root := t.TempDir()
	f := writeFixture(t, root, "memory/safe.md", "OK")
	target := writeFixture(t, root, "outside/secret.md", "PRIVATE")
	g := Grant{ID: "g", Agent: "claude", Path: filepath.Dir(f), ProjectKey: "project"}
	ref := only(t, g, "").Ref
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, f); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(t.Context(), g, ref, 0, 1); err == nil {
		t.Fatal("hard link read")
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f); err != nil {
		t.Skip("symbolic links unavailable", err)
	}
	if page, err := List(t.Context(), g, Query{}); err != nil || page.Total != 0 {
		t.Fatalf("metadata-only listing included a symlink: %+v %v", page, err)
	}
	if _, err := Read(t.Context(), g, ref, 0, 1); err == nil {
		t.Fatal("symbolic link read")
	}
	g.Path = f
	if _, err := Validate(g); err == nil {
		t.Fatal("granted linked file")
	}
	if err := os.Symlink(filepath.Dir(f), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "memory/MEMORY.md", "safe")
	g.Path = filepath.Join(root, "alias", "MEMORY.md")
	if _, err := Validate(g); err == nil {
		t.Fatal("granted linked parent")
	}
}

func TestNativeVersionCoversUnseenBody(t *testing.T) {
	root := t.TempDir()
	prefix := strings.Repeat("片", 1050)
	path := writeFixture(t, root, "memory/decision.md", prefix+"A")
	writeFixture(t, root, "memory/unrelated.md", "\xff")
	g := Grant{ID: "test", Agent: "claude", Path: filepath.Dir(path), ProjectKey: "p"}
	// Neither listing titles nor opening the selected file may decode
	// unrelated Markdown, which in this fixture is intentionally malformed.
	page, err := List(t.Context(), g, Query{})
	if err != nil || page.Total != 2 {
		t.Fatal(page, err)
	}
	var ref string
	for _, row := range page.Items {
		if row.Title == "decision.md" {
			ref = row.Ref
		}
	}
	stamp := time.Unix(1700000012, 0)
	read := func(end string) Detail {
		t.Helper()
		writeFixture(t, root, "memory/decision.md", prefix+end)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		d, err := Read(t.Context(), g, ref, 0, 0)
		if err != nil || d.NextChar != 1000 {
			t.Fatal(d, err)
		}
		return d
	}
	before, after := read("A"), read("B")
	if before.Version == after.Version || before.Body != after.Body || before.Ref != after.Ref || before.UpdatedAt != after.UpdatedAt {
		t.Fatal("version failed to detect a same-length edit after the default page")
	}
}
