package ops

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func profileFixture(t *testing.T) (*store.Store, config.Config, func() string) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, config.Default(), func() string {
		t.Helper()
		body, err := store.ReadMarkdown(store.GlobalProfilePath(home))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
}

func TestProfileCorrectionForgetRestoreAndDelayedRefresh(t *testing.T) {
	st, cfg, profile := profileFixture(t)
	old, err := AddFact(st, cfg, project.Identity{}, "preference", "", "Reply in French")
	if err != nil {
		t.Fatal(err)
	}
	const before = "# Global Profile\n- Keep this\n* [workflow] REPLY   IN FRENCH\n- Reply in French only for translations"
	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(st.HomeDir()), before, 30); err != nil {
		t.Fatal(err)
	}
	next := "Reply in Chinese"
	edit, err := EditFact(st, cfg, old.ID, store.FactPatch{Content: &next}, false)
	if err != nil || !edit.Superseded {
		t.Fatal(edit, err)
	}
	if got := profile(); got != strings.Replace(before, "* [workflow] REPLY   IN FRENCH", "- [preference] "+next, 1) {
		t.Fatal(got)
	}
	cfg.Limits.GlobalProfileMaxLines = 1
	gone, err := Forget(st, cfg, edit.Fact.ID)
	if err != nil || len(gone) != 1 {
		t.Fatal(gone, err)
	}
	if err := RefreshFactChanges(st, cfg, nil, []store.Fact{edit.Fact}); err != nil {
		t.Fatal(err)
	}
	if got := profile(); got != "# Global Profile\n- Keep this\n- Reply in French only for translations" {
		t.Fatalf("write after forget or budget loss: %s", got)
	}
	cfg = config.Default()
	if _, err := RestoreFact(st, cfg, edit.Fact.ID); err != nil {
		t.Fatal(err)
	}
	if err := RefreshFactChanges(st, cfg, gone, nil); err != nil {
		t.Fatal(err)
	}
	if got := profile(); strings.Count(got, next) != 1 {
		t.Fatalf("delayed forget removed a restored entry: %s", got)
	}
}

func TestForgetAndVerifyTreatPrefixLiterally(t *testing.T) {
	st, cfg, _ := profileFixture(t)
	for _, id := range []string{"mem_a_one", "mem_a_two", "memXa_three", "mem%b", "memab"} {
		if _, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Content: id, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		prefix string
		count  int
	}{{"%", 0}, {"mem_a_", 2}, {"mem%", 1}, {"memX", 1}, {"memab", 1}} {
		verified, err := Verify(st, cfg, tc.prefix, 5)
		if err != nil || len(verified) != tc.count {
			t.Fatalf("verify %q matched %v, want %d: %v", tc.prefix, verified, tc.count, err)
		}
		gone, err := Forget(st, cfg, tc.prefix)
		if err != nil || len(gone) != tc.count {
			t.Fatalf("%q matched %v, want %d: %v", tc.prefix, gone, tc.count, err)
		}
		for _, f := range gone {
			if !strings.HasPrefix(f.ID, tc.prefix) {
				t.Fatalf("%q matched %q", tc.prefix, f.ID)
			}
		}
	}
}

func TestProfileWritesStayInScope(t *testing.T) {
	st, cfg, profile := profileFixture(t)
	global, err := AddFact(st, cfg, project.Identity{}, "preference", "", "Default Chinese")
	if err != nil {
		t.Fatal(err)
	}
	p := project.Resolve(testutil.TempProject(t))
	local, err := AddFact(st, cfg, p, "preference", "", "English for this project")
	if err != nil {
		t.Fatal(err)
	}
	before := profile()
	if _, err := AddFact(st, cfg, project.Identity{Root: p.Root}, "fact", "", "missing project"); err == nil {
		t.Fatal("missing project key wrote globally")
	}
	if _, err := AddFact(st, cfg, project.Identity{}, "fact]\n- fake", "", "wrong category"); err == nil {
		t.Fatal("invalid category inserted another profile line")
	}
	if _, err := MergeFacts(st, cfg, local.ID, local.Content, []string{global.ID}); err == nil {
		t.Fatal("a project exception retired the global default")
	}
	if got, err := st.GetFact(global.ID); err != nil || got.Status != store.StatusActive || profile() != before {
		t.Fatalf("global default changed: %+v %v", got, err)
	}
}

func TestConcurrentProfileRefresh(t *testing.T) {
	st, cfg, profile := profileFixture(t)
	other, err := store.Open(st.HomeDir(), config.StateDBPath(st.HomeDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		fact, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Content: fmt.Sprintf("rule %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		db := []*store.Store{st, other}[i%2]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := RefreshFactChanges(db, cfg, nil, []store.Fact{fact}); err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := profile(); strings.Count(got, "- rule ") != 8 {
		t.Fatalf("lost concurrent update: %s", got)
	}
}
