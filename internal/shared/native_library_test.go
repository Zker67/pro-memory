package shared

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func sampleLibrary(t *testing.T, s *Service) (*Service, Candidate, string) {
	t.Helper()
	home := t.TempDir()
	name := filepath.Join(home, ".hermes", "profiles", "private-account", "memories", "MEMORY.md")
	check(t, os.MkdirAll(filepath.Dir(name), 0700))
	check(t, os.WriteFile(name, []byte("My release choice is amber.\r\n"), 0600))
	s = s.WithDiscoveryHome(home)
	page := must(s.Discover(t.Context(), DiscoveryInput{Agent: "hermes"}))
	if page.Total != 1 || page.Items[0].Kind != "memory" || !AutomaticSource(page.Items[0].Grant) || page.Items[0].Path != filepath.Dir(name) {
		t.Fatalf("bad inventory %+v", page)
	}
	return s, page.Items[0], name
}

func TestLibraryDiscoverAndGrantSelection(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	s, c, name := sampleLibrary(t, s)
	public := must(s.DiscoverPublic(ctx, DiscoveryInput{Agent: "hermes"}))
	raw := string(must(json.Marshal(public)))
	if public.Items[0].ID != c.ID || strings.Contains(raw, "private-account") || strings.Contains(raw, "label") || strings.Contains(raw, "path") || strings.Contains(raw, "amber") {
		t.Fatalf("public metadata %s", raw)
	}
	if _, err := other.WithDiscoveryHome(s.discoveryHome).GrantCandidate(ctx, c.ID, "project"); err == nil {
		t.Fatal("foreign candidate accepted")
	}
	if _, err := s.GrantCandidates(ctx, []string{c.ID, "missing"}, "project"); err == nil {
		t.Fatal("partial approval")
	}
	_, saved, err := st.NativeSettings(ctx, s.current.Key, "project")
	check(t, err)
	if len(saved) != 0 || len(must(s.Sources(ctx)).Items) != 1 || must(s.NativeList(ctx, NativeInput{})).Total != 1 {
		t.Fatal("invalid selection changed automatic visibility or persisted a grant")
	}
	gs := must(s.GrantCandidates(ctx, []string{c.ID, c.ID}, "project"))
	if len(gs) != 1 || gs[0].Writable || gs[0].ID != must(s.Discover(ctx, DiscoveryInput{Agent: "hermes"})).Items[0].Grant {
		t.Fatal("wrong saved grant")
	}
	list := must(s.NativeList(ctx, NativeInput{Grant: gs[0].ID}))
	ref := list.Items[0].Ref
	check(t, s.Revoke(ctx, gs[0].ID))
	if len(must(s.Sources(ctx)).Items) != 0 {
		t.Fatal("hidden source rediscovered")
	}
	replacement := must(s.GrantCandidate(ctx, c.ID, "project"))
	if gs[0].ID == replacement.ID {
		t.Fatal("grant resurrected")
	}
	if _, err := s.NativeRead(ctx, ReadInput{Grant: replacement.ID, Ref: ref}); err == nil {
		t.Fatal("reference resurrected")
	}
	check(t, os.Remove(name))
	if _, err := s.GrantCandidate(ctx, c.ID, "project"); err == nil {
		t.Fatal("stale candidate accepted")
	}
	if _, err := Global(t.TempDir()).WithNativeScope("invalid").Settings(ctx); err == nil {
		t.Fatal("invalid scope on empty store")
	}
}

func TestLibraryCrossProjectReadAndRevocation(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	other, c, _ := sampleLibrary(t, other)
	g := must(other.GrantCandidate(ctx, c.ID, "project"))
	must(other.NativeAccess(ctx, g.ID, true))
	if len(must(s.Sources(ctx)).Items) != 0 {
		t.Fatal("foreign visibility without opt-in")
	}
	all := s.WithNativeScope("all").WithHistoryScope("all")
	if got := must(all.NativeSources(ctx, SourceInput{Scope: "realm"})); len(got.Items) != 1 || got.Items[0].Writable {
		t.Fatal("invalid realm visibility")
	}
	if got := must(all.NativeSources(ctx, SourceInput{Scope: "project"})); len(got.Items) != 0 {
		t.Fatal("failed to narrow")
	}
	if _, err := s.NativeList(ctx, NativeInput{Scope: "all"}); err == nil {
		t.Fatal("request raised ceiling")
	}
	hits := must(all.Find(ctx, FindInput{Source: "native", Query: "amber"})).Items
	if len(hits) != 1 || !strings.HasPrefix(hits[0].Reference, "(ref:"+other.ProjectKey()+"/hermes/") {
		t.Fatalf("foreign reference %+v", hits)
	}
	r := ReadInput{Grant: g.ID, Ref: hits[0].Ref}
	d := must(all.NativeRead(ctx, r))
	if d.Item.Reference != hits[0].Reference || d.Item.Editable || d.Item.CanEdit {
		t.Fatal("foreign access leaked write or lost citation")
	}
	if _, err := all.NativeAccess(ctx, g.ID, true); err == nil {
		t.Fatal("foreign write toggle")
	}
	if _, err := all.NativeEdit(ctx, EditInput{Grant: g.ID, Ref: r.Ref, Version: d.Item.Version, Action: "append", Text: "unsafe"}); err == nil {
		t.Fatal("foreign write")
	}
	if _, err := all.AdoptNative(ctx, AdoptInput{Grant: g.ID, Ref: r.Ref, Version: d.Item.Version, Content: "unsafe"}); err == nil {
		t.Fatal("foreign adoption")
	}
	if err := all.Revoke(ctx, g.ID); err == nil {
		t.Fatal("foreign revoke")
	}
	rec := must(st.GetProjectByKey(other.ProjectKey()))
	rec.Realm = "other"
	must(st.UpsertProjectRecord(rec))
	if len(must(all.NativeSources(ctx, SourceInput{Scope: "realm"})).Items) != 0 || len(must(all.Sources(ctx)).Items) != 1 {
		t.Fatal("wrong realm boundary")
	}
	rec.Status = "archived"
	must(st.UpsertProjectRecord(rec))
	if _, err := all.NativeRead(ctx, r); err == nil {
		t.Fatal("archived source visible")
	}
	rec.Status = "active"
	rec.Role = "reference"
	must(st.UpsertProjectRecord(rec))
	if _, err := all.NativeRead(ctx, r); err == nil {
		t.Fatal("reference repo visible")
	}
}

func TestLibraryWritePermissionGeneration(t *testing.T) {
	ctx := t.Context()
	s, _, _ := fixture(t)
	s, c, path := sampleLibrary(t, s)
	g := must(s.GrantCandidate(ctx, c.ID, "project"))
	item := must(s.NativeList(ctx, NativeInput{Grant: g.ID})).Items[0]
	item = must(s.NativeRead(ctx, ReadInput{Grant: g.ID, Ref: item.Ref})).Item
	orig := string(must(os.ReadFile(path)))
	in := EditInput{Grant: g.ID, Ref: item.Ref, Version: item.Version, Action: "replace", Old: "amber", Text: "blue"}
	if !item.CanEdit || item.Editable {
		t.Fatal("wrong initial edit flags")
	}
	if _, err := s.NativeEdit(ctx, in); err == nil {
		t.Fatal("write preview without permission")
	}
	must(s.NativeAccess(ctx, g.ID, true))
	if !must(s.GrantCandidate(ctx, c.ID, "project")).Writable || !must(s.Grant(ctx, c.Agent, c.Path, "project")).Writable {
		t.Fatal("re-grant lost visible permission")
	}
	if !must(s.NativeRead(ctx, ReadInput{Grant: g.ID, Ref: item.Ref})).Item.Editable {
		t.Fatal("write disabled")
	}
	in.Confirm = must(s.NativeEdit(ctx, in)).Confirm
	if in.Confirm == "" || string(must(os.ReadFile(path))) != orig {
		t.Fatal("invalid preview")
	}
	must(s.NativeAccess(ctx, g.ID, false))
	must(s.NativeAccess(ctx, g.ID, true))
	if _, err := s.NativeEdit(ctx, in); err == nil {
		t.Fatal("stale confirmation accepted")
	}
	in.Confirm = ""
	in.Confirm = must(s.NativeEdit(ctx, in)).Confirm
	result := must(s.NativeEdit(ctx, in))
	if !result.Applied || result.Backup == "" || result.Version == item.Version || string(must(os.ReadFile(path))) != strings.Replace(orig, "amber", "blue", 1) {
		t.Fatal("wrong committed content")
	}
	backups := must(s.NativeBackups(ctx, BackupInput{Grant: g.ID, Ref: item.Ref}))
	if len(backups.Items) != 1 || backups.Items[0].ID != result.Backup {
		t.Fatal("wrong backup")
	}
	undo := EditInput{Grant: g.ID, Ref: item.Ref, Version: result.Version, Action: "restore", Backup: result.Backup}
	undo.Confirm = must(s.NativeEdit(ctx, undo)).Confirm
	if !must(s.NativeEdit(ctx, undo)).Applied || string(must(os.ReadFile(path))) != orig {
		t.Fatal("restore changed bytes")
	}
	check(t, s.Revoke(ctx, g.ID))
	if must(s.GrantCandidate(ctx, c.ID, "project")).Writable {
		t.Fatal("revoked write permission revived")
	}
}

func TestLibraryGuardRequiresLiveEpochAndProject(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	s, c, _ := sampleLibrary(t, s)
	g := must(s.GrantCandidate(ctx, c.ID, "project"))
	must(s.NativeAccess(ctx, g.ID, true))
	saved := store.SharedGrant(must(s.Settings(ctx)).Grants[0])
	count := 0
	commit := func() error { count++; return nil }
	check(t, st.GuardNativeEdit(ctx, saved, s.current, commit))
	if err := st.GuardNativeEdit(ctx, saved, other.current, commit); err == nil {
		t.Fatal("foreign project")
	}
	must(s.NativeAccess(ctx, g.ID, false))
	must(s.NativeAccess(ctx, g.ID, true))
	if err := st.GuardNativeEdit(ctx, saved, s.current, commit); err == nil {
		t.Fatal("reused write generation")
	}
	active := store.SharedGrant(must(s.Settings(ctx)).Grants[0])
	check(t, s.Revoke(ctx, g.ID))
	if err := st.GuardNativeEdit(ctx, active, s.current, commit); err == nil || count != 1 {
		t.Fatal("applied despite revocation")
	}
}

func TestNativeScanCursorSurvivesOfflineSources(t *testing.T) {
	s, _, st := fixture(t)
	ctx := t.Context()
	home := t.TempDir()
	for i := 0; i < 9; i++ {
		id := "offline-" + string(rune('a'+i))
		must(st.PutSharedGrant(ctx, store.SharedGrant{ID: id, Agent: "alma", ProjectKey: s.current.Key, Path: filepath.Join(home, id+".md")}))
	}
	root := filepath.Join(home, "notes")
	check(t, os.Mkdir(root, 0700))
	// Eight two-MiB files consume the first scan budget without a match.
	data := []byte(strings.Repeat("x", 2<<20))
	for _, ch := range "abcdefgh" {
		check(t, os.WriteFile(filepath.Join(root, string(ch)+".md"), data, 0600))
	}
	check(t, os.WriteFile(filepath.Join(root, "z.md"), []byte("late match"), 0600))
	g := must(s.Grant(ctx, "pi", root, "project"))
	p := must(s.Find(ctx, FindInput{Source: "native", Query: "late match"}))
	for _, gap := range p.NativeGaps {
		if gap.Grant != g.ID || gap.NextScanOffset == 0 {
			continue
		}
		more := must(s.NativeList(ctx, NativeInput{Grant: g.ID, Query: "late match", ScanOffset: gap.NextScanOffset}))
		if len(more.Items) != 1 || more.Items[0].Snippet != "late match" {
			t.Fatal("bad continuation")
		}
		return
	}
	t.Fatal("offline diagnostics hid the valid continuation")
}

func TestSharedPhysicalFileVisiblePerAgentWithoutDoublingHits(t *testing.T) {
	s, _, _ := fixture(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "GEMINI.md")
	check(t, os.WriteFile(path, []byte("common excerpt"), 0600))
	for _, agent := range []string{"gemini", "antigravity"} {
		must(s.Grant(ctx, agent, path, "project"))
		if p := must(s.NativeList(ctx, NativeInput{Agent: agent, Query: "common excerpt"})); p.Total != 1 || p.Items[0].Agent != agent {
			t.Fatal(p)
		}
	}
	if p := must(s.Find(ctx, FindInput{Source: "native", Query: "common excerpt"})); len(p.Items) != 1 {
		t.Fatal("duplicate physical file", p)
	}
}
