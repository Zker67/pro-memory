package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestVerifyExportsTheFactsOwnProjectNotTheCWD(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	newRepo := func(name string) project.Identity {
		root := testutil.ProjectDir(t, filepath.Join(home, name))
		if err := os.MkdirAll(store.RepoMemoryDir(root), 0o755); err != nil {
			t.Fatal(err)
		}
		p := project.Identity{Key: name + "-key", Name: name, Root: root}
		if err := st.UpsertProject(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cwdRepo := newRepo("cwd-repo")
	factRepo := newRepo("fact-repo")
	f, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: factRepo.Key, Category: store.CategoryPlanned,
		Content: "Ship the billing split next sprint", ExpiresAt: time.Now().Unix() - 60})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	// Run from the other repo: the export must still land in the fact's own repo.
	t.Chdir(cwdRepo.Root)
	if err := cmdVerify(home, cfg, []string{f.ID}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	raw, err := os.ReadFile(store.RepoFactsPath(factRepo.Root))
	if err != nil || !strings.Contains(string(raw), f.ID) || !strings.Contains(string(raw), `"verified_at":`) {
		t.Fatalf("expected fact repo export refreshed with verified fact, got %q err=%v", raw, err)
	}
	if _, err := os.Stat(store.RepoFactsPath(cwdRepo.Root)); !os.IsNotExist(err) {
		t.Fatalf("CWD repo must not be exported by verify, stat err=%v", err)
	}
}

func TestForgetRefreshesTheFactsOwnProjectNotTheCWD(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	newRepo := func(name string) project.Identity {
		root := testutil.ProjectDir(t, filepath.Join(home, name))
		if err := os.MkdirAll(store.RepoMemoryDir(root), 0o755); err != nil {
			t.Fatal(err)
		}
		p := project.Identity{Key: name + "-key", Name: name, Root: root}
		if err := st.UpsertProject(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cwdRepo := newRepo("cwd-repo")
	factRepo := newRepo("fact-repo")
	keep, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: factRepo.Key, Content: "Billing service listens on port 9443"})
	drop, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: factRepo.Key, Content: "Billing uses the legacy Redis cache"})
	st.Close()

	t.Chdir(cwdRepo.Root)
	if err := cmdForget(home, cfg, []string{drop.ID}); err != nil {
		t.Fatalf("forget: %v", err)
	}
	raw, err := os.ReadFile(store.RepoFactsPath(factRepo.Root))
	if err != nil || !strings.Contains(string(raw), drop.ID) || !strings.Contains(string(raw), `"status":"deleted"`) {
		t.Fatalf("expected fact repo export to carry the deletion, got %q err=%v", raw, err)
	}
	notes, err := os.ReadFile(store.RepoNotesPath(factRepo.Root))
	if err != nil || !strings.Contains(string(notes), keep.Content) || strings.Contains(string(notes), drop.Content) {
		t.Fatalf("expected fact repo notes refreshed without the forgotten fact, got %q err=%v", notes, err)
	}
	if _, err := os.Stat(store.RepoFactsPath(cwdRepo.Root)); !os.IsNotExist(err) {
		t.Fatalf("CWD repo must not be touched by forget, stat err=%v", err)
	}
}
