package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZCodeIndexScopeAndRecovery(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, ".zcode")
	cli := filepath.Join(root, "cli", "db", "db.sqlite")
	index := filepath.Join(root, "v2", "tasks-index.sqlite")
	for _, dir := range []string{filepath.Dir(cli), filepath.Dir(index)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(path, q string) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(cli, `CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT,parent_id TEXT,task_type TEXT);
        CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,data TEXT);
        CREATE TABLE part(id TEXT PRIMARY KEY,message_id TEXT,data TEXT);
        INSERT INTO session VALUES ('a','/test',NULL,'interactive'),('b','/test','a','selection_side_chat'),
        ('c','/test','b','workflow_child'),('d','/test','a','fork'),('e','/test',NULL,'interactive'),
        ('f','/test','g','workflow_child'),('g','/test','f','workflow_child'),('h','/test',NULL,'interactive');
        INSERT INTO message SELECT id,id,'{"role":"user"}' FROM session;
        INSERT INTO part SELECT id,id,json_object('type','text','text',id) FROM session;`)
	read := func(allowed string, prev Cursor, want string, fail bool) Cursor {
		t.Helper()
		var turns []string
		next, err := parseDBSource(t.Context(), "zcode", cli, allowed, prev, 0, func(r Record) error { turns = append(turns, r.Text); return nil })
		if fail != (err != nil) || strings.Join(turns, "") != want || fail && next != prev {
			t.Fatalf("want %q fail=%v, got %v, %v", want, fail, turns, err)
		}
		return next
	}
	read(root, Cursor{}, "abcdefgh", false)
	exec(index, `CREATE TABLE tasks(task_id TEXT,deleted INTEGER,migration_source TEXT);
        INSERT INTO tasks VALUES ('a',1,NULL),('e',0,'claude'),('f',1,NULL),('d',0,''),('h',0,NULL);`)
	if !zcodeTaskEvent(root, index+"-wal") || zcodeTaskEvent(filepath.Dir(cli), index) || zcodeTaskEvent(root, filepath.Join(root, "other", "tasks-index.sqlite")) {
		t.Fatal("index event crossed a grant")
	}
	read(filepath.Dir(cli), Cursor{}, "abcdefgh", false)
	read(filepath.Join(root, "cli"), Cursor{}, "abcdefgh", false)
	c := read(root, Cursor{}, "dh", false)
	exec(index, "ALTER TABLE tasks RENAME TO unavailable")
	read(root, c, "", true)
	read(filepath.Dir(cli), Cursor{}, "abcdefgh", false)
	exec(index, "ALTER TABLE unavailable RENAME TO tasks; ALTER TABLE tasks DROP COLUMN migration_source")
	c = read(root, c, "deh", false)
	if err := os.Rename(index, index+".bak"); err != nil {
		t.Fatal(err)
	}
	read(root, c, "", true)
	exec(index, "CREATE TABLE tasks(task_id TEXT,migration_source TEXT);INSERT INTO tasks VALUES('a','cli')")
	read(root, c, "defgh", false)
}

func TestZCodeLinkedTaskDirectoryRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, ".zcode")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "elsewhere")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(root, "v2")); err != nil {
		t.Skip("directory symlinks unavailable")
	}
	path := filepath.Join(root, "cli", "db", "db.sqlite")
	if _, _, err := zcodeTaskFilter(t.Context(), root, path, Cursor{}); err == nil {
		t.Fatal("linked task index directory accepted")
	}
}
