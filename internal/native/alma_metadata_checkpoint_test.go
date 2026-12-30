package native_test

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestAlmaMetadataCheckpointAcrossChunksAndBackfill(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"alma": f.root}
	f.save(t)
	path := filepath.Join(f.root, "chat_threads.db")
	db := historyFixtureDB(t, path)
	historyFixtureExec(t, db, `CREATE TABLE workspaces(id TEXT PRIMARY KEY,path TEXT);
 CREATE TABLE chat_threads(id TEXT PRIMARY KEY,title TEXT,model TEXT,metadata TEXT,workspace_id TEXT);
 CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT,timestamp INTEGER);
 WITH RECURSIVE ids(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM ids WHERE n<137)
 INSERT INTO chat_threads SELECT 's'||n,'title'||n,'vendor:model'||n,
 CASE WHEN n=1 THEN '{"branchOf":"s2"}' ELSE '{}' END,'w' FROM ids;
 INSERT INTO chat_messages SELECT id||'--q',id,'{"role":"user","content":"current turn"}',1 FROM chat_threads;`)
	if _, err := db.Exec("INSERT INTO workspaces VALUES('w',?)", f.cwd); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		page, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Host: "alma", Limit: 200})
		if err != nil || len(page.Threads) != 137 {
			t.Fatalf("threads %d, %v", len(page.Threads), err)
		}
		for _, thread := range page.Threads {
			if thread.Title != "title"+thread.Session[1:] || thread.Model != "model"+thread.Session[1:] {
				t.Fatalf("header lost at chunk boundary: %+v", thread)
			}
			if thread.Session == "s1" {
				links, err := f.st.HistoryRelations(t.Context(), f.cfg.Collector.Roots, thread)
				if err != nil || len(links) != 1 || !links[0].Parent || links[0].Session != "s2" {
					t.Fatalf("relationships %+v, %v", links, err)
				}
			}
		}
	}
	if report := f.scan(t); report.Added != 137 {
		t.Fatal(report)
	}
	check()
	state := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	historyFixtureExec(t, state, `DELETE FROM history_metadata; DROP TABLE history_parents; DELETE FROM watermarks WHERE source LIKE 'history_metadata_%';`)
	if report := f.scan(t); report.Added != 0 || report.Changed != 0 {
		t.Fatalf("metadata backfill replayed transcripts: %+v", report)
	}
	check()
	moved := t.TempDir()
	if _, err := db.Exec("UPDATE workspaces SET path=?", moved); err != nil {
		t.Fatal(err)
	}
	historyFixtureExec(t, db, `UPDATE chat_threads SET title='',model='',metadata='{}' WHERE id='s1'`)
	if report := f.scan(t, path); report.Added != 0 {
		t.Fatal(report)
	}
	page, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Host: "alma", Project: moved, Limit: 200})
	if err != nil || len(page.Threads) != 137 {
		t.Fatalf("moved threads %d, %v", len(page.Threads), err)
	}
	for _, thread := range page.Threads {
		if thread.Session != "s1" {
			continue
		}
		links, err := f.st.HistoryRelations(t.Context(), f.cfg.Collector.Roots, thread)
		if err != nil || len(links) != 0 || thread.Title == "title1" || thread.Model != "" {
			t.Fatalf("previous project metadata: %+v, %+v, %v", thread, links, err)
		}
		return
	}
	t.Fatal("missing moved thread")
}
