package native_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

func TestOpenCodeWALReadyAndReplay(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"opencode": f.root}
	f.save(t)
	path := filepath.Join(f.root, "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
        CREATE TABLE session(id TEXT PRIMARY KEY, directory TEXT);
        CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT, data TEXT, time_created INTEGER);
        CREATE TABLE part(id TEXT PRIMARY KEY, message_id TEXT, session_id TEXT, data TEXT);
        INSERT INTO part VALUES ('1','user','s','{"type":"text","text":"question"}'),
          ('2','bot','s','{"type":"text","text":"in progress"}'),
          ('3','digest','s','{"type":"text","text":"auto summary"}');`)
	exec("INSERT INTO session VALUES('s',?)", f.cwd)
	exec(`INSERT INTO message VALUES('user','s','{"role":"user"}',?),
        ('bot','s','{"role":"assistant","time":{"created":100}}',?),
        ('digest','s','{"role":"assistant","summary":true}',?)`, f.ts, f.ts+1, f.ts+2)
	if r := f.scan(t); r.Added != 1 {
		t.Fatalf("summary or unfinished turn imported: %+v", r)
	}
	exec(`BEGIN; UPDATE part SET data='{"type":"text","text":"answer"}' WHERE id='2';
        UPDATE message SET data='{"role":"assistant","time":{"created":100,"completed":101}}' WHERE id='bot'; COMMIT;`)
	if r := f.scan(t, path+"-wal", path); r.Added != 1 {
		t.Fatalf("completed assistant missed: %+v", r)
	}
	if r := f.scan(t, path+"-wal"); r.Added != 0 {
		t.Fatalf("duplicate notification replayed: %+v", r)
	}
	if r := f.scan(t); r.Added != 0 || r.Skipped != 1 {
		t.Fatalf("unchanged DB reparsed: %+v", r)
	}
	got, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(got) != 2 || got[0].Body != "question" || got[1].Body != "answer" {
		t.Fatalf("unexpected ready rows %+v, %v", got, err)
	}
}

func TestZCodeDesktopIndexWALSweepAndRecovery(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), ".zcode")
	f.cfg.Collector.Roots = map[string]string{"zcode": root}
	f.save(t)
	cli := filepath.Join(root, "cli", "db", "db.sqlite")
	index := filepath.Join(root, "v2", "tasks-index.sqlite")
	for _, dir := range []string{filepath.Dir(cli), filepath.Dir(index)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	open := func(path string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { db.Close() })
		return db
	}
	exec := func(db *sql.DB, q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	main := open(cli)
	exec(main, `CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT);
        CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,time_created INTEGER,data TEXT);
        CREATE TABLE part(id TEXT PRIMARY KEY,message_id TEXT,data TEXT);`)
	for _, id := range []string{"active", "imported", "deleted"} {
		exec(main, "INSERT INTO session VALUES(?,?)", id, f.cwd)
		exec(main, `INSERT INTO message VALUES(?,?,?,'{"role":"user"}')`, id, id, f.ts)
		exec(main, `INSERT INTO part VALUES(?,?,json_object('type','text','text',?))`, id, id, id)
	}
	tasks := open(index)
	exec(tasks, `PRAGMA journal_mode=WAL;PRAGMA wal_autocheckpoint=0;
        CREATE TABLE tasks(task_id TEXT,deleted INTEGER,migration_source TEXT);
        INSERT INTO tasks VALUES ('active',0,''),('imported',0,'claude'),('deleted',1,NULL);`)
	pending := func(want int64) {
		t.Helper()
		if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != want {
			t.Fatalf("pending %d want %d: %v", n, want, err)
		}
	}
	if r := f.scan(t); r.Added != 1 || r.Files != 1 {
		t.Fatalf("unexpected desktop snapshot %+v", r)
	}
	pending(1)
	exec(tasks, "UPDATE tasks SET deleted=1 WHERE task_id='active'")
	if r := f.scan(t, index+"-wal", index); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("index-only update missed %+v", r)
	}
	pending(0)
	exec(tasks, "UPDATE tasks SET deleted=0 WHERE task_id='active'")
	if r := f.scan(t); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("missed event not repaired %+v", r)
	}
	pending(1)
	exec(tasks, "ALTER TABLE tasks RENAME TO temporarily_missing")
	if r, err := native.Scan(t.Context(), f.st, f.cfg, nil); err != nil || r.Errors != 1 || r.Added != 0 {
		t.Fatalf("unknown schema not flagged %+v %v", r, err)
	}
	pending(1)
	exec(tasks, "ALTER TABLE temporarily_missing RENAME TO tasks")
	if r := f.scan(t); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("no recovery %+v", r)
	}
	pending(1)
	if err := tasks.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(index, index+".bak"); err != nil {
		t.Fatal(err)
	}
	if r, err := native.Scan(t.Context(), f.st, f.cfg, nil); err != nil || r.Errors != 1 || r.Added != 0 {
		t.Fatalf("previously seen index lost %+v %v", r, err)
	}
	pending(1)
	if err := os.Rename(index+".bak", index); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("recovered index replayed %+v", r)
	}
	pending(1)
}
