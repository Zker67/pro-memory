package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
	"github.com/Zker67/pro-memory/internal/tidy"
)

// captureStdout runs fn and returns what it printed.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// Drain concurrently: Windows pipes can fill before fn finishes writing
	// a help page or a long JSON response.
	done := make(chan struct{})
	var out []byte
	var readErr error
	go func() {
		defer close(done)
		defer r.Close()
		out, readErr = io.ReadAll(r)
	}()
	old := os.Stdout
	os.Stdout = w
	runErr := func() error {
		defer func() {
			os.Stdout = old
			_ = w.Close()
			<-done
		}()
		return fn()
	}()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(out), runErr
}

func TestCaptureStdoutLargeResponse(t *testing.T) {
	want := strings.Repeat("历史与原生记忆", 8192)
	got, err := captureStdout(t, func() error {
		_, err := io.WriteString(os.Stdout, want)
		return err
	})
	if err != nil || got != want {
		t.Fatalf("large CLI response was truncated: %d bytes, %v", len(got), err)
	}
}

func TestEditAndRestoreCommands(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	p := project.Identity{Key: "cli-proj", Name: "cli-proj", Root: home}
	if err := st.UpsertProject(p); err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: p.Key, Category: "fact", Content: "use go 1.27", Source: store.SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: p.Key, Category: "fact", Content: "use go 1.20", Source: store.SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ForgetMatchingFacts(gone.ID); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// Usage and nothing-to-edit errors.
	if err := cmdEdit(home, cfg, nil); err == nil {
		t.Fatal("edit without an id must fail")
	}
	if err := cmdEdit(home, cfg, []string{f.ID}); err == nil || !strings.Contains(err.Error(), "nothing to edit") {
		t.Fatalf("edit without changes: %v", err)
	}

	// Metadata edit in place, flags after the id, unique prefix.
	out, err := captureStdout(t, func() error { return cmdEdit(home, cfg, []string{f.ID[:10], "--category", "decision", "--tags", "go"}) })
	if err != nil || !strings.Contains(out, "Updated ["+f.ID+"]") {
		t.Fatalf("metadata edit: %q %v", out, err)
	}
	// New text supersedes.
	out, err = captureStdout(t, func() error { return cmdEdit(home, cfg, []string{"--content", "use go 1.27.1", f.ID}) })
	if err != nil || !strings.Contains(out, "superseding ["+f.ID+"]") {
		t.Fatalf("content edit: %q %v", out, err)
	}
	st, _ = store.Open(home, config.StateDBPath(home))
	old, _ := st.GetFact(f.ID)
	newID := old.SupersededBy
	st.Close()
	if old.Status != store.StatusSuperseded || newID == "" {
		t.Fatalf("old fact: %+v", old)
	}

	// Tombstone: refused with the id and the way out, then saved with --force.
	err = cmdEdit(home, cfg, []string{"--content", "use go 1.20", newID})
	var tomb store.ErrTombstoned
	if !errors.As(err, &tomb) || tomb.ID != gone.ID || !strings.Contains(err.Error(), "pro-memory restore "+gone.ID) {
		t.Fatalf("tombstoned edit: %v", err)
	}
	if err := cmdEdit(home, cfg, []string{"--force", "--content", "use go 1.20", newID}); err != nil {
		t.Fatalf("forced edit: %v", err)
	}
	// Restoring the forgotten row now collides with the active text.
	var dup store.ErrDuplicate
	if err := cmdRestore(home, cfg, []string{gone.ID}); !errors.As(err, &dup) {
		t.Fatalf("restore duplicate: %v", err)
	}
	if err := cmdRestore(home, cfg, []string{"mem_nope"}); err == nil {
		t.Fatal("restore of an unknown id must fail")
	}
	if err := cmdRestore(home, cfg, nil); err == nil {
		t.Fatal("restore without an id must fail")
	}

	// Move to global, then forget and restore it.
	if err := cmdEdit(home, cfg, []string{"--project", "global", "--content", "prefer go 1.27", f.ID}); err == nil {
		t.Fatal("editing a superseded fact must fail")
	}
	st, _ = store.Open(home, config.StateDBPath(home))
	page, _ := st.QueryFacts(t.Context(), store.FactQuery{Projects: []string{p.Key}})
	st.Close()
	if page.Total != 1 {
		t.Fatalf("expected one active fact, got %d", page.Total)
	}
	cur := page.Facts[0].ID
	if err := cmdEdit(home, cfg, []string{"--project", "global", cur}); err != nil {
		t.Fatalf("move to global: %v", err)
	}
	st, _ = store.Open(home, config.StateDBPath(home))
	g, _ := st.QueryFacts(t.Context(), store.FactQuery{Projects: []string{store.ScopeGlobal}})
	st.Close()
	if g.Total != 1 {
		t.Fatalf("expected the fact in the global profile, got %d", g.Total)
	}
	if err := cmdForget(home, cfg, []string{g.Facts[0].ID}); err != nil {
		t.Fatal(err)
	}
	out, err = captureStdout(t, func() error { return cmdRestore(home, cfg, []string{g.Facts[0].ID}) })
	if err != nil || !strings.Contains(out, "Restored ["+g.Facts[0].ID+"]") {
		t.Fatalf("restore: %q %v", out, err)
	}
	if err := cmdEdit(home, cfg, []string{"--project", "no-such-project", g.Facts[0].ID}); err == nil {
		t.Fatal("moving to an unknown project must fail")
	}
}

func TestTidyHygieneHidesDismissedFindings(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	long, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Content: strings.Repeat("超长", 130), Source: store.SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(testutil.ProjectDir(t, home))
	out, err := captureStdout(t, func() error { return cmdTidy(home, cfg, []string{"--hygiene", "--global"}) })
	if err != nil || !strings.Contains(out, long.ID) {
		t.Fatalf("hygiene before dismissing: %q %v", out, err)
	}
	fp := tidy.Fingerprint(tidy.KindTooLong, []tidy.FactRef{{ID: long.ID, Content: long.Content}})
	if err := st.DismissFinding(fp, tidy.KindTooLong, 0); err != nil {
		t.Fatal(err)
	}
	st.Close()
	out, err = captureStdout(t, func() error { return cmdTidy(home, cfg, []string{"--hygiene", "--global"}) })
	if err != nil || strings.Contains(out, long.ID) || !strings.Contains(out, "1 ignored findings hidden") {
		t.Fatalf("hygiene after dismissing: %q %v", out, err)
	}
	out, err = captureStdout(t, func() error { return cmdTidy(home, cfg, []string{"--hygiene", "--global", "--include-dismissed"}) })
	if err != nil || !strings.Contains(out, long.ID) {
		t.Fatalf("hygiene with --include-dismissed: %q %v", out, err)
	}
}
