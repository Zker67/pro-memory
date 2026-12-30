package shared

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestGrokSelectionRecheckedAcrossNativeAndUnifiedSearch(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s := must(New(filepath.Join(t.TempDir(), "empty"), testutil.TempProject(t))).WithDiscoveryHome(home)
	autoFile(t, home, ".grok/memory/MEMORY.md", "only legacy")
	autoFile(t, home, ".grok/memory-v2/global/MEMORY.md", "only current")
	in := NativeInput{Agent: "grok"}
	if p := must(s.NativeList(ctx, in)); p.GrokStatus != "uncertain" || p.Total != 0 {
		t.Fatalf("ambiguous stores leaked: %+v", p)
	}
	autoFile(t, home, ".grok/config.toml", "[memory_v2]\nenabled=false")
	legacy := must(s.NativeList(ctx, in))
	if legacy.Total != 1 || legacy.Items[0].Kind != "memory" {
		t.Fatal(legacy)
	}
	old := ReadInput{Grant: legacy.Items[0].Grant, Ref: legacy.Items[0].Ref}
	if must(s.NativeRead(ctx, old)).Body != "only legacy" {
		t.Fatal("wrong legacy body")
	}
	autoFile(t, home, ".grok/config.toml", "[memory_v2]\nenabled=true")
	if _, err := s.NativeRead(ctx, old); err == nil {
		t.Fatal("stale reference survived profile switch")
	}
	if p := must(s.NativeList(ctx, in)); p.Total != 1 || p.Items[0].Kind != "summary" || p.GrokStatus != "current" {
		t.Fatalf("expected only the current index: %+v", p)
	}
	for _, term := range []string{"legacy", "current"} {
		in.Query = term
		list := must(s.NativeList(ctx, in))
		found := must(s.Find(ctx, FindInput{Source: "native", Agent: in.Agent, Query: term}))
		if list.Total != len(found.Items) || term == "legacy" && list.Total != 0 || term == "current" && list.Total != 1 {
			t.Fatalf("diverging query %q: %+v %+v", term, list, found)
		}
	}
}

func TestGrokSavedSelectionNeverFollowsAStoreChange(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s, _, _ := fixture(t)
	s = s.WithDiscoveryHome(home)
	old := autoFile(t, home, ".grok/memory/MEMORY.md", "legacy text")
	autoFile(t, home, ".grok/memory-v2/global/MEMORY.md", "current index")
	autoFile(t, home, ".grok/config.toml", "[memory_v2]\nenabled = false")
	g := must(s.Grant(ctx, "grok", old, "global"))
	item := must(s.NativeList(ctx, NativeInput{Grant: g.ID})).Items[0]
	autoFile(t, home, ".grok/config.toml", "[memory_v2]\nenabled = true")
	if _, err := s.NativeList(ctx, NativeInput{Grant: g.ID}); err == nil {
		t.Fatal("saved source still searchable after switching profiles")
	}
	if _, err := s.NativeRead(ctx, ReadInput{Grant: g.ID, Ref: item.Ref}); err == nil {
		t.Fatal("saved source still readable after switching profiles")
	}
	active := must(s.NativeSources(ctx, SourceInput{Agent: "grok"}))
	if len(active.Items) != 1 || active.Items[0].ID == g.ID || !active.Items[0].Automatic {
		t.Fatalf("saved permission transferred to new source: %+v", active)
	}
	check(t, s.Revoke(ctx, g.ID))
}
