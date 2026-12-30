package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
)

type fixture struct {
	t  *testing.T
	st *Store
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &fixture{t: t, st: st}
}

func (f *fixture) project(key, realm string) {
	f.t.Helper()
	if err := f.st.UpsertProject(project.Identity{Key: key, Name: key, Root: filepath.Join(f.st.HomeDir(), key)}); err != nil {
		f.t.Fatal(err)
	}
	if realm != "" {
		if _, err := f.st.db.Exec(`UPDATE projects SET realm = ? WHERE project_key = ?`, realm, key); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) fact(key, category, content string, set string, args ...any) Fact {
	f.t.Helper()
	scope := ScopeProject
	if key == "" {
		scope = ScopeGlobal
	}
	added, err := f.st.AddFact(Fact{Scope: scope, ProjectKey: key, Category: category, Content: content, Source: SourceManual})
	if err != nil {
		f.t.Fatal(err)
	}
	if set != "" {
		if _, err := f.st.db.Exec(`UPDATE facts SET `+set+` WHERE id = ?`, append(args, added.ID)...); err != nil {
			f.t.Fatal(err)
		}
	}
	got, err := f.st.GetFact(added.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func ids(facts []Fact) string {
	var out []string
	for _, f := range facts {
		out = append(out, f.Content)
	}
	return strings.Join(out, "|")
}

func TestQueryFactsViewsFiltersSortsAndPages(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	fx.project("alpha", "personal")
	fx.project("beta", "work")
	now := time.Now().Unix()
	g := fx.fact("", "preference", "global prefers tabs", "updated_at = ?", now-50)
	a1 := fx.fact("alpha", "decision", "alpha uses SQLite on port 5432", "updated_at = ?, created_at = ?, recalled_count = 10, used_count = 0, last_recalled_at = ?", now-40, now-400, now-5)
	a2 := fx.fact("alpha", "planned", "alpha ships beta next week", "updated_at = ?, created_at = ?, expires_at = ?, recalled_count = 4, used_count = 2", now-30, now-300, now-10)
	b1 := fx.fact("beta", "pitfall", "beta build breaks on 100% CPU", "updated_at = ?, created_at = ?, verified_at = ?", now-20, now-200, now-60)
	gone := fx.fact("alpha", "fact", "alpha old forgotten note", "created_at = 1")
	if _, err := fx.st.ForgetMatchingFacts(gone.ID); err != nil {
		t.Fatal(err)
	}
	old := fx.fact("beta", "fact", "beta ancient forgotten note", "created_at = 2")
	if _, err := fx.st.ForgetMatchingFacts(old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.db.Exec(`UPDATE facts SET deleted_at = ? WHERE id = ?`, now-400*86400, old.ID); err != nil {
		t.Fatal(err)
	}

	run := func(q FactQuery) FactPage {
		t.Helper()
		q.Now = now
		p, err := fx.st.QueryFacts(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return p
	}
	cases := []struct {
		name string
		q    FactQuery
		want string
	}{
		{"all newest first", FactQuery{}, ids([]Fact{b1, a2, a1, g})},
		{"recall same as all", FactQuery{View: ViewRecall}, ids([]Fact{b1, a2, a1, g})},
		{"trash within window", FactQuery{View: ViewTrash, TombstoneDays: 180}, ids([]Fact{gone})},
		{"trash without window", FactQuery{View: ViewTrash, Sort: SortCreated, Asc: true}, "alpha old forgotten note|beta ancient forgotten note"},
		{"one project", FactQuery{Projects: []string{"alpha"}}, ids([]Fact{a2, a1})},
		{"project plus global", FactQuery{Projects: []string{"alpha", ScopeGlobal}}, ids([]Fact{a2, a1, g})},
		{"global only", FactQuery{Projects: []string{ScopeGlobal}}, ids([]Fact{g})},
		{"realm", FactQuery{Realm: "work"}, ids([]Fact{b1})},
		{"realm keeps global when asked", FactQuery{Realm: "Work", Projects: []string{ScopeGlobal, "beta"}}, ids([]Fact{b1, g})},
		{"categories", FactQuery{Categories: []string{"decision", "pitfall"}}, ids([]Fact{b1, a1})},
		{"expired", FactQuery{Flags: []string{FlagExpired}}, ids([]Fact{a2})},
		{"low adoption", FactQuery{Flags: []string{FlagLowAdoption}}, ids([]Fact{a1})},
		{"never recalled", FactQuery{Flags: []string{FlagNeverRecalled}}, ids([]Fact{b1, g})},
		{"verified recently", FactQuery{Flags: []string{FlagVerifiedRecently}}, ids([]Fact{b1})},
		{"flags AND", FactQuery{Flags: []string{FlagNeverRecalled, FlagVerifiedRecently}}, ids([]Fact{b1})},
		{"literal text with LIKE wildcard", FactQuery{Text: "100%"}, ids([]Fact{b1})},
		{"text case-insensitive", FactQuery{Text: "sqlite"}, ids([]Fact{a1})},
		{"text matches tags or id", FactQuery{Text: a1.ID[:8]}, ""}, // checked below
		{"sort created asc", FactQuery{Sort: SortCreated, Asc: true}, ids([]Fact{a1, a2, b1, g})},
		{"sort recalled", FactQuery{Sort: SortRecalled, Projects: []string{"alpha"}}, ids([]Fact{a1, a2})},
		{"sort used", FactQuery{Sort: SortUsed, Projects: []string{"alpha"}}, ids([]Fact{a2, a1})},
		{"sort adoption", FactQuery{Sort: SortAdoption, Projects: []string{"alpha"}}, ids([]Fact{a2, a1})},
		{"sort length asc", FactQuery{Sort: SortLength, Asc: true, Projects: []string{"alpha"}}, ids([]Fact{a2, a1})},
	}
	for _, c := range cases {
		if c.name == "text matches tags or id" {
			continue
		}
		if got := ids(run(c.q).Facts); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
	// Text against the id: the id ranks first under relevance.
	p := run(FactQuery{Text: a1.ID})
	if len(p.Facts) != 1 || p.Facts[0].ID != a1.ID {
		t.Fatalf("id text: %+v", p.Facts)
	}
	// Paging.
	p = run(FactQuery{Limit: 3})
	if p.Total != 4 || len(p.Facts) != 3 || !p.HasMore {
		t.Fatalf("page 1: total=%d len=%d more=%v", p.Total, len(p.Facts), p.HasMore)
	}
	p = run(FactQuery{Limit: 3, Offset: 3})
	if len(p.Facts) != 1 || p.HasMore || p.Facts[0].ID != g.ID {
		t.Fatalf("page 2: %+v more=%v", p.Facts, p.HasMore)
	}
	p = run(FactQuery{Offset: 99})
	if p.Total != 4 || len(p.Facts) != 0 || p.HasMore {
		t.Fatalf("offset past end: %+v", p)
	}
	// Errors.
	for _, q := range []FactQuery{{View: "nope"}, {Sort: "drop table"}, {Flags: []string{"nope"}}, {Sort: SortRelevance}} {
		if _, err := fx.st.QueryFacts(ctx, q); err == nil {
			t.Errorf("expected error for %+v", q)
		}
	}
	if _, err := fx.st.QueryFacts(ctx, FactQuery{Text: "a"}); !errors.Is(err, ErrExactQueryTooShort) {
		t.Errorf("one-letter text: %v", err)
	}
	// Empty store.
	empty := newFixture(t)
	if p, err := empty.st.QueryFacts(ctx, FactQuery{}); err != nil || p.Total != 0 || p.Facts != nil {
		t.Fatalf("empty store: %+v %v", p, err)
	}

	// Counts agree with QueryFacts totals.
	counts, err := fx.st.CountFacts(ctx, FactQuery{TombstoneDays: 180, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if counts.All != 4 || counts.Recall != 4 || counts.Trash != 1 || counts.Expired != 1 || counts.LowAdoption != 1 {
		t.Fatalf("counts: %+v", counts)
	}
	if counts.ByProject["alpha"] != 2 || counts.ByProject["beta"] != 1 || counts.ByProject[ScopeGlobal] != 1 {
		t.Fatalf("by project: %+v", counts.ByProject)
	}
	if counts.ByCategory["planned"] != 1 || counts.ByCategory["preference"] != 1 {
		t.Fatalf("by category: %+v", counts.ByCategory)
	}
	scoped, err := fx.st.CountFacts(ctx, FactQuery{Projects: []string{"alpha"}, View: ViewTrash, TombstoneDays: 180, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if scoped.All != run(FactQuery{Projects: []string{"alpha"}}).Total || scoped.Trash != 1 {
		t.Fatalf("scoped counts: %+v", scoped)
	}
	// ByProject follows the view but ignores the project filter.
	if scoped.ByProject["alpha"] != 1 || scoped.ByProject["beta"] != 0 || len(scoped.ByCategory) != 1 {
		t.Fatalf("trash by project/category: %+v %+v", scoped.ByProject, scoped.ByCategory)
	}
	realm, err := fx.st.CountFacts(ctx, FactQuery{Realm: "personal", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if realm.All != 2 || realm.ByProject["beta"] != 0 || realm.ByProject[ScopeGlobal] != 1 {
		t.Fatalf("realm counts: %+v", realm)
	}
}

func str(s string) *string { return &s }

func TestEditFactInPlaceSupersedeMoveAndConflicts(t *testing.T) {
	fx := newFixture(t)
	fx.project("alpha", "")
	fx.project("beta", "")
	o := EditOptions{PlannedTTLDays: 30, TombstoneDays: 180}
	f := fx.fact("alpha", "fact", "deploy with make release", "recalled_count = 7, used_count = 3, last_recalled_at = 111, verified_at = 222")

	// Metadata only: same row, updated in place; planned gains a TTL.
	res, err := fx.st.EditFact(f.ID, FactPatch{Category: str("planned"), Tags: str(" #ops, deploy ,ops")}, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Superseded || res.Fact.ID != f.ID || res.Fact.Category != "planned" || res.Fact.Tags != "ops,deploy" || res.Fact.ExpiresAt == 0 {
		t.Fatalf("in-place edit: %+v", res)
	}
	if got, _ := fx.st.GetFact(f.ID); got.Status != StatusActive || got.Category != "planned" || got.ExpiresAt == 0 {
		t.Fatalf("stored in place: %+v", got)
	}
	// Leaving planned drops the TTL.
	res, err = fx.st.EditFact(f.ID, FactPatch{Category: str("decision")}, o)
	if err != nil || res.Fact.ExpiresAt != 0 {
		t.Fatalf("leave planned: %+v %v", res, err)
	}
	// No change at all.
	res, err = fx.st.EditFact(f.ID, FactPatch{Category: str("decision")}, o)
	if err != nil || res.Changed {
		t.Fatalf("no-op edit: %+v %v", res, err)
	}

	// New text: new row supersedes the old one and carries the counters.
	res, err = fx.st.EditFact(f.ID, FactPatch{Content: str("deploy with make release-all")}, o)
	if err != nil {
		t.Fatal(err)
	}
	nf := res.Fact
	if !res.Superseded || nf.ID == f.ID || nf.Source != SourceManualEdit || nf.RecalledCount != 7 || nf.UsedCount != 3 ||
		nf.LastRecalledAt != 111 || nf.VerifiedAt != 222 || nf.Category != "decision" || nf.Tags != "ops,deploy" {
		t.Fatalf("superseding edit: %+v", nf)
	}
	if old, _ := fx.st.GetFact(f.ID); old.Status != StatusSuperseded || old.SupersededBy != nf.ID {
		t.Fatalf("old row: %+v", old)
	}
	if stored, _ := fx.st.GetFact(nf.ID); stored.RecalledCount != 7 || stored.Content != "deploy with make release-all" {
		t.Fatalf("new row stored: %+v", stored)
	}
	// Editing the superseded row (a concurrent second edit) fails.
	if _, err := fx.st.EditFact(f.ID, FactPatch{Content: str("other")}, o); !errors.Is(err, ErrFactNotActive) {
		t.Fatalf("edit superseded row: %v", err)
	}

	// Move to another project, then to global.
	res, err = fx.st.EditFact(nf.ID, FactPatch{Scope: str(ScopeProject), ProjectKey: str("beta")}, o)
	if err != nil || !res.Superseded || res.Fact.ProjectKey != "beta" || res.Fact.Scope != ScopeProject {
		t.Fatalf("move to beta: %+v %v", res, err)
	}
	res, err = fx.st.EditFact(res.Fact.ID, FactPatch{Scope: str(ScopeGlobal)}, o)
	if err != nil || res.Fact.Scope != ScopeGlobal || res.Fact.ProjectKey != "" {
		t.Fatalf("move to global: %+v %v", res, err)
	}
	moved := res.Fact
	if _, err := fx.st.EditFact(moved.ID, FactPatch{Scope: str(ScopeProject), ProjectKey: str("nope")}, o); err == nil {
		t.Fatal("moving to an unregistered project must fail")
	}

	// Duplicate in the target scope.
	other := fx.fact("", "fact", "use pnpm not npm", "")
	var dup ErrDuplicate
	if _, err := fx.st.EditFact(moved.ID, FactPatch{Content: str("  USE pnpm not npm ")}, o); !errors.As(err, &dup) || dup.ID != other.ID {
		t.Fatalf("duplicate: %v", err)
	}
	// Tombstone in the target scope; override clears it.
	gone := fx.fact("", "fact", "never use yarn", "")
	if _, err := fx.st.ForgetMatchingFacts(gone.ID); err != nil {
		t.Fatal(err)
	}
	var tomb ErrTombstoned
	if _, err := fx.st.EditFact(moved.ID, FactPatch{Content: str("Never use  yarn")}, o); !errors.As(err, &tomb) || tomb.ID != gone.ID {
		t.Fatalf("tombstone: %v", err)
	}
	o.OverrideTombstone = true
	res, err = fx.st.EditFact(moved.ID, FactPatch{Content: str("Never use  yarn")}, o)
	if err != nil || !res.Superseded {
		t.Fatalf("override tombstone: %+v %v", res, err)
	}
	if _, found := fx.st.FindMatchingTombstone(ScopeGlobal, "", "never use yarn", 180); found {
		t.Fatal("tombstone should be cleared after override")
	}
	o.OverrideTombstone = false

	// Validation.
	for name, p := range map[string]FactPatch{
		"empty":    {Content: str("   ")},
		"too long": {Content: str(strings.Repeat("长", MaxFactRunes+1))},
		"category": {Category: str("gossip")},
		"scope":    {Scope: str("team")},
	} {
		if _, err := fx.st.EditFact(res.Fact.ID, p, o); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := fx.st.EditFact("mem_missing", FactPatch{Content: str("x")}, o); err == nil {
		t.Error("missing fact: expected an error")
	}
	// An existing over-long fact can still change its metadata.
	long := fx.fact("alpha", "fact", strings.Repeat("长", MaxFactRunes+20), "")
	if _, err := fx.st.EditFact(long.ID, FactPatch{Tags: str("x")}, o); err != nil {
		t.Fatalf("metadata edit of a long fact: %v", err)
	}
}

func TestRestoreLineageAndBatches(t *testing.T) {
	fx := newFixture(t)
	fx.project("alpha", "")
	o := EditOptions{TombstoneDays: 180}

	// Restore.
	f := fx.fact("alpha", "fact", "cache lives in redis", "")
	if _, err := fx.st.ForgetMatchingFacts(f.ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.ClearTombstones(ScopeProject, "alpha", f.Content); err != nil { // as a manual re-add would
		t.Fatal(err)
	}
	r, err := fx.st.RestoreFact(f.ID)
	if err != nil || r.Status != StatusActive || r.DeletedAt != 0 {
		t.Fatalf("restore: %+v %v", r, err)
	}
	var hash string
	_ = fx.st.db.QueryRow(`SELECT content_hash FROM facts WHERE id = ?`, f.ID).Scan(&hash)
	if hash != NormalizeContentHash(f.Content) {
		t.Fatalf("content_hash not re-armed: %q", hash)
	}
	if _, err := fx.st.RestoreFact(f.ID); !errors.Is(err, ErrFactNotDeleted) {
		t.Fatalf("restore active: %v", err)
	}
	// Past the tombstone window it still restores.
	if _, err := fx.st.ForgetMatchingFacts(f.ID); err != nil {
		t.Fatal(err)
	}
	_, _ = fx.st.db.Exec(`UPDATE facts SET deleted_at = 1 WHERE id = ?`, f.ID)
	if _, err := fx.st.RestoreFact(f.ID); err != nil {
		t.Fatalf("restore old tombstone: %v", err)
	}
	// Duplicate conflict.
	if _, err := fx.st.ForgetMatchingFacts(f.ID); err != nil {
		t.Fatal(err)
	}
	again, err := fx.st.AddFact(Fact{Scope: ScopeProject, ProjectKey: "alpha", Content: "cache lives in redis", Source: SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	var dup ErrDuplicate
	if _, err := fx.st.RestoreFact(f.ID); !errors.As(err, &dup) || dup.ID != again.ID {
		t.Fatalf("restore duplicate: %v", err)
	}

	// Lineage: three generations plus a merge fan-in.
	v1 := fx.fact("alpha", "fact", "v1 text", "created_at = 100")
	r2, err := fx.st.EditFact(v1.ID, FactPatch{Content: str("v2 text")}, o)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fx.st.db.Exec(`UPDATE facts SET created_at = 200 WHERE id = ?`, r2.Fact.ID)
	r3, err := fx.st.EditFact(r2.Fact.ID, FactPatch{Content: str("v3 text")}, o)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fx.st.db.Exec(`UPDATE facts SET created_at = 300 WHERE id = ?`, r3.Fact.ID)
	side := fx.fact("alpha", "fact", "merged sibling", "created_at = 150")
	if err := fx.st.SupersedeFact(side.ID, r3.Fact.ID); err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{v1.ID, r2.Fact.ID, r3.Fact.ID, side.ID} {
		lin, err := fx.st.FactLineage(start)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(lin); got != "v1 text|merged sibling|v2 text|v3 text" {
			t.Fatalf("lineage from %s: %s", start, got)
		}
	}
	// A corrupted cycle terminates.
	c1 := fx.fact("alpha", "fact", "cycle one", "")
	c2 := fx.fact("alpha", "fact", "cycle two", "")
	_, _ = fx.st.db.Exec(`UPDATE facts SET status = 'superseded', superseded_by = ? WHERE id = ?`, c2.ID, c1.ID)
	_, _ = fx.st.db.Exec(`UPDATE facts SET status = 'superseded', superseded_by = ? WHERE id = ?`, c1.ID, c2.ID)
	lin, err := fx.st.FactLineage(c1.ID)
	if err != nil || len(lin) != 2 {
		t.Fatalf("cycle lineage: %d %v", len(lin), err)
	}
	if _, err := fx.st.FactLineage("mem_missing"); err == nil {
		t.Fatal("missing lineage: expected an error")
	}

	// Batches are all-or-nothing.
	b1 := fx.fact("alpha", "planned", "batch one", "expires_at = 5")
	b2 := fx.fact("", "fact", "batch two", "")
	if _, err := fx.st.ForgetFactsByID([]string{b1.ID, "mem_missing"}); err == nil {
		t.Fatal("batch with a missing id must fail")
	}
	if got, _ := fx.st.GetFact(b1.ID); got.Status != StatusActive {
		t.Fatalf("failed batch must roll back, got %s", got.Status)
	}
	if _, err := fx.st.ForgetFactsByID([]string{b1.ID[:6]}); err == nil {
		t.Fatal("batches take full ids only")
	}
	ver, err := fx.st.VerifyFactsByID([]string{b1.ID, b2.ID, b1.ID}, 30)
	if err != nil || len(ver) != 2 || ver[0].ExpiresAt <= time.Now().Unix() || ver[1].VerifiedAt == 0 {
		t.Fatalf("verify batch: %+v %v", ver, err)
	}
	forgot, err := fx.st.ForgetFactsByID([]string{b1.ID, b2.ID})
	if err != nil || len(forgot) != 2 || forgot[0].Status != StatusDeleted {
		t.Fatalf("forget batch: %+v %v", forgot, err)
	}
	if _, err := fx.st.VerifyFactsByID([]string{b1.ID}, 30); !errors.Is(err, ErrFactNotActive) {
		t.Fatalf("verify deleted: %v", err)
	}
	back, err := fx.st.RestoreFactsByID([]string{b1.ID, b2.ID})
	if err != nil || len(back) != 2 {
		t.Fatalf("restore batch: %+v %v", back, err)
	}
	if _, err := fx.st.RestoreFactsByID(nil); err == nil {
		t.Fatal("empty batch must fail")
	}

	// ResolveFactID.
	if id, err := fx.st.ResolveFactID(b1.ID[:len(b1.ID)-2], ""); err != nil || id != b1.ID {
		t.Fatalf("resolve prefix: %q %v", id, err)
	}
	if _, err := fx.st.ResolveFactID("mem_", ""); err == nil {
		t.Fatal("ambiguous prefix must fail")
	}
	if _, err := fx.st.ResolveFactID(b1.ID, StatusDeleted); err != nil {
		t.Fatalf("exact id resolves whatever the status: %v", err)
	}
}

func TestDismissalsExpireAndRenew(t *testing.T) {
	fx := newFixture(t)
	now := time.Now().Unix()
	if err := fx.st.DismissFinding("fp-forever", "near_duplicate", 0); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.DismissFinding("fp-short", "low_adoption", now+60); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.DismissFinding("", "x", 0); err == nil {
		t.Fatal("empty fingerprint must fail")
	}
	act, err := fx.st.ActiveDismissals(now)
	if err != nil || len(act) != 2 {
		t.Fatalf("active: %+v %v", act, err)
	}
	if act, _ = fx.st.ActiveDismissals(now + 120); len(act) != 1 || act["fp-forever"].Kind != "near_duplicate" {
		t.Fatalf("after expiry: %+v", act)
	}
	if err := fx.st.DismissFinding("fp-short", "low_adoption", now+600); err != nil { // renew
		t.Fatal(err)
	}
	if act, _ = fx.st.ActiveDismissals(now + 120); len(act) != 2 {
		t.Fatalf("renewed: %+v", act)
	}
	if err := fx.st.UndismissFinding("fp-forever"); err != nil {
		t.Fatal(err)
	}
	if act, _ = fx.st.ActiveDismissals(now); len(act) != 1 {
		t.Fatalf("undismissed: %+v", act)
	}
}

func dumpFacts(t *testing.T, st *Store) string {
	t.Helper()
	rows, err := st.db.Query(`SELECT ` + factColumns + `, content_hash FROM facts ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var f Fact
		var hash string
		if err := rows.Scan(append(factScanDest(&f), &hash)...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%+v %s\n", f, hash)
	}
	return b.String()
}

func TestSchemaV7UpgradesToV8AndToleratesNewer(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "state.db")
	st, err := Open(home, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(Fact{Scope: ScopeGlobal, Content: "keep me byte for byte", Tags: "a,b", Source: SourceManual}); err != nil {
		t.Fatal(err)
	}
	before := dumpFacts(t, st)
	for _, stmt := range []string{`DROP TABLE hygiene_dismissals`, `PRAGMA user_version = 7`} {
		if _, err := st.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	version := func(st *Store) int {
		var v int
		_ = st.db.QueryRow(`PRAGMA user_version`).Scan(&v)
		return v
	}
	for i := 0; i < 2; i++ { // the second open is the idempotent fast path
		st, err = Open(home, dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if v := version(st); v != currentSchemaVersion {
			t.Fatalf("open %d: user_version %d", i, v)
		}
		if err := st.DismissFinding("fp", "too_long", 0); err != nil {
			t.Fatalf("open %d: dismissals table missing: %v", i, err)
		}
		if after := dumpFacts(t, st); after != before {
			t.Fatalf("facts changed by migration:\n%s\nvs\n%s", before, after)
		}
		st.Close()
	}

	// A database a newer binary stamped stays at its version and still works.
	const futureVersion = currentSchemaVersion + 1
	st, err = Open(home, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", futureVersion)); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(home, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v := version(st); v != futureVersion {
		t.Fatalf("newer schema was stamped down to %d", v)
	}
	if _, err := st.QueryFacts(context.Background(), FactQuery{}); err != nil {
		t.Fatal(err)
	}
}
