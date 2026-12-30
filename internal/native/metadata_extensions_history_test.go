package native_test

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestExtensionMetadataWorkbenchUpgradeAndRename(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"opencode": f.root}
	f.save(t)
	path := filepath.Join(f.root, "opencode.db")
	client := historyFixtureDB(t, path)
	historyFixtureExec(t, client, `PRAGMA journal_mode=WAL;
		CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT,title TEXT,model TEXT,tokens_input INTEGER,tokens_output INTEGER);
		CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,data TEXT,time_created INTEGER);
		CREATE TABLE part(id TEXT PRIMARY KEY,message_id TEXT,data TEXT);
		INSERT INTO part VALUES('p1','q','{"type":"text","text":"Question"}'),('p2','a','{"type":"text","text":"Answer"}');`)
	historyFixtureExec(t, client, `INSERT INTO session VALUES('s',?,'Planning','{"id":"model-a"}',20,8),('empty',?,'Not a chat',NULL,NULL,NULL)`, f.cwd, f.cwd)
	historyFixtureExec(t, client, `INSERT INTO message VALUES('q','s','{"role":"user"}',?),('a','s','{"role":"assistant"}',?)`, f.ts, f.ts+1)
	if report := f.scan(t); report.Added != 2 {
		t.Fatal(report)
	}
	first := historyFixtureThread(t, f, "s")
	if first.Title != "Planning" || first.Model != "model-a" || first.Tokens != 28 || first.Count != 2 {
		t.Fatalf("first read: %+v", first)
	}
	if err := f.st.SetHistoryFlags(t.Context(), f.cfg.Collector.Roots, first, true, true); err != nil {
		t.Fatal(err)
	}
	local := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	batch := func() []store.NativeMessage {
		t.Helper()
		rows, err := f.st.NativeBatch(f.cfg.Collector.Roots, 100, 0)
		if err != nil || len(rows) != 2 {
			t.Fatalf("queue: %d %v", len(rows), err)
		}
		return rows
	}
	before := batch()
	historyFixtureExec(t, local, `DELETE FROM history_metadata; DELETE FROM watermarks WHERE source LIKE 'history_metadata_%'`)
	if report := f.scan(t); report.Skipped != 1 || report.Changed != 0 || report.Added != 0 {
		t.Fatalf("upgrade replayed a transcript: %+v", report)
	}
	var headers int
	if err := local.QueryRow("SELECT count(*) FROM history_metadata").Scan(&headers); err != nil || headers != 1 {
		t.Fatalf("header-only session reached history: %d, %v", headers, err)
	}
	if got := historyFixtureThread(t, f, "s"); got.Title != first.Title || got.Model != first.Model || got.Tokens != first.Tokens {
		t.Fatalf("upgrade: %+v", got)
	}
	historyFixtureExec(t, client, "UPDATE session SET title='Final plan',tokens_output=16 WHERE id='s'")
	if report := f.scan(t, path+"-wal"); report.Added != 0 {
		t.Fatalf("title update added messages: %+v", report)
	}
	got := historyFixtureThread(t, f, "s")
	if got.Title != "Final plan" || got.Tokens != 36 || !got.Favorite || !got.Pinned || got.Count != 2 {
		t.Fatalf("title update: %+v", got)
	}
	for i, row := range batch() {
		if row.Revision != before[i].Revision || row.ID != before[i].ID || row.UID != before[i].UID {
			t.Fatal("metadata altered queued turns")
		}
	}
}
