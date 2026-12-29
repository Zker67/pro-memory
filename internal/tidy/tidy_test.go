package tidy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

type fixture struct {
	home    string
	st      *store.Store
	proj    project.Identity
	cluster []string
	expired string
	noisy   string
	long    string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	root := filepath.Join(home, "repo")
	_ = os.MkdirAll(root, 0o755)
	proj := project.Identity{Key: "repo-1", Name: "repo", Root: root}
	_ = st.UpsertProject(proj)

	fx := fixture{home: home, st: st, proj: proj}
	add := func(f store.Fact) store.Fact {
		f.Scope, f.ProjectKey = store.ScopeProject, proj.Key
		out, err := st.AddFact(f)
		if err != nil {
			t.Fatalf("add: %v", err)
		}
		return out
	}
	for _, c := range []string{
		"Deploy the app behind Caddy reverse proxy on the VPS",
		"Deploy app behind the Caddy reverse proxy on VPS",
	} {
		fx.cluster = append(fx.cluster, add(store.Fact{Category: "decision", Content: c}).ID)
	}
	fx.expired = add(store.Fact{Category: "planned", Content: "Migrate CI to GitHub Actions", ExpiresAt: time.Now().Unix() - 60}).ID
	fx.noisy = add(store.Fact{Category: "fact", Content: "Frontend uses pnpm workspaces"}).ID
	for i := 0; i < 5; i++ {
		_, _, _ = st.RecordRecallAttribution([]string{fx.noisy}, nil)
	}
	fx.long = add(store.Fact{Category: "fact", Content: strings.Repeat("很长的说明", 60)}).ID
	add(store.Fact{Category: "pitfall", Content: "SQLite busy_timeout must be set for parallel hooks"})
	return fx
}

func TestInspectFindsAllCategoriesFast(t *testing.T) {
	fx := newFixture(t)
	rep, err := Inspect(fx.st, Options{ProjectKeys: []string{fx.proj.Key}})
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if len(rep.NearDuplicates) != 1 || len(rep.NearDuplicates[0].Facts) != 2 {
		t.Fatalf("expected 1 near-duplicate cluster of 2, got %+v", rep.NearDuplicates)
	}
	if len(rep.ExpiredPlanned) != 1 || rep.ExpiredPlanned[0].ID != fx.expired {
		t.Fatalf("expected expired planned fact, got %+v", rep.ExpiredPlanned)
	}
	if len(rep.LowAdoption) != 1 || rep.LowAdoption[0].ID != fx.noisy {
		t.Fatalf("expected low-adoption fact, got %+v", rep.LowAdoption)
	}
	if len(rep.FormatIssues) != 1 || rep.FormatIssues[0].Fact.ID != fx.long {
		t.Fatalf("expected one too_long issue, got %+v", rep.FormatIssues)
	}

	// 200 distinct facts stay well under the latency budget.
	for i := 0; i < 200; i++ {
		_, _ = fx.st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: "perf", Content: fmt.Sprintf("service-%03d listens on port %d with handler module%03d", i, 9000+i, i*7)})
	}
	started := time.Now()
	perf, err := Inspect(fx.st, Options{ProjectKeys: []string{"perf"}})
	if err != nil || perf.ActiveFacts != 200 {
		t.Fatalf("perf inspect: %v (%d)", err, perf.ActiveFacts)
	}
	if el := time.Since(started); el > 200*time.Millisecond {
		t.Fatalf("hygiene on 200 facts too slow: %v", el)
	}
	t.Logf("[hygiene] 200 facts in %v, clusters=%d", time.Since(started), len(perf.NearDuplicates))
}

func newTidyServer(t *testing.T, content func() string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content()}}}})
	}))
}

func tidyConfig(t *testing.T, home, url string) config.Config {
	cfg := config.Default()
	cfg.LLM.BaseURL = url
	cfg.LLM.Model = "mock-model"
	if err := config.SaveAPIKey(home, "mock-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}
	return cfg
}

func TestTidyPlanDryRunAndApply(t *testing.T) {
	fx := newFixture(t)
	notesPath, _ := store.ResolveProjectNotesPath(fx.home, fx.proj)
	_, _, _ = fx.st.WriteProjectNotesWithBytes(fx.proj, "# Notes\n- Deploy the app behind Caddy reverse proxy on the VPS\n- Migrate CI to GitHub Actions", 40, 4096)

	reply := fmt.Sprintf(`<think>ok</think>{"merges":[{"ids":[%q,%q],"replacement":"App is deployed behind Caddy reverse proxy on the VPS"}],"retire":[{"id":%q,"reason":"done"}],"project_notes_md":"# Notes\n- App is deployed behind Caddy reverse proxy on the VPS"}`,
		fx.cluster[0], fx.cluster[1], fx.expired)
	srv := newTidyServer(t, func() string { return reply })
	defer srv.Close()
	cfg := tidyConfig(t, fx.home, srv.URL)

	rep, _ := Inspect(fx.st, Options{ProjectKeys: []string{fx.proj.Key}})
	notesMD, _ := store.ReadMarkdown(notesPath)
	target := Target{Project: fx.proj, NotesMD: notesMD}
	p, err := Plan(context.Background(), fx.home, cfg, rep, target)
	if err != nil || len(p.Merges) != 1 || len(p.Retire) != 1 {
		t.Fatalf("plan: %+v err=%v", p, err)
	}
	// Planning alone writes nothing.
	if active, _ := fx.st.ListFacts(store.ScopeProject, fx.proj.Key, store.StatusActive, 50); len(active) != 6 {
		t.Fatalf("plan must not write, active=%d", len(active))
	}

	res, err := Apply(fx.st, cfg, rep, p, target)
	if err != nil || res.Merged != 1 || res.Superseded != 2 || res.Retired != 1 || !res.NotesUpdated {
		t.Fatalf("apply: %+v err=%v", res, err)
	}
	for _, id := range append(fx.cluster, fx.expired) {
		f, err := fx.st.GetFact(id)
		if err != nil || f.Status != store.StatusSuperseded {
			t.Fatalf("expected %s superseded (kept for history), got %+v err=%v", id, f.Status, err)
		}
	}
	notes, _ := store.ReadMarkdown(notesPath)
	if !strings.Contains(notes, "App is deployed") {
		t.Fatalf("notes not refreshed: %q", notes)
	}
	snaps, _ := filepath.Glob(filepath.Join(store.SnapshotsDir(fx.home), "*"))
	if len(snaps) == 0 {
		t.Fatalf("expected a notes snapshot before rewrite")
	}
}

func TestTidyPreservesCuratedGlobalProfile(t *testing.T) {
	fx := newFixture(t)
	add := func(text string) FactRef {
		t.Helper()
		f, err := fx.st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "preference", Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return ref(f)
	}
	a, b := add("old wording A"), add("old wording B")
	kept, dup := add("keep original"), add("duplicate")
	retired, stale := add("old rule with a qualifier"), add("unchanged since planning")
	if err := fx.st.SupersedeFact(stale.ID, ""); err != nil {
		t.Fatal(err)
	}
	const want = "# Global Profile\n- custom first\n- keep original\n- unchanged since planning\n- custom last"
	path := store.GlobalProfilePath(fx.home)
	initial := strings.Replace(want, "- keep original", "- old wording A\n- old wording B\n- keep original\n- duplicate\n- [preference] old rule with a qualifier", 1)
	if _, err := store.WriteBoundedMarkdown(path, initial, 24); err != nil {
		t.Fatal(err)
	}
	retired.Content = "old rule…"
	rep := Report{IncludeGlobal: true, NearDuplicates: []DuplicateCluster{{Facts: []FactRef{a, b}}, {Facts: []FactRef{kept, dup}}}, LowAdoption: []FactRef{retired, stale}}
	p := Proposal{
		Merges: []MergeProposal{{IDs: []string{a.ID, b.ID}, Replacement: "new wording"}, {IDs: []string{kept.ID, dup.ID}, Replacement: kept.Content}},
		Retire: []RetireProposal{{ID: retired.ID}, {ID: stale.ID}},
	}
	res, err := Apply(fx.st, config.Default(), rep, p, Target{})
	if err != nil || res.Superseded != 3 || res.Retired != 1 {
		t.Fatalf("apply: %+v err=%v", res, err)
	}
	if got, err := store.ReadMarkdown(path); err != nil || got != want {
		t.Fatalf("profile=%q err=%v", got, err)
	}
	if snaps, err := store.ListSnapshots(fx.home, "global-profile"); err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots=%v err=%v", snaps, err)
	}
	active, err := fx.st.ListFacts(store.ScopeGlobal, "", store.StatusActive, 10)
	if err != nil || len(active) != 2 || (active[0].Content != "new wording" && active[1].Content != "new wording") {
		t.Fatalf("dynamic facts=%v err=%v", active, err)
	}
}

func TestTidyRejectsHallucinatedIDsWithoutWriting(t *testing.T) {
	fx := newFixture(t)
	srv := newTidyServer(t, func() string {
		return fmt.Sprintf(`{"merges":[{"ids":[%q,"mem_made_up"],"replacement":"x y z"}],"retire":[]}`, fx.cluster[0])
	})
	defer srv.Close()
	cfg := tidyConfig(t, fx.home, srv.URL)
	rep, _ := Inspect(fx.st, Options{ProjectKeys: []string{fx.proj.Key}})
	if _, err := Plan(context.Background(), fx.home, cfg, rep, Target{}); err == nil || !strings.Contains(err.Error(), "unknown id") {
		t.Fatalf("expected hallucinated id rejection, got %v", err)
	}
	// A non-candidate (healthy) fact may not be retired either.
	healthy, _ := fx.st.ListFacts(store.ScopeProject, fx.proj.Key, store.StatusActive, 50)
	var healthyID string
	for _, f := range healthy {
		if f.Category == "pitfall" {
			healthyID = f.ID
		}
	}
	srv2 := newTidyServer(t, func() string { return fmt.Sprintf(`{"merges":[],"retire":[{"id":%q}]}`, healthyID) })
	defer srv2.Close()
	cfg.LLM.BaseURL = srv2.URL
	if _, err := Plan(context.Background(), fx.home, cfg, rep, Target{}); err == nil {
		t.Fatalf("expected rejection when retiring a non-candidate fact")
	}
	if active, _ := fx.st.ListFacts(store.ScopeProject, fx.proj.Key, store.StatusActive, 50); len(active) != 6 {
		t.Fatalf("rejected plans must not write, active=%d", len(active))
	}
}
