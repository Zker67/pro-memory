package store

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/project"
)

func TestHasIndependentPreference(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	register := func(rec ProjectRecord) {
		t.Helper()
		if _, err := st.UpsertProjectRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	cur := ProjectRecord{Key: "cur", Root: "C:/work/current", Realm: "work"}
	other := ProjectRecord{Key: "other", Root: "C:/work/other", Realm: "work"}
	register(cur)
	register(other)
	const content = "Prefer concise replies"
	add := func(key, text, category, source string) Fact {
		t.Helper()
		f, err := st.AddFact(Fact{Scope: ScopeProject, ProjectKey: key, Category: category, Source: source, Content: text})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	add(cur.Key, content, "preference", SourceUserPreference)
	add(other.Key, "manual preference", "preference", SourceManual)
	add(other.Key, "plain fact", "fact", SourceUserPreference)
	for _, text := range []string{content, "manual preference", "plain fact", ""} {
		if st.HasIndependentPreference(cur.Key, text) {
			t.Fatalf("unexpected corroboration for %q", text)
		}
	}
	witness := add(other.Key, content, "preference", SourceUserPreference)
	if !st.HasIndependentPreference(cur.Key, " PREFER concise replies ") {
		t.Fatal("independent literal preference not found")
	}
	if st.HasIndependentPreference(cur.Key, "Prefer  concise replies") || st.HasIndependentPreference("unknown", content) {
		t.Fatal("normalized hash alone or unregistered owner cannot establish corroboration")
	}
	for _, tc := range []struct {
		name   string
		change func(*ProjectRecord)
	}{
		{"different realm", func(r *ProjectRecord) { r.Realm = "private" }},
		{"reference", func(r *ProjectRecord) { r.Role = project.RoleReference }},
		{"hub", func(r *ProjectRecord) { r.Role = project.RoleHub }},
		{"archived", func(r *ProjectRecord) { r.Status = project.StatusArchived }},
		{"missing root", func(r *ProjectRecord) { r.Root = "" }},
		{"same root alias", func(r *ProjectRecord) { r.Root = `c:\work\CURRENT\` }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := other
			tc.change(&changed)
			register(changed)
			if st.HasIndependentPreference(cur.Key, content) || st.HasIndependentPreference(other.Key, content) {
				t.Fatal("invalid project pair counted as independent")
			}
			register(other)
		})
	}
	if _, err := st.ForgetFact(witness.ID); err != nil {
		t.Fatal(err)
	}
	if st.HasIndependentPreference(cur.Key, content) {
		t.Fatal("forgotten preference counted as evidence")
	}
}
