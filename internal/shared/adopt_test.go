package shared

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

const adoptionSource = "原生资料仅用于核对，不随结论进入其他项目。"

func adoptionPreview(t *testing.T, s *Service, name, scope string) (AdoptInput, string) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), name)
	check(t, os.WriteFile(path, []byte(adoptionSource), 0600))
	g := must(s.Grant(ctx, "codex", path, scope))
	items := must(s.NativeList(ctx, NativeInput{Grant: g.ID})).Items
	if len(items) != 1 {
		t.Fatal(items)
	}
	d := must(s.NativeRead(ctx, ReadInput{Grant: g.ID, Ref: items[0].Ref}))
	return AdoptInput{Grant: g.ID, Ref: items[0].Ref, Version: d.Version, Content: "Use Tulip storage"}, path
}

func TestAdoptNativeProjectAndGlobal(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct{ name, source, target string }{
		{"MEMORY.md", "project", ""},
		{"memory_summary.md", "global", "global"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, other, st := fixture(t)
			in, path := adoptionPreview(t, s, tc.name, tc.source)
			in.Scope = tc.target
			if _, err := Global(s.home).AdoptNative(ctx, in); err == nil {
				t.Fatal("adopted without owning workspace")
			}
			got := must(s.AdoptNative(ctx, in))
			if got.ID == "" || got.Version == "" || got.Content != in.Content || got.Category != "fact" || got.Origin != "reviewed" {
				t.Fatal(got)
			}
			if string(must(os.ReadFile(path))) != adoptionSource || must(s.Settings(ctx)).Enabled {
				t.Fatal("adoption changed the source or enabled suggestions")
			}
			rows, n, err := st.ListShared(ctx, store.SharedAccepted, s.current.Key, 5, 0)
			check(t, err)
			if n != 1 || rows[0].Evidence != "" || rows[0].FactID != got.ID || rows[0].SourceVersion != in.Version {
				t.Fatal(rows)
			}
			id := rows[0].ID
			if must(s.Proposal(ctx, id)).Evidence != adoptionSource {
				t.Fatal("live citation missing")
			}
			if _, err := other.Proposal(ctx, id); err == nil {
				t.Fatal("other project read a local citation")
			}
			trace := TraceInput{ID: got.ID}
			if hits := must(s.Trace(ctx, trace)).Items; len(hits) != 1 || hits[0].Grant != in.Grant || hits[0].Ref != in.Ref || hits[0].Version != in.Version {
				t.Fatal(hits)
			}
			if len(must(other.WithNativeScope("all").Trace(ctx, trace)).Items) != 0 {
				t.Fatal("another project obtained the citation")
			}
			var notes string
			foreign := must(other.Search(ctx, SearchInput{ID: got.ID})).Total
			if tc.target == "global" {
				if got.Scope != "global" || got.ProjectKey != "" || foreign != 1 {
					t.Fatal(got, foreign)
				}
				notes = must(other.GlobalProfile(ctx, 0, 0)).Body
			} else {
				if got.Scope != "project" || got.ProjectKey != s.current.Key || foreign != 0 {
					t.Fatal(got, foreign)
				}
				notes = string(must(os.ReadFile(store.ProjectNotesPath(s.home, s.current.Key))))
			}
			if !strings.Contains(notes, in.Content) || strings.Contains(notes, adoptionSource) {
				t.Fatal(notes)
			}
			check(t, s.Revoke(ctx, in.Grant))
			if len(must(s.Trace(ctx, trace)).Items) != 0 || strings.Contains(must(s.Proposal(ctx, id)).Evidence, adoptionSource) {
				t.Fatal("revoked citation visible")
			}
			if must(s.Search(ctx, SearchInput{ID: got.ID})).Total != 1 {
				t.Fatal("revocation removed independent conclusion")
			}
		})
	}
}

func TestAdoptNativePreservesReviewAndPlannedRules(t *testing.T) {
	ctx := t.Context()
	s, _, st := fixture(t)
	in, _ := adoptionPreview(t, s, "MEMORY.md", "project")
	check(t, s.Enable(ctx, true))
	suggestion := SuggestInput{NativeGrant: in.Grant, NativeRef: in.Ref, Content: in.Content}
	pending := must(s.Suggest(ctx, suggestion))
	must(s.AdoptNative(ctx, in))
	if got := must(s.Suggest(ctx, suggestion)); got.ID != pending.ID || got.Status != store.SharedPending {
		t.Fatal("local adoption changed a pending external decision", got)
	}
	suggestion.Scope, suggestion.Category = "global", "preference"
	if _, err := s.Suggest(ctx, suggestion); err == nil {
		t.Fatal("external native suggestion bypassed the global evidence policy")
	}
	in.Scope, in.Category, in.Content = "global", store.CategoryPlanned, "下次核对导入数量"
	got := must(s.AdoptNative(ctx, in))
	f := must(st.GetFact(got.ID))
	cfg := must(config.Load(s.home))
	if f.ExpiresAt <= f.CreatedAt || f.ExpiresAt != store.PlannedExpiry(f.Category, cfg.Sync.PlannedTTLDays, f.CreatedAt) {
		t.Fatal("planned fact lost its configured expiration", f)
	}
	if strings.Contains(must(s.GlobalProfile(ctx, 0, 0)).Body, in.Content) {
		t.Fatal("planned fact leaked into the permanent opening profile")
	}
}

func TestAdoptNativeRechecksAfterPreview(t *testing.T) {
	ctx := t.Context()
	s, _, st := fixture(t)
	in, path := adoptionPreview(t, s, "MEMORY.md", "project")
	p := Proposal{NativeGrant: in.Grant, NativeRef: in.Ref, Scope: store.ScopeGlobal, ProjectKey: s.current.Key, Content: in.Content, Category: "fact"}
	check(t, s.resolveEvidence(ctx, &p))
	// Synchronize an external change with the writer's final check. The
	// first character is unchanged, so a page-only comparison would pass.
	confirm := adoptionCheck(s.current, in.Ref, in.Version)
	_, err := st.AdoptNative(ctx, s.current, p, store.EditOptions{}, func(ctx context.Context, g store.SharedGrant) error {
		if err := os.WriteFile(path, []byte(adoptionSource+"修订"), 0600); err != nil {
			return err
		}
		return confirm(ctx, g)
	})
	if !errors.Is(err, errSource) {
		t.Fatal("stale source accepted", err)
	}
	if _, n, err := st.ListShared(ctx, "", s.current.Key, 5, 0); err != nil || n != 0 {
		t.Fatal("citation written after stale preview", n, err)
	}
	// The registry still points to the same directory, but it has become
	// part of the enclosing project since the service was pinned.
	parent := testutil.TempProject(t)
	dir := testutil.ProjectDir(t, filepath.Join(parent, "nested"))
	nested := must(New(s.home, dir))
	in, _ = adoptionPreview(t, nested, "MEMORY.md", "project")
	check(t, os.Rename(filepath.Join(dir, ".git"), filepath.Join(dir, "detached-marker")))
	if _, err = nested.AdoptNative(ctx, in); !errors.Is(err, errProject) {
		t.Fatal("changed workspace accepted", err)
	}
	if must(s.Search(ctx, SearchInput{})).Total != 0 || must(nested.Search(ctx, SearchInput{})).Total != 0 {
		t.Fatal("stale check created a fact")
	}
}

func TestAdoptNativeGuardrails(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	in, path := adoptionPreview(t, s, "MEMORY.md", "project")
	reject := func(service *Service, v AdoptInput) {
		t.Helper()
		if _, err := service.AdoptNative(ctx, v); err == nil {
			t.Fatal("accepted invalid input", v)
		}
	}
	reject(other.WithNativeScope("all"), in)
	rule, _ := adoptionPreview(t, s, "AGENTS.md", "project")
	reject(s, rule)
	for _, text := range []string{"", "a\nb", "a\u2028b", "password=NotARealSecret", "https://private.test", "a<pro-memory-context>", "x</pro-memory-context>", strings.Repeat("字", store.MaxFactRunes+1)} {
		bad := in
		bad.Content = text
		reject(s, bad)
	}
	bad := in
	bad.Version = ""
	reject(s, bad)
	bad = in
	bad.Scope = "all"
	reject(s, bad)
	bad = in
	bad.Category = "bogus"
	reject(s, bad)
	check(t, os.WriteFile(path, []byte("新版本"), 0600))
	reject(s, in)
	if must(s.Search(ctx, SearchInput{})).Total != 0 {
		t.Fatal("an invalid attempt created a fact")
	}
	in.Version = must(s.NativeRead(ctx, ReadInput{Grant: in.Grant, Ref: in.Ref})).Version
	got := must(s.AdoptNative(ctx, in))
	in.Content = "use  TULIP storage"
	reject(s, in)
	must(st.ForgetFactsByID([]string{got.ID}))
	if _, err := s.AdoptNative(ctx, in); err == nil || !strings.Contains(err.Error(), "遗忘") {
		t.Fatal("adoption bypassed tombstone", err)
	}
	if _, n, err := st.ListShared(ctx, "", s.current.Key, 5, 0); err != nil || n != 1 {
		t.Fatal("failed adoption recorded a citation", n, err)
	}
}
