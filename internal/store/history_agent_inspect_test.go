package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func inspectFixtureThread(t *testing.T, s *Store, roots map[string]string, host, session, dir string, indexed bool) HistoryThread {
	t.Helper()
	ref := HistoryRef(host, roots[host], session, dir)
	q := HistoryRequest{Session: ref, MetadataOnly: true, Limit: 2, Accept: func(h, id, p string) bool {
		return HistoryRef(h, roots[h], id, p) == ref
	}}
	var rows []HistoryResult
	if indexed {
		rows = compareIndex(t, s, roots, q)
	} else {
		var err error
		rows, _, err = s.AgentHistory(t.Context(), roots, q)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(rows) != 1 || rows[0].Host != host || rows[0].Session != session || rows[0].Project != dir {
		t.Fatalf("projection: %+v", rows)
	}
	return rows[0].HistoryThread
}

func TestInspectHistoryLiveProjection(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"codex": "source"}
	add := func(id, session, dir, file string, ts int64) {
		t.Helper()
		m := NativeMessage{UID: id, Host: "codex", Root: "source", Session: session, Role: "user", Body: "question " + id, CWD: dir, TS: ts, Status: "history"}
		if _, _, err := s.CommitNative(ctx, NativeFile{Key: id, RelativePath: file, Stamp: "ok"}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	add("a", "one", "/p", "sessions/a", 8)
	add("b", "one", "/p", "sessions/b", 20)
	add("title", "missing", "/p", "sessions/fallback", 1)
	if err := s.SaveHistoryMetadata(ctx, "codex", "source", []SessionMetadata{{Session: "one", Title: "Heading", Source: "desktop", Model: "model", GitBranch: "feature", Tokens: 456}}); err != nil {
		t.Fatal(err)
	}
	read := func(indexed bool) HistoryThread {
		return inspectFixtureThread(t, s, roots, "codex", "one", "/p", indexed)
	}
	selected := read(false)
	if err := s.SetHistoryFlags(ctx, roots, selected, true, true); err != nil {
		t.Fatal(err)
	}
	assertSingle := func(before HistoryThread) {
		t.Helper()
		before.Snippet, before.Hits, before.HitID = "discard previous search", 55, 11
		got, err := s.InspectHistory(ctx, roots, before)
		if err != nil || got.Title != "Heading" || got.Model != "model" || got.GitBranch != "feature" || got.Source != "desktop" || got.Tokens != 456 || !got.Favorite || !got.Pinned ||
			got.Count != 2 || got.FirstTS != 8 || got.LastTS != 20 || got.Archived || got.Incomplete || got.Snippet != "" || got.Hits != 0 || got.HitID != 0 {
			t.Fatalf("metadata: %+v, %v", got, err)
		}
	}
	assertSingle(selected)
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	assertSingle(read(true))
	fallback := inspectFixtureThread(t, s, roots, "codex", "missing", "/p", true)
	if fallback.Title != "" {
		t.Fatal("metadata-only resolution read a turn", fallback)
	}
	// A previous list or search can carry the first question as a title.
	// An inspection must not echo it when the native title is missing.
	fallback.Title = "question title"
	if got, err := s.InspectHistory(ctx, roots, fallback); err != nil || got.Title != "" {
		t.Fatal("inspection included text from a turn", got, err)
	}

	// The older reference predates the split. Its title and flags must not
	// survive when the same native ID acquires an unrelated directory.
	add("other", "one", "/secret", "archived_sessions/other", 800)
	if err := s.NativeFault(ctx, "other", true); err != nil {
		t.Fatal(err)
	}
	assertSplit := func(before HistoryThread) {
		t.Helper()
		got, err := s.InspectHistory(ctx, roots, before)
		if err != nil || got.Project != "/p" || got.Title != "" || got.Model != "" || got.GitBranch != "" || got.Source != "" || got.Tokens != 0 || got.Favorite || got.Pinned ||
			got.Count != 2 || got.FirstTS != 8 || got.LastTS != 20 || got.Archived || got.Incomplete {
			t.Fatalf("leaked another projection: %+v, %v", got, err)
		}
	}
	assertSplit(selected)
	assertSplit(read(false))
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	assertSplit(read(true))
	other := inspectFixtureThread(t, s, roots, "codex", "one", "/secret", true)
	if got, err := s.InspectHistory(ctx, roots, other); err != nil || !got.Archived || !got.Incomplete || got.Count != 1 || got.LastTS != 800 {
		t.Fatal("source state", got, err)
	}
}

func TestAgentRelationsAuthorizationAndPages(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	const extra = "claude@0123456789abcdef01234567"
	roots := map[string]string{"claude": "personal", extra: "work", "codex": "other"}
	var messages []NativeMessage
	add := func(host, session, dir, owner, branch string, subagent bool) {
		messages = append(messages, NativeMessage{UID: fmt.Sprint(len(messages)), Host: host, Root: roots[host], Session: session, CWD: dir, Role: "user", Body: "text", TS: 10, Status: "history", Owner: owner, Branch: branch, Subagent: subagent})
	}
	add(extra, "parent", "/p", "", "", false)
	add(extra, "one", "/p", "parent", "", false)
	add(extra, "one", "/p", "", "lane", false)
	add(extra, "one", "/p", "", "lane", false)
	add(extra, "one", "/p", "", "agent", true)
	add(extra, "one", "/hidden", "", "other-lane", true)
	add(extra, "meta", "/p", "", "", false)
	add(extra, "moved", "/p", "", "", false)
	add(extra, "moved", "/hidden", "", "", false)
	add(extra, "elsewhere", "/hidden", "one", "", true)
	add(extra, "conflict", "/p", "one", "", true)
	add(extra, "conflict", "/p", "parent", "", true)
	add("claude", "one", "/p", "", "", false)
	add("claude", "personal-only", "/p", "one", "", true)
	add("codex", "other-client", "/p", "one", "", true)
	const children = 207
	for i := range children {
		add(extra, fmt.Sprintf("task%03d", i), "/p", "one", "", true)
	}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "logs", Stamp: "ok"}, messages); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistoryMetadata(ctx, extra, "work", []SessionMetadata{
		{Session: "meta", ParentSession: "one", Relation: "fork"},
		{Session: "moved", ParentSession: "one", Relation: "fork"},
	}); err != nil {
		t.Fatal(err)
	}
	read := func(st *Store, indexed bool) {
		t.Helper()
		root := inspectFixtureThread(t, st, roots, extra, "one", "/p", indexed)
		gui, err := st.HistoryRelations(ctx, roots, root)
		if err != nil || len(gui) != children+4 {
			t.Fatalf("desktop relation count: %d, %v", len(gui), err)
		}
		var pages []HistoryRelation
		for offset := 0; offset < len(gui); offset += 37 {
			links, n, err := st.AgentRelations(ctx, roots, root, offset, 37)
			if err != nil || n != len(gui) || len(links) != min(37, len(gui)-offset) {
				t.Fatalf("offset %d: %+v, %d, %v", offset, links, n, err)
			}
			pages = append(pages, links...)
		}
		if !slices.Equal(pages, gui) || !pages[0].Parent || pages[0].Session != "parent" || pages[len(pages)-1].Session != "task206" {
			t.Fatal("pagination changed relation order")
		}
		if links, n, err := st.AgentRelations(ctx, roots, root, len(gui)+10, 7); err != nil || n != len(gui) || len(links) != 0 {
			t.Fatal("past end", links, n, err)
		}
		seen := map[string]bool{}
		for _, link := range pages {
			seen[link.Session] = true
			if link.Anchor > 0 {
				tr, err := st.TranscriptWindow(ctx, roots, root, link.Anchor, 0, 1, 0)
				if err != nil || link.Session != root.Session || len(tr.Messages) != 1 || tr.Messages[0].Branch != link.Branch {
					t.Fatalf("inaccessible local anchor: %+v", link)
				}
			}
		}
		if !seen["meta"] || seen["moved"] || seen["elsewhere"] || seen["personal-only"] || seen["other-client"] || seen["conflict"] {
			t.Fatal("cross-scope or ambiguous relationship")
		}
		for _, target := range []string{"parent", "meta", "task206"} {
			other := inspectFixtureThread(t, st, roots, extra, target, "/p", indexed)
			links, n, err := st.AgentRelations(ctx, roots, other, 0, 5)
			if err != nil || n != 1 || links[0].Session != "one" {
				t.Fatalf("reverse link %q: %+v %v", target, links, err)
			}
		}
	}
	read(s, false)
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnly(s.homeDir, filepath.Join(s.homeDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	read(reader, true)
}

func TestAgentInspectRejectsStaleOrUnscopedRows(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"cursor_ide": "ide"}
	add := func(host string) {
		m := NativeMessage{Host: host, Root: roots[host], UID: host, Session: "same", Role: "user", CWD: "/p", TS: 1, Status: "history", Body: "text"}
		if _, _, err := s.CommitNative(ctx, NativeFile{Key: host, Stamp: "ok"}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	add("cursor_ide")
	row := inspectFixtureThread(t, s, roots, "cursor_ide", "same", "/p", false)
	reject := func(grants map[string]string, r HistoryThread) {
		t.Helper()
		if got, err := s.InspectHistory(ctx, grants, r); !errors.Is(err, ErrHistoryUnavailable) || got != (HistoryThread{}) {
			t.Fatal("inspection accepted stale selection", got, err)
		}
		if links, n, err := s.AgentRelations(ctx, grants, r, 0, 2); !errors.Is(err, ErrHistoryUnavailable) || n != 0 || len(links) != 0 {
			t.Fatal("relations accepted stale selection", links, n, err)
		}
	}
	reject(nil, row)
	reject(map[string]string{"cursor_ide": "changed"}, row)
	forged := row
	forged.Project = "/other"
	reject(roots, forged)
	desktop, err := s.History(ctx, roots, HistoryFilter{})
	if err != nil || desktop.Total != 1 {
		t.Fatal("desktop fixture", err)
	}
	reject(roots, desktop.Threads[0])
	if links, n, err := s.AgentRelations(ctx, roots, row, 0, 5); err != nil || n != 0 || len(links) != 0 {
		t.Fatal("visible session without links", links, n, err)
	}
	roots["cursor"] = "preferred"
	add("cursor")
	reject(roots, row)
	delete(roots, "cursor")
	if _, err := s.db.ExecContext(ctx, "UPDATE native_origins SET hidden=1 WHERE file_key='cursor_ide'"); err != nil {
		t.Fatal(err)
	}
	reject(roots, row)
}
