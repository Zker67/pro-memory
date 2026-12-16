package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
)

func sp(s string) *string { return &s }

func addProject(t *testing.T, svc *Service, root, key, realm string) {
	t.Helper()
	if err := svc.st.UpsertProject(project.Identity{Key: key, Name: key, Root: filepath.Join(root, key)}); err != nil {
		t.Fatal(err)
	}
	if realm != "" {
		if _, err := svc.UpdateProject(key, ProjectChange{Realm: realm, Status: "active", Role: RoleProject}); err != nil {
			t.Fatal(err)
		}
	}
}

func notesOf(t *testing.T, svc *Service, key string) string {
	t.Helper()
	doc, err := svc.Notes(key)
	if err != nil {
		t.Fatal(err)
	}
	return doc.Content
}

func TestEditFactMovesBetweenOwnersAndRefreshesBothNotes(t *testing.T) {
	svc, root := openTest(t)
	addProject(t, svc, root, "alpha", "")
	addProject(t, svc, root, "beta", "")
	if _, err := svc.AddFact("alpha", "decision", "", "alpha keeps its SQLite store"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddFact("beta", "fact", "", "beta already has a note"); err != nil {
		t.Fatal(err)
	}
	f, err := svc.AddFact("alpha", "pitfall", "ops", "run migrations before deploying")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notesOf(t, svc, "alpha"), "run migrations") {
		t.Fatal("precondition: the fact is in alpha's notes")
	}

	moved, err := svc.EditFact(f.ID, FactEdit{ProjectKey: sp("beta"), Content: sp("run DB migrations before deploying")})
	if err != nil {
		t.Fatal(err)
	}
	if moved.ProjectKey != "beta" || moved.ID == f.ID {
		t.Fatalf("moved: %+v", moved)
	}
	if strings.Contains(notesOf(t, svc, "alpha"), "run migrations") {
		t.Fatal("alpha's notes still hold the moved fact")
	}
	if !strings.Contains(notesOf(t, svc, "beta"), "run DB migrations") {
		t.Fatal("beta's notes miss the moved fact")
	}
	lin, err := svc.FactLineage(moved.ID)
	if err != nil || len(lin) != 2 || lin[0].ID != f.ID {
		t.Fatalf("lineage: %+v %v", lin, err)
	}

	// Move to the global profile with GlobalKey.
	g, err := svc.EditFact(moved.ID, FactEdit{ProjectKey: sp(GlobalKey)})
	if err != nil || g.Scope != "global" {
		t.Fatalf("to global: %+v %v", g, err)
	}
	if !strings.Contains(notesOf(t, svc, GlobalKey), "run DB migrations") {
		t.Fatal("global profile misses the moved fact")
	}

	// Typed errors surface through the facade.
	other, _ := svc.AddFact(GlobalKey, "fact", "", "prefer small commits")
	var dup ErrDuplicate
	if _, err := svc.EditFact(g.ID, FactEdit{Content: sp("Prefer small commits")}); !errors.As(err, &dup) || dup.ID != other.ID {
		t.Fatalf("duplicate: %v", err)
	}
	gone, _ := svc.AddFact(GlobalKey, "fact", "", "never force-push main")
	if _, err := svc.ForgetFact(gone.ID); err != nil {
		t.Fatal(err)
	}
	var tomb ErrTombstoned
	if _, err := svc.EditFact(g.ID, FactEdit{Content: sp("never force-push main")}); !errors.As(err, &tomb) || tomb.ID != gone.ID {
		t.Fatalf("tombstone: %v", err)
	}
	if _, err := svc.EditFact(g.ID, FactEdit{Content: sp("never force-push main"), OverrideTombstone: true}); err != nil {
		t.Fatalf("override: %v", err)
	}
	if _, err := svc.EditFact(f.ID, FactEdit{Content: sp("x")}); !errors.Is(err, ErrFactNotActive) {
		t.Fatalf("superseded: %v", err)
	}

	// The override made the forgotten text active again, so restoring the old row is a duplicate.
	if _, err := svc.RestoreFact(gone.ID); !errors.As(err, &dup) {
		t.Fatalf("restore of a re-added text should be a duplicate: %v", err)
	}
}

func TestBatchesQueryAndCountsThroughTheFacade(t *testing.T) {
	svc, root := openTest(t)
	ctx := context.Background()
	addProject(t, svc, root, "alpha", "home")
	addProject(t, svc, root, "beta", "work")
	_, _ = svc.AddFact("alpha", "fact", "", "alpha note stays")
	_, _ = svc.AddFact("beta", "fact", "", "beta note stays")
	// Notes are only re-rendered while their scope keeps an active fact (existing generator behavior).
	_, _ = svc.AddFact(GlobalKey, "fact", "", "global note stays")
	a, _ := svc.AddFact("alpha", "planned", "", "alpha plan to drop")
	b, _ := svc.AddFact("beta", "fact", "", "beta fact to drop")
	g, _ := svc.AddFact(GlobalKey, "preference", "", "global habit to drop")

	page, err := svc.QueryFacts(ctx, FactQuery{Projects: []string{GlobalKey, "alpha"}})
	if err != nil || page.Total != 4 {
		t.Fatalf("query: %+v %v", page, err)
	}
	if page, err = svc.QueryFacts(ctx, FactQuery{Realm: "work"}); err != nil || page.Total != 2 {
		t.Fatalf("realm query: %d %v", page.Total, err)
	}
	if _, err := svc.QueryFacts(ctx, FactQuery{Text: "x"}); err == nil || ExactQueryProblem("x") != "too_short" {
		t.Fatalf("one-letter text: %v", err)
	}

	forgot, err := svc.ForgetFacts([]string{a.ID, b.ID, g.ID})
	if err != nil || len(forgot) != 3 {
		t.Fatalf("forget batch: %v", err)
	}
	for key, text := range map[string]string{"alpha": "alpha plan", "beta": "beta fact", GlobalKey: "global habit"} {
		if strings.Contains(notesOf(t, svc, key), text) {
			t.Fatalf("%s notes still hold %q after the batch forget", key, text)
		}
	}
	counts, err := svc.NavCounts(ctx, FactQuery{})
	if err != nil || counts.All != 3 || counts.Trash != 3 || counts.ByProject["alpha"] != 1 {
		t.Fatalf("counts: %+v %v", counts, err)
	}
	trash, err := svc.QueryFacts(ctx, FactQuery{View: ViewTrash})
	if err != nil || trash.Total != 3 {
		t.Fatalf("trash: %+v %v", trash, err)
	}
	back, err := svc.RestoreFacts([]string{a.ID, b.ID, g.ID})
	if err != nil || len(back) != 3 {
		t.Fatalf("restore batch: %v", err)
	}
	if !strings.Contains(notesOf(t, svc, "beta"), "beta fact to drop") || !strings.Contains(notesOf(t, svc, GlobalKey), "global habit") {
		t.Fatal("restored facts must be back in the notes")
	}
	ver, err := svc.VerifyFacts([]string{a.ID, g.ID})
	if err != nil || len(ver) != 2 || ver[0].ExpiresAt <= time.Now().Unix() {
		t.Fatalf("verify batch: %+v %v", ver, err)
	}
	if _, err := svc.ForgetFacts([]string{a.ID, "mem_nope"}); err == nil {
		t.Fatal("a batch with an unknown id must fail")
	}
	if p, _ := svc.QueryFacts(ctx, FactQuery{Projects: []string{"alpha"}}); p.Total != 2 {
		t.Fatalf("failed batch must not forget anything, alpha has %d", p.Total)
	}
}

func TestDismissFindingUsesKindDefaults(t *testing.T) {
	svc, _ := openTest(t)
	f, _ := svc.AddFact(GlobalKey, "fact", "", strings.Repeat("超长条目", 70))
	rep, err := svc.Inspect(TidyScope{IncludeGlobal: true})
	if err != nil || len(rep.FormatIssues) != 1 {
		t.Fatalf("inspect: %+v %v", rep.FormatIssues, err)
	}
	fp := FindingFingerprint(FindingTooLong, []FactRef{rep.FormatIssues[0].Fact})
	if err := svc.DismissFinding(fp, FindingTooLong, 0); err != nil {
		t.Fatal(err)
	}
	lowFP := FindingFingerprint(FindingLowAdoption, []FactRef{{ID: f.ID, Content: f.Content}})
	if err := svc.DismissFinding(lowFP, FindingLowAdoption, 0); err != nil {
		t.Fatal(err)
	}
	act, err := svc.st.ActiveDismissals(time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if act[fp].Until != 0 {
		t.Fatalf("too_long defaults to for good, got until=%d", act[fp].Until)
	}
	if days := (act[lowFP].Until - time.Now().Unix()) / 86400; days < 89 || days > 90 {
		t.Fatalf("low adoption defaults to 90 days, got %d", days)
	}
	if rep, _ = svc.Inspect(TidyScope{IncludeGlobal: true}); len(rep.FormatIssues) != 0 || rep.Dismissed != 1 {
		t.Fatalf("dismissed finding still reported: %+v", rep)
	}
	if rep, _ = svc.Inspect(TidyScope{IncludeGlobal: true, IncludeDismissed: true}); len(rep.FormatIssues) != 1 {
		t.Fatal("IncludeDismissed must show it")
	}
	if err := svc.UndismissFinding(fp); err != nil {
		t.Fatal(err)
	}
	if rep, _ = svc.Inspect(TidyScope{IncludeGlobal: true}); len(rep.FormatIssues) != 1 {
		t.Fatal("undismissed finding must come back")
	}
}
