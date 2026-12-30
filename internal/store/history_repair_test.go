package store

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

func editTestHistoryCache(t *testing.T, s *Store, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(s.homeDir, historyCacheName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), statement); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryIndexRepairIncompleteCache(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "r"}
	msg := NativeMessage{Host: "codex", Root: "r", Session: "s", UID: "one", TS: 1, Role: "user", Body: "needle", Status: "history"}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "test", Stamp: "initial"}, []NativeMessage{msg}); err != nil {
		t.Fatal(err)
	}
	m, err := historymatch.New("needle", true)
	if err != nil {
		t.Fatal(err)
	}
	q := HistoryRequest{Matcher: m, Limit: 2, Accept: func(_, _, _ string) bool { return true }}
	check := func() {
		t.Helper()
		if err := s.RefreshHistoryIndex(ctx); err != nil {
			t.Fatal(err)
		}
		if rows := compareIndex(t, s, roots, q); len(rows) != 1 || rows[0].Hits != 1 {
			t.Fatal("incomplete search after repair", rows)
		}
	}
	check()
	for _, table := range []string{"grams", "turns", "parts", "manifest"} {
		editTestHistoryCache(t, s, "DROP TABLE "+table)
		if _, total, err := s.AgentHistory(ctx, roots, q); err != nil || total != 1 {
			t.Fatalf("fallback while %s is missing: %v, %d", table, err, total)
		}
		check()
	}
	// DDL on the source DB invalidates any cache with the old generation,
	// including a snapshot whose old revision number still agrees.
	for _, object := range []string{"TABLE history_file_changes", "TABLE history_changes", "TRIGGER history_track_origin_edit"} {
		previous, _ := historyClockForTest(t, s)
		if _, err := s.db.Exec("DROP " + object); err != nil {
			t.Fatal(err)
		}
		check()
		if next, _ := historyClockForTest(t, s); next == previous {
			t.Fatalf("repaired %s without changing generation", object)
		}
	}
}

func TestHistoryFileChangesRefreshStateOnly(t *testing.T) {
	s := historyFixture(t)
	ctx := t.Context()
	roots := map[string]string{"codex": "r"}
	batch := make([]NativeMessage, 96)
	for i := range batch {
		batch[i] = NativeMessage{Host: "codex", Root: "r", Session: "s", UID: strconv.Itoa(i), TS: int64(i + 1), Role: "user", Body: "needle", Status: "history"}
	}
	f := NativeFile{Key: "source", Stamp: "done"}
	commit := func(rows []NativeMessage) {
		t.Helper()
		if _, _, err := s.CommitNative(ctx, f, rows); err != nil {
			t.Fatal(err)
		}
		f.Revision++
	}
	commit(batch)
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "mirror", Stamp: "ok"}, batch); err != nil {
		t.Fatal(err)
	}
	m, err := historymatch.New("needle", true)
	if err != nil {
		t.Fatal(err)
	}
	q := HistoryRequest{Matcher: m, Limit: 2, Accept: func(_, _, _ string) bool { return true }}
	check := func(archive, incomplete bool) {
		t.Helper()
		if err := s.RefreshHistoryIndex(ctx); err != nil {
			t.Fatal(err)
		}
		rows := compareIndex(t, s, roots, q)
		if len(rows) != 1 || rows[0].Archived != archive || rows[0].Incomplete != incomplete || rows[0].Hits != len(batch) {
			t.Fatalf("archive=%t incomplete=%t: %+v", archive, incomplete, rows)
		}
	}
	check(false, false)
	editTestHistoryCache(t, s, `CREATE TRIGGER keep_turn BEFORE DELETE ON turns
 BEGIN SELECT RAISE(ABORT,'file state forced text reindex'); END`)
	_, before := historyClockForTest(t, s)
	f.Stamp = "partial"
	commit(nil)
	check(false, false) // The second source still sees every message.
	if err := s.NativeFault(ctx, "mirror", true); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	f.Stamp, f.RelativePath = "complete", "archived_sessions/test"
	commit(nil)
	check(true, false)
	f.RelativePath = "active/test"
	commit(nil)
	check(false, false)
	var files, messages int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM history_file_changes WHERE rev>?),
 (SELECT count(*) FROM history_changes WHERE rev>?)`, before, before).Scan(&files, &messages); err != nil || files != 2 || messages != 0 {
		t.Fatal("file changes must stay independent of message count", files, messages, err)
	}
}
