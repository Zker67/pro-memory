package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRecentPageWithMirrorsAndRevocations(t *testing.T) {
	if !recentPageWorthwhile(8000, 7800, 5) {
		t.Fatal("a small proportion of suppressed mirrors disabled first-page lookup")
	}
	if recentPageWorthwhile(8000, 100, 5) || recentPageWorthwhile(8000, 7800, 7500) {
		t.Fatal("expected a grant-first lookup for sparse grants or a deep page")
	}
}

func TestHistoryRecentAcrossGrantsAndIndexUpgrade(t *testing.T) {
	s, ctx := historyFixture(t), t.Context()
	roots := map[string]string{"codex": "first", "claude": "second"}
	var batch []NativeMessage
	for i := 0; i < 256; i++ {
		id := fmt.Sprintf("row-%d", i)
		host := []string{"codex", "claude"}[i%2]
		if i >= 128 {
			host = "claude" // A revoked client can own the entire newest page.
		}
		batch = append(batch, NativeMessage{Host: host, Root: roots[host], Session: id, UID: id, CWD: "/p", Status: "history", TS: int64(i / 4), Role: "user", Body: "entry " + id})
	}
	if _, _, err := s.CommitNative(ctx, NativeFile{Key: "one", Stamp: "ok"}, batch); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	check := func() {
		for _, grants := range []map[string]string{roots, {"codex": "first"}, {"claude": "second", "codex": "changed"}} {
			for _, offset := range []int{0, 5, 19, 60, 129} {
				q := HistoryRequest{AllDirectories: true, Offset: offset, Limit: 5, Accept: func(_, _, _ string) bool { return true }}
				rows := compareIndex(t, s, grants, q)
				for _, row := range rows {
					if grants[row.Host] != row.root {
						t.Fatal("returned a revoked grant")
					}
				}
			}
		}
	}
	check()
	db, err := sql.Open("sqlite", filepath.Join(s.HomeDir(), historyCacheName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`DROP INDEX by_activity;
 CREATE TRIGGER keep_turn BEFORE DELETE ON turns BEGIN SELECT RAISE(ABORT,'unexpected index rebuild'); END;`); err != nil {
		t.Fatal(err)
	}
	check()
	var before, after int64
	if err := db.QueryRow("SELECT rev FROM manifest").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHistoryIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT rev FROM manifest WHERE EXISTS (SELECT 1 FROM sqlite_schema WHERE name='by_activity')").Scan(&after); err != nil || before != after {
		t.Fatalf("upgrade changed snapshot %d %d: %v", before, after, err)
	}
	check()
}

func TestHistoryReaderWithoutMemoryFTS(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "test.db")
	if _, err := OpenHistoryReader(home, path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE projects(project_key,root,role,status,realm,updated_at,name);
 INSERT INTO projects VALUES('sample','dir','project','active','work',0,'name')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenHistoryReader(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.HistoryProjects(t.Context())
	if err != nil || len(got) != 1 || got[0].Key != "sample" || got[0].Realm != "work" {
		t.Fatal(got, err)
	}
	if _, err := s.db.Exec("DELETE FROM projects"); err == nil {
		t.Fatal("history reader accepted a write")
	}
	if s, err := OpenReadOnly(home, path); err == nil {
		s.Close()
		t.Fatal("diagnostics must still validate facts_fts")
	}
}
