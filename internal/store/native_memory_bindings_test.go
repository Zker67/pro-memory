package store

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestNativeProjectBindingsScopesAndCollisions(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	st := openNativeTestStore(t, base)
	primary := filepath.Join(base, "a", ".claude", "projects")
	extra := filepath.Join(base, "b", ".claude")
	single := filepath.Join(base, "c", "projects", "repo-name")
	a, b := filepath.Join(base, "repo.name"), filepath.Join(base, "repo-name")
	for _, root := range []string{a, b} {
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	add := func(key, host, root, rel, cwd, status string) {
		t.Helper()
		f := NativeFile{Key: key, RelativePath: filepath.FromSlash(rel), Stamp: "ok"}
		m := NativeMessage{UID: key, Host: host, Root: root, Session: key, CWD: cwd, Role: "user", Status: status, TS: 1}
		if _, _, err := st.CommitNative(ctx, f, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	add("a", "claude", primary, "repo-name/a.jsonl", a, "history")
	add("b", config.SourceGrantID("claude", extra), extra, "projects/repo-name/b.jsonl", b, "queued")
	add("c", config.SourceGrantID("claude", single), single, "c.jsonl", b, "pending")
	add("wrong-slot", "claude", extra, "projects/repo-name/d.jsonl", a, "pending")
	add("unrelated", "codex", primary, "repo-name/e.jsonl", b, "history")
	add("ungranted", "claude", filepath.Join(base, "d", "projects"), "repo-name/f.jsonl", a, "history")
	check := func(roots []string, want map[string]string) {
		t.Helper()
		got, err := st.NativeProjectBindings(ctx, roots)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	}
	dir := filepath.Join(primary, "repo-name")
	alt := filepath.Join(extra, "projects", "repo-name")
	check(nil, nil)
	check([]string{primary}, map[string]string{dir: a})
	check([]string{"", extra}, map[string]string{alt: b})
	check([]string{primary, extra, single}, map[string]string{dir: a, alt: b, single: b})
	// Distinct workspaces can have the same Claude slug. A later repeat
	// must not silently restore a conflicting directory.
	add("second", "claude", primary, "repo-name/other.jsonl", b, "filtered")
	add("repeat", "claude", primary, "repo-name/repeat.jsonl", a, "pending")
	check([]string{primary, extra}, map[string]string{alt: b})
	if got, err := st.NativeProjectBindingsForDiscovery(ctx, []string{primary, extra}); err != nil || !maps.Equal(got, map[string]string{dir: "", alt: b}) {
		t.Fatalf("ambiguous account was not explicitly blocked: %v, %v", got, err)
	}
	if _, err := st.db.Exec("UPDATE native_origins SET hidden=1 WHERE file_key='second'"); err != nil {
		t.Fatal(err)
	}
	check([]string{primary}, map[string]string{dir: a})
	if _, err := st.db.Exec("UPDATE native_messages SET status='withdrawn' WHERE root=?", primary); err != nil {
		t.Fatal(err)
	}
	check([]string{primary}, nil)
}

func TestNativeProjectBindingsRequireUsableOrigins(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	st := openNativeTestStore(t, base)
	root := filepath.Join(base, "projects")
	if err := os.MkdirAll(filepath.Join(base, "work", ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bad", "hidden", "partial", "withdrawn", "unassigned", "cleared", "failed", "nested", "fake", "subagent", "blank", "unknown"} {
		f := NativeFile{Key: name, RelativePath: filepath.Join(name, "file.jsonl"), Stamp: "ok"}
		m := NativeMessage{UID: name, Host: "claude", Root: root, Session: name, CWD: filepath.Join(base, "work"), Role: "user", Status: "history", TS: 1}
		switch name {
		case "bad":
			f.RelativePath = filepath.Join("..", "projects", "escape", "file.jsonl")
		case "partial":
			f.Stamp = "partial"
		case "withdrawn", "unassigned", "cleared", "unknown":
			m.Status = name
		case "nested":
			f.RelativePath = filepath.Join("repo", "session", "subagents", "agent.jsonl")
		case "fake":
			f.RelativePath = filepath.Join("repo", "artifacts", "projects", "slug", "agent.jsonl")
		case "subagent":
			m.Subagent = true
		case "blank":
			m.CWD = ""
		}
		if _, _, err := st.CommitNative(ctx, f, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec("UPDATE native_files SET failed=1 WHERE file_key='failed'; UPDATE native_origins SET hidden=1 WHERE file_key='hidden'"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.NativeProjectBindings(ctx, []string{root}); err != nil || len(got) != 0 {
		t.Fatalf("unexpected binding %v, %v", got, err)
	}
}

func TestNativeProjectBindingsResolveEachWorkingDirectory(t *testing.T) {
	base := t.TempDir()
	st := openNativeTestStore(t, base)
	account := filepath.Join(base, ".claude", "projects")
	folder := filepath.Join(account, "repo")
	repo := filepath.Join(base, "repo")
	sub := filepath.Join(repo, "pkg", "nested")
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	mkdir(filepath.Join(repo, ".git"))
	for i, dir := range []string{repo, filepath.Join(repo, "pkg"), sub, filepath.Join(repo, "docs"), filepath.Join(repo, "cmd")} {
		mkdir(dir)
		key := filepath.Base(dir)
		msg := NativeMessage{UID: key, Host: "claude", Root: account, Session: key, CWD: dir, Role: "assistant", TS: int64(i + 1), Status: "history"}
		f := NativeFile{Key: key, RelativePath: filepath.Join("repo", key+".jsonl"), Stamp: "ok"}
		if _, _, err := st.CommitNative(t.Context(), f, []NativeMessage{msg}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want map[string]string) {
		t.Helper()
		got, err := st.NativeProjectBindings(t.Context(), []string{account})
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	}
	want := map[string]string{folder: repo}
	check(want)
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if err := os.WriteFile(sub, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "docs"), sub); err == nil {
		check(nil)
		if err := os.Remove(sub); err != nil {
			t.Fatal(err)
		}
	}
	mkdir(sub)
	check(want)
	if err := os.WriteFile(filepath.Join(sub, ".git"), []byte("gitdir: separate-worktree"), 0600); err != nil {
		t.Fatal(err)
	}
	check(nil)
}

func TestNativeProjectBindingsWithoutHistoryAndCancellation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := &Store{db: db}
	roots := []string{filepath.Join(t.TempDir(), "projects")}
	if got, err := st.NativeProjectBindings(t.Context(), roots); err != nil || len(got) != 0 {
		t.Fatalf("empty %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := st.NativeProjectBindings(ctx, roots); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
