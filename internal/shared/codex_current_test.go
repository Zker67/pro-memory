package shared

import (
	"path/filepath"
	"testing"
)

func TestCodexSelectionAppliesToReadSearchAndSavedGrants(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s, _, _ := fixture(t)
	s = s.WithDiscoveryHome(home)
	old := filepath.Join(home, ".codex", "memories", "extensions", "ad_hoc", "notes")
	autoFile(t, home, ".codex/memories/extensions/ad_hoc/notes/stored.md", "legacy-note")
	autoFile(t, home, ".codex/memories_v2/extensions/ad_hoc/notes/stored.md", "current-note")
	autoFile(t, home, ".codex/config.toml", "[memories]\nversion='v1'")
	in := NativeInput{Agent: "codex"}
	p := must(s.NativeList(ctx, in))
	if p.Total != 1 || p.CodexStatus != "current" {
		t.Fatal(p)
	}
	original := ReadInput{Grant: p.Items[0].Grant, Ref: p.Items[0].Ref}
	saved := must(s.Grant(ctx, "codex", old, "global"))
	must(s.NativeAccess(ctx, saved.ID, true))
	page := must(s.NativeList(ctx, NativeInput{Grant: saved.ID}))
	ref := ReadInput{Grant: saved.ID, Ref: page.Items[0].Ref}
	if must(s.NativeRead(ctx, ref)).Body != "legacy-note" {
		t.Fatal("wrong original")
	}
	autoFile(t, home, ".codex/config.toml", "[memories]\nversion='v2'")
	if _, err := s.Grant(ctx, "codex", old, "global"); err == nil {
		t.Fatal("inactive grant could be re-added")
	}
	for _, stale := range []ReadInput{original, ref} {
		if _, err := s.NativeRead(ctx, stale); err == nil {
			t.Fatal("stale read")
		}
		if _, err := s.NativeList(ctx, NativeInput{Grant: stale.Grant}); err == nil {
			t.Fatal("stale listing")
		}
		if _, err := s.NativeAccess(ctx, stale.Grant, true); err == nil {
			t.Fatal("stale write switch")
		}
	}
	for _, q := range []string{"legacy-note", "current-note"} {
		in.Query = q
		listed := must(s.NativeList(ctx, in))
		found := must(s.Find(ctx, FindInput{Agent: "codex", Source: "native", Query: q}))
		if listed.Total != len(found.Items) || q == "legacy-note" && listed.Total != 0 || q == "current-note" && listed.Total != 1 {
			t.Fatalf("inconsistent source selection %q %d %d", q, listed.Total, len(found.Items))
		}
	}
	src := must(s.NativeSources(ctx, SourceInput{Agent: "codex"}))
	if len(src.Items) != 1 || src.Items[0].Writable || src.Items[0].ID == saved.ID {
		t.Fatal("old authority forwarded")
	}
	must(s.NativeAccess(ctx, saved.ID, false))
	autoFile(t, home, ".codex/config.toml", "[memories]\n")
	if got := must(s.NativeList(ctx, NativeInput{Agent: "codex"})); got.Total != 0 || got.CodexStatus != "uncertain" {
		t.Fatal("unresolved stores should not be exposed", got)
	}
}
