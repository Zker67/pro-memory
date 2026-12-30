package store

import (
	"errors"
	"slices"
	"testing"
)

func TestHistoryRelationsScopeAndEvidence(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "one", "claude": "two"}
	add := func(id, session, owner, branch, project, host, root string, worker bool) {
		t.Helper()
		m := NativeMessage{Host: host, Root: root, Session: session, Owner: owner, Branch: branch, UID: id, Body: id, Role: "user", TS: 123, CWD: project, Status: "history", Subagent: worker}
		if _, _, err := s.CommitNative(ctx, NativeFile{Key: id, Stamp: "ok"}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	add("main", "original", "", "", "p", "codex", "one", false)
	add("inline", "original", "", "lane", "p", "codex", "one", true)
	add("worker", "job", "original", "", "p", "codex", "one", true)
	add("copied", "fork", "original", "fork", "p", "codex", "one", false)
	add("other", "hidden", "original", "", "z", "codex", "one", true)
	add("other-client", "claude-task", "original", "", "p", "claude", "two", true)
	add("other-root", "foreign", "original", "", "p", "codex", "retired", true)
	add("wrong", "ambiguous", "other", "", "p", "codex", "one", true)
	add("another", "ambiguous", "original", "", "p", "codex", "one", true)
	add("pseudo", "alma:shared", "", "", "p", "codex", "one", false)
	add("acp", "acp", "alma:shared", "", "p", "codex", "one", false)
	find := func(session string) HistoryThread {
		t.Helper()
		page, err := s.History(ctx, roots, HistoryFilter{Host: "codex", Project: "p"})
		if err != nil {
			t.Fatal(err)
		}
		for _, thread := range page.Threads {
			if thread.Session == session {
				return thread
			}
		}
		t.Fatal("missing thread", session)
		return HistoryThread{}
	}
	parent := find("original")
	got, err := s.HistoryRelations(ctx, roots, parent)
	if err != nil || len(got) != 3 || !slices.Contains(got, HistoryRelation{Session: "job", Kind: "subagent"}) || !slices.Contains(got, HistoryRelation{Session: "fork", Kind: "fork"}) {
		t.Fatalf("owner evidence and inline branch: %+v %v", got, err)
	}
	if links, err := s.HistoryRelations(ctx, roots, find("acp")); err != nil || len(links) > 0 {
		t.Fatal("mirror confused with parent", links, err)
	}
	if _, err := s.ResolveHistoryRelation(ctx, roots, parent, HistoryRelation{Session: "hidden", Kind: "subagent"}); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatal("cross-project target", err)
	}
	add("new", "fresh", "", "", "p", "codex", "one", true)
	save := func(parent string) {
		if err := s.SaveHistoryMetadata(ctx, "codex", "one", []SessionMetadata{{Session: "fresh", ParentSession: parent, Relation: "subagent"}}); err != nil {
			t.Fatal(err)
		}
	}
	save("original")
	save("original")
	hint := HistoryRelation{Session: "fresh", Kind: "subagent"}
	target, err := s.ResolveHistoryRelation(ctx, roots, parent, hint)
	if err != nil || target.Session != "fresh" {
		t.Fatal("missing header-only edge", target, err)
	}
	back, err := s.HistoryRelations(ctx, roots, target)
	if err != nil || len(back) != 1 || !back[0].Parent || back[0].Session != "original" {
		t.Fatal("reverse edge", back, err)
	}
	if _, err := s.ResolveHistoryRelation(ctx, map[string]string{"codex": "retired"}, parent, hint); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatal("revoked", err)
	}
	save("job")
	if _, err := s.ResolveHistoryRelation(ctx, roots, parent, hint); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatal("conflicting evidence", err)
	}
	if _, err := s.db.Exec("UPDATE native_messages SET status='withdrawn' WHERE session='original'"); err != nil {
		t.Fatal(err)
	}
	if links, err := s.HistoryRelations(ctx, roots, find("job")); err != nil || len(links) != 0 {
		t.Fatal("withdrawn parent", links, err)
	}
}
