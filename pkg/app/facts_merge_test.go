package app

import (
	"errors"
	"strings"
	"testing"
)

func TestMergeFactsSupersedesTheOthersAndKeepsLineage(t *testing.T) {
	svc, root := openTest(t)
	addProject(t, svc, root, "alpha", "")
	a, _ := svc.AddFact("alpha", "decision", "db", "use SQLite in WAL mode")
	b, _ := svc.AddFact("alpha", "decision", "db", "SQLite runs in WAL mode")
	c, _ := svc.AddFact("alpha", "fact", "", "unrelated fact stays")

	merged, err := svc.MergeFacts(a.ID, "SQLite runs in WAL mode with busy_timeout 5000", []string{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if merged.ID == a.ID || merged.Content != "SQLite runs in WAL mode with busy_timeout 5000" {
		t.Fatalf("a new version holds the merged text: %+v", merged)
	}
	for _, id := range []string{a.ID, b.ID} {
		f, _ := svc.Fact(id)
		if f.Status != StatusSuperseded || f.SupersededBy != merged.ID {
			t.Fatalf("%s superseded by the merge: %+v", id, f)
		}
	}
	if f, _ := svc.Fact(c.ID); f.Status != StatusActive {
		t.Fatal("other facts are untouched")
	}
	lineage, err := svc.FactLineage(merged.ID)
	if err != nil || len(lineage) != 3 {
		t.Fatalf("the lineage holds both originals: %d %v", len(lineage), err)
	}
	if notes := notesOf(t, svc, "alpha"); !strings.Contains(notes, "busy_timeout 5000") || strings.Contains(notes, "use SQLite in WAL mode") {
		t.Fatalf("notes refreshed: %q", notes)
	}
}

func TestMergeFactsKeepsAnOthersTextWithoutAnEdit(t *testing.T) {
	svc, root := openTest(t)
	addProject(t, svc, root, "alpha", "")
	a, _ := svc.AddFact("alpha", "decision", "", "deploy on Fridays is banned")
	b, _ := svc.AddFact("alpha", "decision", "", "no deploys on Friday")
	merged, err := svc.MergeFacts(a.ID, "no deploys on Friday", []string{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if merged.ID != b.ID {
		t.Fatalf("b's text was chosen, so b stays: %s", merged.ID)
	}
	if f, _ := svc.Fact(a.ID); f.Status != StatusSuperseded || f.SupersededBy != b.ID {
		t.Fatalf("a superseded by b: %+v", f)
	}
}

func TestMergeFactsErrors(t *testing.T) {
	svc, root := openTest(t)
	addProject(t, svc, root, "alpha", "")
	a, _ := svc.AddFact("alpha", "decision", "", "one")
	b, _ := svc.AddFact("alpha", "decision", "", "two")
	if _, err := svc.MergeFacts(a.ID, "x", nil); err == nil {
		t.Fatal("nothing to merge")
	}
	if _, err := svc.ForgetFacts([]string{b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MergeFacts(a.ID, "x", []string{b.ID}); !errors.Is(err, ErrFactNotActive) {
		t.Fatalf("a forgotten fact cannot be merged: %v", err)
	}
	if f, _ := svc.Fact(a.ID); f.Status != StatusActive || f.Content != "one" {
		t.Fatal("a failed merge changes nothing")
	}
}

func TestSplitFact(t *testing.T) {
	svc, root := openTest(t)
	addProject(t, svc, root, "alpha", "")
	long, _ := svc.AddFact("alpha", "workflow", "release", "build, then tag, then publish the release notes")
	parts, err := svc.SplitFact(long.ID, []string{"build first", "", "tag the commit", "publish the release notes"})
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 3 || parts[0].Content != "build first" {
		t.Fatalf("three parts: %+v", parts)
	}
	for _, p := range parts {
		if p.Category != "workflow" || p.Tags != "release" || p.ProjectKey != "alpha" || p.Status != StatusActive {
			t.Fatalf("parts keep owner, category and tags: %+v", p)
		}
	}
	if f, _ := svc.Fact(long.ID); f.Status != StatusSuperseded || f.SupersededBy != parts[0].ID {
		t.Fatalf("the original is superseded by the first part: %+v", f)
	}
	if _, err := svc.SplitFact(parts[0].ID, []string{" ", ""}); err == nil {
		t.Fatal("empty parts fail")
	}
}
