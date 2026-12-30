package native_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestAlmaSnapshotVisibilityAndExportReplay(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), "alma")
	if err := clients.Write(root, "alma", f.cwd, "question", "answer", f.ts); err != nil {
		t.Fatal(err)
	}
	f.cfg.Collector.Roots = map[string]string{"alma": root}
	f.save(t)
	dbPath := filepath.Join(root, "chat_threads.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := db.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0")
	if r := f.scan(t); r.Added != 2 {
		t.Fatalf("initial scan %+v", r)
	}
	check := func(q string, want int) {
		t.Helper()
		h, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Host: "alma", Query: q})
		if err != nil || h.Total != want {
			t.Fatalf("query %q got %d, want %d: %v", q, h.Total, want, err)
		}
	}
	check("answer", 1)
	check("obsolete", 0)
	exec(`UPDATE chat_threads SET metadata='{"activePath":["q","old"]}'`)
	if r := f.scan(t, dbPath+"-wal"); r.Added != 1 {
		t.Fatalf("change from WAL %+v", r)
	}
	check("answer", 0)
	check("obsolete", 1)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 2 {
		t.Fatalf("queue %d %v", n, err)
	}
	exec("UPDATE chat_threads SET is_incognito=1")
	f.scan(t, dbPath+"-wal")
	check("question", 0)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("hidden queue %d %v", n, err)
	}
	exec("UPDATE chat_threads SET is_incognito=0")
	f.scan(t, dbPath+"-wal")
	check("question", 1)
	thread := fmt.Sprintf(`{"id":"preview-%d","messages":[{"id":"q","threadId":"preview-%d","timestamp":%d,"message":{"role":"user","parts":[{"type":"text","text":"question"}]}}]}`, f.ts, f.ts, f.ts)
	export := filepath.Join(root, "exports", "thread.json")
	writeScanFile(t, export, thread)
	if r := f.scan(t, export); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("duplicate export %+v", r)
	}
	if r := f.scan(t); r.Added != 0 || r.Changed != 0 {
		t.Fatalf("repeat sweep %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 2 {
		t.Fatalf("duplicate queue %d %v", n, err)
	}
	// An earlier export cannot keep a private copy public or revive an
	// inactive answer when the source database later changes.
	exec("UPDATE chat_threads SET is_incognito=1")
	f.scan(t, dbPath+"-wal")
	check("question", 0)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("private after export %d %v", n, err)
	}
	stale := strings.ReplaceAll(thread, "question", "superseded exported question")
	writeScanFile(t, export, stale)
	f.scan(t, export)
	check("superseded", 0)
	exec("UPDATE chat_threads SET is_incognito=0")
	f.scan(t, dbPath+"-wal")
	check("question", 1)
	check("superseded", 0)
	exec("ALTER TABLE workspaces ADD COLUMN remote_host_id TEXT; ALTER TABLE workspaces ADD COLUMN is_temporary INTEGER; UPDATE workspaces SET remote_host_id='remote'")
	f.scan(t, dbPath+"-wal")
	check("question", 1)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("remote queue %d %v", n, err)
	}
	exec("UPDATE workspaces SET remote_host_id=NULL, is_temporary=1")
	f.scan(t, dbPath+"-wal")
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("temporary queue %d %v", n, err)
	}
	moved := t.TempDir()
	exec("UPDATE workspaces SET is_temporary=0,path=?", moved)
	f.scan(t, dbPath+"-wal")
	pending, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(pending) != 2 || pending[0].CWD != moved || pending[1].CWD != moved {
		t.Fatalf("new workspace %+v %v", pending, err)
	}
	exec("DELETE FROM chat_threads")
	f.scan(t, dbPath+"-wal")
	check("question", 0)
	writeScanFile(t, export, thread)
	f.scan(t, export)
	check("question", 0)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("deleted after export %d %v", n, err)
	}

}

func TestAlmaPrivateDatabaseAndBackupOrder(t *testing.T) {
	t.Run("export-first", func(t *testing.T) { almaPrivateDatabaseAndBackup(t, true) })
	t.Run("private-db-first", func(t *testing.T) { almaPrivateDatabaseAndBackup(t, false) })
}

func almaPrivateDatabaseAndBackup(t *testing.T, exportFirst bool) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"alma": f.root}
	f.save(t)
	backup := filepath.Join(f.root, "threads.json")
	writeBackup := func() {
		writeScanFile(t, backup, `[{"id":"p","messages":[{"_dbId":"q","_createdAt":1,"role":"user","content":"private originally"}]},{"id":"external","messages":[{"_dbId":"q","_createdAt":2,"role":"user","content":"standalone export"}]}]`)
	}
	if exportFirst {
		writeBackup()
		if r := f.scan(t); r.Added != 2 {
			t.Fatalf("backup %+v", r)
		}
	}
	path := filepath.Join(f.root, "chat_threads.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE chat_threads(id TEXT PRIMARY KEY, is_incognito INT);
		CREATE TABLE chat_messages(id TEXT,thread_id TEXT,message TEXT);
		INSERT INTO chat_threads VALUES('p',1);`); err != nil {
		t.Fatal(err)
	}
	f.scan(t, path)
	if !exportFirst {
		writeBackup()
	}
	scan := f.scan(t, backup)
	if !exportFirst && scan.Added != 1 {
		t.Fatalf("first private export added %+v", scan)
	}
	for q, n := range map[string]int{"private": 0, "standalone": 1} {
		h, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Host: "alma", Query: q})
		if err != nil || h.Total != n {
			t.Fatalf("history %s %+v %v", q, h, err)
		}
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("unassigned exports %d %v", n, err)
	}
}

func TestAlmaAttachmentAndInheritedTurnsStayOutOfExtraction(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"alma": f.root}
	f.save(t)
	db, err := sql.Open("sqlite", filepath.Join(f.root, "chat_threads.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE workspaces(id TEXT PRIMARY KEY,path TEXT);
		CREATE TABLE chat_threads(id TEXT PRIMARY KEY,workspace_id TEXT,metadata TEXT);
		CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT,metadata TEXT,timestamp INTEGER);
		INSERT INTO chat_threads VALUES('fork','local','{"branchOf":"missing"}');`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO workspaces VALUES('local',?)", f.cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_messages VALUES
		('fork--old','fork','{"role":"user","content":"old copy"}','{"slotId":"old"}',?),
		('fork--file','fork','{"role":"user","parts":[{"type":"file","filename":"private.txt"}]}','{}',?),
		('fork--new','fork','{"role":"user","parts":[{"type":"text","text":"current prompt"},{"type":"image","url":"data:image/png;base64,abc"}]}','{}',?)`, f.ts, f.ts+1, f.ts+2); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if th := historyFixtureThread(t, f, "fork"); th.Count != 3 {
		t.Fatalf("history %+v", th)
	}
	queue, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(queue) != 1 || queue[0].Body != "current prompt" {
		t.Fatalf("unexpected extraction %+v %v", queue, err)
	}
}

func TestAlmaPrivateParentAfterExportedBranch(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"alma": f.root}
	f.save(t)
	backup := filepath.Join(f.root, "threads.json")
	writeScanFile(t, backup, `[{"id":"child","metadata":{"branchOf":"origin"},"messages":[
		{"_dbId":"u","_createdAt":1,"metadata":{"slotId":"source"},"role":"user","content":"inherited copy"},
		{"_dbId":"a","_createdAt":2,"role":"assistant","content":"branch only"}]}]`)
	f.scan(t)
	if th := historyFixtureThread(t, f, "child"); th.Count != 2 {
		t.Fatalf("surviving copy %+v", th)
	}
	dbPath := filepath.Join(f.root, "chat_threads.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE chat_threads(id TEXT PRIMARY KEY,is_incognito INT);
		CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT);
		INSERT INTO chat_threads VALUES('origin',1)`); err != nil {
		t.Fatal(err)
	}
	f.scan(t, dbPath)
	if th := historyFixtureThread(t, f, "child"); th.Count != 1 || strings.Contains(th.Title, "inherited") || strings.Contains(th.Snippet, "inherited") {
		t.Fatalf("parent still visible in unmodified backup %+v", th)
	}
	f.scan(t, backup)
	if th := historyFixtureThread(t, f, "child"); th.Count != 1 {
		t.Fatalf("replayed backup exposed parent %+v", th)
	}
}
