package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestForgetPreservesCuratedProfile(t *testing.T) {
	cfg := config.Default()
	home := t.TempDir()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(text string) store.Fact {
		t.Helper()
		f, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Content: text, Category: "preference"})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	remove := add("Run upgrades at 05:10")
	hidden := add("Not in this curated profile")
	second := add("Temporary deployment window")
	const header = "# Global Profile\n- Existing manually curated preference\n"
	const footer = "- Run upgrades at 05:10 only for project Z\n- Run upgrades at 05:11\n"
	const md = header + "- [preference] Run upgrades at 05:10\n- Temporary deployment window\n" + footer
	path := store.GlobalProfilePath(home)
	if _, err := store.WriteBoundedMarkdownWithBytes(path, md, cfg.Limits.GlobalProfileMaxLines, cfg.Limits.GlobalProfileMaxBytes); err != nil {
		t.Fatal(err)
	}
	check := func(want string, n int) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("profile=%q want %q err=%v", b, want, err)
		}
		if snapshots, err := store.ListSnapshots(home, "global-profile"); err != nil || len(snapshots) != n {
			t.Fatalf("unexpected snapshot count: %d, err=%v", len(snapshots), err)
		}
	}
	if _, err := Forget(st, cfg, hidden.ID); err != nil {
		t.Fatal(err)
	}
	check(md, 0)
	if _, err := Forget(st, cfg, remove.ID); err != nil {
		t.Fatal(err)
	}
	const partial = header + "- Temporary deployment window\n" + footer
	check(partial, 1)
	snapshots, err := store.ListSnapshots(home, "global-profile")
	if err != nil || len(snapshots) == 0 {
		t.Fatalf("snapshot missing: %v", err)
	}
	snapshot, err := os.ReadFile(snapshots[0].Path)
	if err != nil || string(snapshot) != md {
		t.Fatalf("wrong snapshot %q err=%v", snapshot, err)
	}

	root := filepath.Join(home, "repo")
	if err := os.MkdirAll(store.RepoMemoryDir(root), 0700); err != nil {
		t.Fatal(err)
	}
	proj := project.Identity{Key: "alpha", Name: "alpha", Root: root}
	local, err := AddFact(st, cfg, proj, "decision", "", "Project only")
	if err != nil {
		t.Fatal(err)
	}
	updated := "Updated project only"
	edited, err := EditFact(st, cfg, local.ID, store.FactPatch{Content: &updated}, false)
	if err != nil {
		t.Fatal(err)
	}
	check(partial, 1)
	if _, err := ForgetFacts(st, cfg, []string{second.ID, edited.Fact.ID}); err != nil {
		t.Fatal(err)
	}
	check(header+footer, 2)
	notes, err := os.ReadFile(store.RepoNotesPath(root))
	if err != nil || strings.Contains(string(notes), updated) {
		t.Fatalf("stale project notes %q err=%v", notes, err)
	}
	export, err := os.ReadFile(store.RepoFactsPath(root))
	if err != nil || !strings.Contains(string(export), `"status":"deleted"`) {
		t.Fatalf("missing repo tombstone %q err=%v", export, err)
	}
}

func TestEditDynamicOrNarrowGlobalPreservesCuratedNotes(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := project.Identity{Key: "demo", Name: "demo", Root: t.TempDir()}
	if err := st.UpsertProject(p); err != nil {
		t.Fatal(err)
	}
	f, _ := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "workflow", Content: "all projects build nightly"})
	hidden, _ := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Content: "unrelated dynamic text"})
	const current = "# Global Profile\n- Keep first\n- [workflow] all projects build nightly\n- Keep last"
	const projectMD = "# Project\n- curated material"
	path := store.GlobalProfilePath(home)
	if _, err := store.WriteBoundedMarkdown(path, current, 20); err != nil {
		t.Fatal(err)
	}
	notesPath, _, err := st.WriteProjectNotes(p, projectMD, 20)
	if err != nil {
		t.Fatal(err)
	}
	reworded := "still dynamic"
	if _, err := EditFact(st, cfg, hidden.ID, store.FactPatch{Content: &reworded}, false); err != nil {
		t.Fatal(err)
	}
	if body, _ := store.ReadMarkdown(path); body != current {
		t.Fatal(body)
	}
	scope := store.ScopeProject
	if _, err := EditFact(st, cfg, f.ID, store.FactPatch{Scope: &scope, ProjectKey: &p.Key}, false); err != nil {
		t.Fatal(err)
	}
	if body, _ := store.ReadMarkdown(path); body != "# Global Profile\n- Keep first\n- Keep last" {
		t.Fatal(body)
	}
	if body, _ := store.ReadMarkdown(notesPath); body != projectMD {
		t.Fatal(body)
	}
	if saved, _ := st.ListFacts(store.ScopeProject, p.Key, store.StatusActive, 10); len(saved) != 1 || saved[0].Content != f.Content {
		t.Fatal(saved)
	}
}
