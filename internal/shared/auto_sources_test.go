package shared

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func autoFile(t *testing.T, base, relative, text string) string {
	t.Helper()
	path := filepath.Join(base, filepath.FromSlash(relative))
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	check(t, os.WriteFile(path, []byte(text), 0600))
	return path
}

func TestAutomaticReadsWithoutSetupOrWrites(t *testing.T) {
	ctx := t.Context()
	empty, profile, root := filepath.Join(t.TempDir(), "no-store"), t.TempDir(), testutil.TempProject(t)
	autoFile(t, profile, ".hermes/memories/MEMORY.md", "redwood permanent note")
	autoFile(t, root, ".cursor/rules/style.mdc", "redwood project rule")
	open := func() *Service { return must(New(empty, root)).WithDiscoveryHome(profile) }
	s := open()
	if n := must(s.NativeList(ctx, NativeInput{Query: "redwood"})).Total; n != 2 {
		t.Fatalf("expected one per physical document, got %d", n)
	}
	for _, agent := range []string{"hermes", "cursor", "cursor_ide"} {
		hits := must(s.Find(ctx, FindInput{Source: "native", Agent: agent, Query: "redwood"}))
		if len(hits.Items) != 1 || hits.Items[0].Agent != agent || !AutomaticSource(hits.Items[0].Grant) {
			t.Fatalf("bad filtered hit %s %+v", agent, hits)
		}
		hit := hits.Items[0]
		read := ReadInput{Grant: hit.Grant, Ref: hit.Ref, Chars: 10}
		d := must(open().NativeRead(ctx, read))
		if d.Item.Agent != agent || d.Item.Editable || d.Item.Version == "" {
			t.Fatal("wrong client or write access")
		}
		if agent == "hermes" {
			if _, err := s.WithDiscoveryHome(t.TempDir()).NativeRead(ctx, read); err == nil {
				t.Fatal("old profile still visible")
			}
		}
	}
	if _, err := os.Stat(empty); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created a store", err)
	}
}

func TestAutomaticProjectAliasHideRestoreAndScope(t *testing.T) {
	ctx := t.Context()
	s, peer, st := fixture(t)
	autoFile(t, s.current.Root, ".cursor/rules/a.mdc", "redwood cursor")
	autoFile(t, peer.current.Root, ".cursor/rules/a.mdc", "redwood peer")
	all := s.WithNativeScope("all")
	if rows := must(all.NativeList(ctx, NativeInput{Scope: "project"})).Items; len(rows) != 1 || rows[0].ProjectKey != s.ProjectKey() {
		t.Fatal("project scope")
	}
	if n := must(all.NativeList(ctx, NativeInput{Scope: "realm"})).Total; n != 2 {
		t.Fatal("realm", n)
	}
	a := must(s.NativeList(ctx, NativeInput{Agent: "cursor"})).Items[0]
	b := must(s.NativeList(ctx, NativeInput{Agent: "cursor_ide"})).Items[0]
	if a.Grant == b.Grant {
		t.Fatal("client identity collapsed")
	}
	check(t, s.Revoke(ctx, a.Grant))
	if len(must(s.Settings(ctx)).Hidden) != 1 || must(s.NativeList(ctx, NativeInput{Agent: "cursor_ide"})).Total != 0 || must(all.NativeList(ctx, NativeInput{})).Total != 1 {
		t.Fatal("revoked source visible through another client")
	}
	if err := peer.RestoreSource(ctx, a.Grant); err == nil {
		t.Fatal("foreign restore")
	}
	check(t, s.RestoreSource(ctx, a.Grant))
	if must(s.NativeList(ctx, NativeInput{})).Total != 1 {
		t.Fatal("restore failed")
	}
	for _, old := range []NativeItem{a, b} {
		if _, err := s.NativeRead(ctx, ReadInput{Grant: old.Grant, Ref: old.Ref}); err == nil {
			t.Fatal("old reference became live")
		}
	}
	rec := must(st.GetProjectByKey(peer.ProjectKey()))
	rec.Realm = "restricted"
	must(st.UpsertProjectRecord(rec))
	if must(all.NativeList(ctx, NativeInput{Scope: "realm"})).Total != 1 || must(all.NativeList(ctx, NativeInput{})).Total != 2 {
		t.Fatal("invalid realm")
	}
	rec.Status = "archived"
	must(st.UpsertProjectRecord(rec))
	if must(all.NativeList(ctx, NativeInput{})).Total != 1 {
		t.Fatal("archived data")
	}
}

func TestLocalNativeEditKeepsClientReadOnly(t *testing.T) {
	ctx := t.Context()
	s, _, st := fixture(t)
	s, c, path := sampleLibrary(t, s)
	doc := must(s.NativeList(ctx, NativeInput{Grant: c.Grant})).Items[0]
	ref := ReadInput{Grant: c.Grant, Ref: doc.Ref}
	doc = must(s.NativeRead(ctx, ref)).Item
	before := string(must(os.ReadFile(path)))
	in := EditInput{Grant: c.Grant, Ref: doc.Ref, Version: doc.Version, Action: "replace", Old: "amber", Text: "violet"}
	in.Confirm = must(s.LocalNativeEdit(ctx, in)).Confirm
	_, beforePins, err := st.NativeSettings(ctx, s.current.Key, "project")
	check(t, err)
	if in.Confirm == "" || len(beforePins) != 0 || string(must(os.ReadFile(path))) != before {
		t.Fatal("preview mutation")
	}
	if _, err := s.NativeEdit(ctx, in); err == nil {
		t.Fatal("local confirmation replayed by client")
	}
	result := must(s.LocalNativeEdit(ctx, in))
	if !result.Applied || result.Backup == "" || string(must(os.ReadFile(path))) != strings.Replace(before, "amber", "violet", 1) {
		t.Fatal("missing guarded write")
	}
	if must(s.NativeRead(ctx, ref)).Item.Editable {
		t.Fatal("implicit write permission")
	}
	backups := BackupInput{Grant: c.Grant, Ref: doc.Ref}
	if len(must(s.LocalNativeBackups(ctx, backups)).Items) != 1 {
		t.Fatal("no backup")
	}
	if _, err = s.NativeBackups(ctx, backups); err == nil {
		t.Fatal("backup exposed")
	}
	undo := EditInput{Grant: c.Grant, Ref: doc.Ref, Version: result.Version, Action: "restore", Backup: result.Backup}
	undo.Confirm = must(s.LocalNativeEdit(ctx, undo)).Confirm
	must(s.LocalNativeEdit(ctx, undo))
	if string(must(os.ReadFile(path))) != before {
		t.Fatal("restore changed bytes")
	}
	must(s.NativeAccess(ctx, c.Grant, true))
	offline := s.WithDiscoveryHome(t.TempDir())
	status := must(offline.Settings(ctx))
	if len(status.Grants) != 0 || len(status.Disconnected) != 1 || len(must(offline.Sources(ctx)).Items) != 0 {
		t.Fatal("offline source not revocable or still public")
	}
	if _, err = offline.NativeRead(ctx, ref); err == nil {
		t.Fatal("stale attachment still readable")
	}
	must(offline.NativeAccess(ctx, c.Grant, false))
	if must(s.NativeRead(ctx, ref)).Item.Editable {
		t.Fatal("revoked setting resurrected")
	}
	check(t, s.Revoke(ctx, c.Grant))
	check(t, s.RestoreSource(ctx, c.Grant))
	if _, err = s.LocalNativeEdit(ctx, undo); err == nil {
		t.Fatal("old confirmation reused")
	}
}

func TestAutomaticSourceEvidenceRequiresIntent(t *testing.T) {
	ctx := t.Context()
	s, _, st := fixture(t)
	s, c, _ := sampleLibrary(t, s)
	hit := must(s.Find(ctx, FindInput{Source: "native", Query: "amber"})).Items[0]
	if must(s.Search(ctx, SearchInput{})).Total != 0 {
		t.Fatal("read injected native text")
	}
	doc := must(s.NativeRead(ctx, ReadInput{Grant: hit.Grant, Ref: hit.Ref}))
	entry := must(s.AdoptNative(ctx, AdoptInput{Grant: c.Grant, Ref: hit.Ref, Version: doc.Item.Version, Scope: store.ScopeProject, Content: "Use amber for releases."}))
	if len(must(s.Trace(ctx, TraceInput{ID: entry.ID})).Items) != 1 {
		t.Fatal("adoption lost provenance")
	}
	_, saved, err := st.NativeSettings(ctx, s.current.Key, "project")
	check(t, err)
	if len(saved) != 1 || saved[0].ID != c.Grant || saved[0].Writable {
		t.Fatal("wrong evidence or implicit write")
	}
	check(t, s.Enable(ctx, true))
	receipt := must(s.Suggest(ctx, SuggestInput{NativeGrant: c.Grant, NativeRef: hit.Ref, Content: "Use an amber accent."}))
	if receipt.ID == "" {
		t.Fatal("no suggestion")
	}
	check(t, s.Revoke(ctx, c.Grant))
	if len(must(s.Trace(ctx, TraceInput{ID: entry.ID})).Items) != 0 {
		t.Fatal("hidden source still linked")
	}
	if _, err = s.Decide(ctx, receipt.ID, true); err == nil {
		t.Fatal("stale proposal accepted")
	}
	if must(s.Search(ctx, SearchInput{})).Total != 1 {
		t.Fatal("hiding source changed adopted facts")
	}
}

func TestLegacyProjectSelectionStaysNarrow(t *testing.T) {
	s, peer, _ := fixture(t)
	ctx := t.Context()
	s, c, _ := sampleLibrary(t, s)
	peer = peer.WithDiscoveryHome(s.discoveryHome)
	g := must(s.Grant(ctx, c.Agent, c.Path, "project"))
	for _, step := range []string{"selected", "hidden", "restored"} {
		switch step {
		case "hidden":
			check(t, s.Revoke(ctx, g.ID))
		case "restored":
			check(t, s.RestoreSource(ctx, g.ID))
		}
		if must(peer.NativeList(ctx, NativeInput{Agent: "hermes"})).Total != 0 {
			t.Fatal("project selection became global", step)
		}
		items := must(s.NativeList(ctx, NativeInput{Agent: "hermes"})).Items
		if step == "hidden" {
			if len(items) != 0 {
				t.Fatal("hidden selection visible")
			}
		} else if len(items) != 1 || items[0].ProjectKey != s.current.Key || step == "restored" && items[0].Grant == g.ID {
			t.Fatal("invalid owner or generation", step)
		}
	}
}

func TestSharedInstructionIdentityByClient(t *testing.T) {
	s, _, _ := fixture(t)
	autoFile(t, s.current.Root, "AGENTS.md", "persistent instruction")
	ctx := t.Context()
	if got := must(s.NativeList(ctx, NativeInput{})).Total; got != 1 {
		t.Fatal("generic instruction duplicated", got)
	}
	for _, agent := range []string{"codex", "grok"} {
		sources := must(s.NativeSources(ctx, SourceInput{Agent: agent})).Items
		hits := must(s.Find(ctx, FindInput{Agent: agent, Query: "persistent", Source: "native"})).Items
		if len(sources) != 1 || len(hits) != 1 || hits[0].Grant != sources[0].ID {
			t.Fatalf("ambiguous reference %s %+v %+v", agent, sources, hits)
		}
		must(s.NativeRead(ctx, ReadInput{Grant: hits[0].Grant, Ref: hits[0].Ref}))
	}
}

func TestManualSelectionNeverReopensByAlias(t *testing.T) {
	s, _, _ := fixture(t)
	ctx := t.Context()
	p := autoFile(t, s.current.Root, "CODEBUDDY.md", "atlas shared rule")
	g := must(s.Grant(ctx, "codebuddy", p, "project"))
	if got := must(s.Sources(ctx)).Items; len(got) != 1 || got[0].ID != g.ID {
		t.Fatal("manual source was duplicated")
	}
	check(t, s.Revoke(ctx, g.ID))
	if must(s.NativeList(ctx, NativeInput{Agent: "workbuddy"})).Total != 0 {
		t.Fatal("alias bypassed removal")
	}
	cfg := must(config.Load(s.home))
	cfg.Service.Enabled = false
	check(t, config.Save(s.home, cfg))
	if _, err := s.NativeList(ctx, NativeInput{}); !errors.Is(err, errDisabled) {
		t.Fatal("disabled service served results")
	}
}
