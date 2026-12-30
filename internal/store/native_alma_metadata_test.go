package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAlmaHeaderFollowsWorkspaceAndAuthority(t *testing.T) {
	for _, tc := range []struct {
		name               string
		export, replaceIDs bool
	}{
		{"move", false, false},
		{"move-to-new-turns", false, true},
		{"export-to-database", true, false},
		{"export-to-other-turns", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s := t.Context(), historyFixture(t)
			roots := map[string]string{"alma": "root"}
			primary := NativeFile{Key: "db", RelativePath: "chat_threads.db", Stamp: "complete", AlmaRoot: "root", AlmaSessions: []string{"s", "p", "p2"}}
			src := &primary
			dir := "/a"
			if tc.export {
				src = &NativeFile{Key: "backup", RelativePath: "threads.json", Stamp: "complete"}
				dir = ""
			}
			write := func(f *NativeFile, suffix string) {
				t.Helper()
				var batch []NativeMessage
				f.SnapshotUIDs = []string{}
				for _, sid := range []string{"s", "p", "p2"} {
					m := NativeMessage{UID: sid + suffix, Host: "alma", Root: "root", Session: sid, Role: "user", Body: "question " + sid, Status: "history", CWD: dir, TS: 1}
					batch = append(batch, m)
					f.SnapshotUIDs = append(f.SnapshotUIDs, m.UID)
				}
				if _, _, err := s.CommitNative(ctx, *f, batch); err != nil {
					t.Fatal(err)
				}
				f.Revision++
			}
			save := func(meta SessionMetadata) {
				t.Helper()
				meta.Session = "s"
				if err := s.SaveHistoryMetadata(ctx, "alma", "root", []SessionMetadata{meta}); err != nil {
					t.Fatal(err)
				}
			}
			read := func(indexed bool) HistoryThread {
				t.Helper()
				project := dir
				if project == "" {
					project = HistoryUnassigned
				}
				th := inspectFixtureThread(t, s, roots, "alma", "s", project, indexed)
				info, err := s.InspectHistory(ctx, roots, th)
				if err != nil {
					t.Fatal(err)
				}
				return info
			}
			checkParent := func(th HistoryThread, parent string) {
				t.Helper()
				links, n, err := s.AgentRelations(ctx, roots, th, 0, 5)
				if err != nil || parent == "" && n != 0 || parent != "" && (n != 1 || !links[0].Parent || links[0].Session != parent) {
					t.Fatalf("expected parent %q, got %+v, %v", parent, links, err)
				}
			}
			write(src, "")
			save(SessionMetadata{Title: "old header", Model: "old model", Source: "desktop", GitBranch: "old branch", Tokens: 50, ParentSession: "p", Relation: "fork"})
			old := read(false)
			if err := s.SetHistoryFlags(ctx, roots, old, true, true); err != nil {
				t.Fatal(err)
			}
			// A normal reread can supplement optional fields independently.
			write(src, "")
			save(SessionMetadata{Tokens: 100})
			if err := s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
			old = read(true)
			if old.Title != "old header" || old.Model != "old model" || old.Tokens != 100 {
				t.Fatalf("lost a current header: %+v", old)
			}
			checkParent(old, "p")

			if !tc.export {
				dir = "/b"
			}
			suffix := ""
			if tc.replaceIDs {
				suffix = "-new"
			}
			write(&primary, suffix)
			// Visibility changes before the scanner flushes the new headers.
			// Do not depend on a replacement row being present at all.
			assertClean := func(indexed bool) {
				t.Helper()
				got := read(indexed)
				if got.Title != "" || got.Model != "" || got.GitBranch != "" || got.Tokens != 0 || got.Source != "" || !got.Favorite || !got.Pinned || got.Count != 1 {
					t.Fatalf("stale header or lost user state: %+v", got)
				}
				checkParent(got, "")
				page, err := s.History(ctx, roots, HistoryFilter{Host: "alma", Query: "old header"})
				if err != nil || page.Total != 0 {
					t.Fatalf("old GUI result: %+v, %v", page, err)
				}
			}
			assertClean(false)
			save(SessionMetadata{})
			if err := s.RefreshHistoryIndex(ctx); err != nil {
				t.Fatal(err)
			}
			assertClean(true)
			if !tc.export {
				if _, err := s.InspectHistory(ctx, roots, old); !errors.Is(err, ErrHistoryUnavailable) {
					t.Fatalf("stale project: %v", err)
				}
			}
			save(SessionMetadata{Model: "replacement", ParentSession: "p2", Relation: "fork"})
			got := read(true)
			if got.Title != "" || got.Model != "replacement" {
				t.Fatalf("new header: %+v", got)
			}
			checkParent(got, "p2")
		})
	}
}

func TestAlmaPrivateClaimInvalidatesExportHeaders(t *testing.T) {
	ctx, s := t.Context(), historyFixture(t)
	f := NativeFile{Key: "export", RelativePath: "threads.json", Stamp: "ok"}
	m := NativeMessage{UID: "q", Host: "alma", Root: "root", Session: "s", TS: 1, Role: "user", Body: "question", Status: "unassigned"}
	if _, _, err := s.CommitNative(ctx, f, []NativeMessage{m}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistoryMetadata(ctx, "alma", "root", []SessionMetadata{{Session: "s", Title: "backup title", ParentSession: "p", Relation: "fork"}}); err != nil {
		t.Fatal(err)
	}
	db := NativeFile{Key: "db", RelativePath: "chat_threads.db", AlmaRoot: "root", AlmaSessions: []string{"s"}, Stamp: "ok", SnapshotUIDs: []string{}}
	if _, _, err := s.CommitNative(ctx, db, nil); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM history_metadata) + (SELECT count(*) FROM history_parents)`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("inactive export left %d headers: %v", count, err)
	}
}

func TestAlmaHeaderFollowsFirstCommittedChunk(t *testing.T) {
	ctx, s := t.Context(), historyFixture(t)
	f := NativeFile{Key: "db", RelativePath: "chat_threads.db", Stamp: "ok", AlmaRoot: "root", AlmaSessions: []string{"one", "two"}, SnapshotUIDs: []string{"one", "two"}}
	m := NativeMessage{UID: "one", Session: "one", Host: "alma", Root: "root", Role: "user", Body: "question", CWD: "/a", Status: "history"}
	other := m
	other.UID, other.Session = "two", "two"
	if _, _, err := s.CommitNative(ctx, f, []NativeMessage{m, other}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistoryMetadata(ctx, "alma", "root", []SessionMetadata{
		{Session: "one", Title: "one title", ParentSession: "two", Relation: "fork"},
		{Session: "two", Title: "two title"},
	}); err != nil {
		t.Fatal(err)
	}
	roots := map[string]string{"alma": "root"}
	check := func(dir, title string, parents int) {
		t.Helper()
		one := inspectFixtureThread(t, s, roots, "alma", "one", dir, false)
		two := inspectFixtureThread(t, s, roots, "alma", "two", "/a", false)
		if one.Title != title || two.Title != "two title" {
			t.Fatalf("headers after switch: %+v / %+v", one, two)
		}
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM history_parents WHERE session='one'").Scan(&count); err != nil || count != parents {
			t.Fatalf("parent count %d: %v", count, err)
		}
	}
	f.Stamp, f.SnapshotUIDs, f.Revision = "partial", nil, 1
	m.CWD = "/b"
	// Fail after the header check. A rejected move must leave the old
	// header, its parent and the prior file checkpoint intact.
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER fail_move BEFORE UPDATE OF cwd ON native_messages
 WHEN OLD.cwd<>NEW.cwd BEGIN SELECT RAISE(ABORT,'rollback move'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitNative(ctx, f, []NativeMessage{m}); err == nil {
		t.Fatal("expected rejected move")
	}
	check("/a", "one title", 1)
	if _, err := s.db.ExecContext(ctx, "DROP TRIGGER fail_move"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitNative(ctx, f, []NativeMessage{m}); err != nil {
		t.Fatal(err)
	}
	check("/b", "", 0)
}

func TestAlmaDelayedMetadataChecksBatchCheckpointAndOwnership(t *testing.T) {
	ctx, s := t.Context(), historyFixture(t)
	late, err := Open(s.homeDir, filepath.Join(s.homeDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer late.Close()
	roots := map[string]string{"alma": "root"}
	commit := func(f *NativeFile, batch ...NativeMessage) {
		t.Helper()
		if _, _, err := s.CommitNative(ctx, *f, batch); err != nil {
			t.Fatal(err)
		}
		f.Revision++
	}
	save := func(st *Store, f NativeFile, rows ...SessionMetadata) {
		t.Helper()
		if err := st.SaveAlmaMetadata(ctx, "root", f, rows); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sid, project, title, parent string) {
		t.Helper()
		current := inspectFixtureThread(t, s, roots, "alma", sid, project, false)
		var actual string
		if err := s.db.QueryRowContext(ctx, `SELECT coalesce((SELECT parent FROM history_parents WHERE session=?),'')`, sid).Scan(&actual); err != nil || actual != parent || current.Title != title {
			t.Fatalf("%s header %q, parent %q: %v", sid, current.Title, actual, err)
		}
	}
	backup := NativeFile{Key: "backup", RelativePath: "threads.json", Stamp: "ok"}
	one := NativeMessage{UID: "one", Session: "one", Host: "alma", Root: "root", Role: "user", Body: "question", Status: "unassigned"}
	two := one
	two.UID, two.Session = "two", "two"
	commit(&backup, one, two)
	db := NativeFile{Key: "db", RelativePath: "chat_threads.db", Stamp: "partial", AlmaRoot: "root", AlmaSessions: []string{"one"}}
	one.CWD, one.Status = "/a", "history"
	commit(&db, one)
	// The competing scan has not finished reconciling export origins. Its
	// first primary turn must still block the backup's delayed header.
	stale := SessionMetadata{Session: "one", Title: "obsolete", ParentSession: "stale", Relation: "fork"}
	save(late, backup, stale, SessionMetadata{Session: "two", Title: "backup title", ParentSession: "external", Relation: "fork"})
	check("one", "/a", "", "")
	check("two", HistoryUnassigned, "backup title", "external")
	save(late, db, stale)
	check("one", "/a", "", "")
	db.Stamp, db.SnapshotUIDs = "complete", []string{"one"}
	commit(&db, one)
	previous := db
	save(s, previous, SessionMetadata{Session: "one", Title: "visible", ParentSession: "parent", Relation: "fork"})
	check("one", "/a", "visible", "parent")
	one.CWD = "/b"
	commit(&db, one)
	save(late, previous, stale)
	save(late, backup, stale)
	check("one", "/b", "", "")
	save(s, db, SessionMetadata{Session: "one", Title: "current", ParentSession: "new", Relation: "fork"})
	save(late, previous, stale)
	check("one", "/b", "current", "new")
}
