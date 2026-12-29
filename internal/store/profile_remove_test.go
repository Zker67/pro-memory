package store

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestWithoutGlobalProfileFacts(t *testing.T) {
	long := Fact{Scope: ScopeGlobal, Category: "decision", Content: strings.Repeat("长句", 80)}
	brief := Fact{Scope: ScopeGlobal, Category: "preference", Content: "Do not use port 8001"}
	other := Fact{Scope: ScopeProject, Category: "decision", Content: "This stays"}
	note := RenderDeterministicNotes("Global Profile", []Fact{long}, 25)
	md := note + "\n\n* Do not use port 8001\n  + [preference] Do not use port 8001\n[preference] Do not use port 8001\n- Do not use port 8000\n- This stays\n- Use port 8001\n"
	got := WithoutGlobalProfileFacts(md, []Fact{long, brief, other})
	want := "# Global Profile\n\n- Do not use port 8000\n- This stays\n- Use port 8001\n"
	if got != want {
		t.Fatalf("profile=%q want %q", got, want)
	}
	if again := WithoutGlobalProfileFacts(got, []Fact{long, brief, other}); again != got {
		t.Fatal("second pass changed unrelated content")
	}
}

func TestPreviewGlobalProfileDelta(t *testing.T) {
	limits := config.LimitsConfig{GlobalProfileMaxLines: 5, GlobalProfileMaxBytes: 700}
	old := Fact{Scope: ScopeGlobal, Category: "preference", Content: "obsolete"}
	next := Fact{Scope: ScopeGlobal, Category: "preference", Content: "write concise replies"}
	first := "# Global Profile\n* [workflow] Keep this"
	last := "\n+ Preserve this too"
	original := first + "\n- [preference] obsolete" + last
	preview := func(f Fact) string {
		return PreviewGlobalProfileDelta(original, []Fact{old}, []Fact{f}, limits)
	}
	if got := preview(next); got != first+"\n- [preference] write concise replies"+last {
		t.Fatalf("single replacement moved other lines: %q", got)
	}
	for _, f := range []Fact{
		{Scope: ScopeGlobal, Content: "keep  this"},
		{Scope: ScopeGlobal, Content: strings.Repeat("满", 230)},
		{Scope: ScopeProject, Content: "project only"},
		{Scope: ScopeGlobal, Content: "withdrawn", Status: StatusDeleted},
	} {
		if got := preview(f); got != first+last {
			t.Fatalf("expected removal only, got %q", got)
		}
	}
	long := Fact{Scope: ScopeGlobal, Content: strings.Repeat("偏好", 60) + "仅当条件成立"}
	many := []Fact{long, long, next}
	if got := PreviewGlobalProfileDelta(original, nil, many, limits); got != original+"\n- "+long.Content {
		t.Fatalf("truncated an entry or evicted unrelated content: %q", got)
	}
	if got := PreviewGlobalProfileDelta("", nil, []Fact{next}, config.LimitsConfig{GlobalProfileMaxLines: 1}); got != "" {
		t.Fatalf("must not add a heading alone: %q", got)
	}
	exact := "# Global Profile\n- [preference] write concise replies"
	limits.GlobalProfileMaxBytes = len(exact) + 1
	if got := PreviewGlobalProfileDelta("", nil, []Fact{next}, limits); got != exact {
		t.Fatalf("must accept exact byte budget: %q", got)
	}
	limits.GlobalProfileMaxBytes--
	if got := PreviewGlobalProfileDelta("", nil, []Fact{next}, limits); got != "" {
		t.Fatalf("must include final newline in budget: %q", got)
	}
}

func TestApplyGlobalProfileDelta(t *testing.T) {
	home := t.TempDir()
	limits := config.LimitsConfig{}
	path := GlobalProfilePath(home)
	entries := []Fact{{Scope: ScopeGlobal, Content: "speak\nbriefly"}}
	want := PreviewGlobalProfileDelta("", nil, entries, limits)
	if changed, err := ApplyGlobalProfileDelta(home, nil, entries, limits); err != nil || !changed {
		t.Fatalf("initial write: changed=%v err=%v", changed, err)
	}
	if got, err := ReadMarkdown(path); err != nil || got != want {
		t.Fatalf("preview mismatch: %q err=%v", got, err)
	}
	if changed, err := ApplyGlobalProfileDelta(home, nil, entries, limits); err != nil || changed {
		t.Fatalf("duplicate write: changed=%v err=%v", changed, err)
	}
	if _, err := WriteBoundedMarkdown(path, "- speak briefly", 10); err != nil {
		t.Fatal(err)
	}
	if changed, err := ApplyGlobalProfileDelta(home, entries, nil, limits); err != nil || !changed {
		t.Fatalf("last deletion: changed=%v err=%v", changed, err)
	}
	if got, err := ReadMarkdown(path); err != nil || got != "" {
		t.Fatalf("must clear final entry: %q err=%v", got, err)
	}
	snapshots, err := ListSnapshots(home, "global-profile")
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("expected one snapshot, got %+v err=%v", snapshots, err)
	}
	if got, err := ReadMarkdown(snapshots[0].Path); err != nil || got != "- speak briefly" {
		t.Fatalf("incorrect snapshot: %q err=%v", got, err)
	}
}
