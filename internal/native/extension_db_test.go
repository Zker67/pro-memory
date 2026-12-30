package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dbFixture(t *testing.T, name, source string) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(source); err != nil {
		t.Fatal(err)
	}
	return db, path
}

func readDBFixture(t *testing.T, host, path string, c Cursor) ([]Record, Cursor) {
	t.Helper()
	var got []Record
	next, err := parseDBSource(context.Background(), host, path, filepath.Dir(path), c, 0, func(r Record) error {
		got = append(got, r)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got, next
}

func TestNativeHermesVisibleTurns(t *testing.T) {
	db, path := dbFixture(t, "state.db", `PRAGMA journal_mode=WAL;
    CREATE TABLE sessions(id TEXT PRIMARY KEY,cwd TEXT,hidden INT,model_config TEXT);
    CREATE TABLE messages(id INTEGER PRIMARY KEY,session_id TEXT,role TEXT,content TEXT,timestamp REAL,active INT DEFAULT 1,compacted INT DEFAULT 0,display_order INT,display_kind TEXT,display_metadata TEXT,_compressed_summary INT DEFAULT 0);
    INSERT INTO sessions VALUES ('main','/p',0,NULL),('hidden','/x',1,NULL),('delegated','/p',0,'{"_delegate_from":"test"}');
    INSERT INTO messages(id,session_id,role,content,timestamp,display_order) VALUES
        (1,'main','user','{"text":"literal JSON"}',12345.9,1),(2,'main','assistant','old',12400,2),
        (3,'main','assistant','answer',12500,2),(4,'main','tool','payload',12600,3),
        (5,'hidden','user','private',12700,1),(6,'delegated','assistant','child',12800,4),
        (7,'main','user','withdrawn',12900,4),(8,'main','assistant','secret',13000,5),
        (9,'main','assistant','thinking',13100,6),(10,'main','assistant','summary',13200,7),
        (11,'main','assistant','compacted',13300,8),(12,'main','assistant','hidden replacement',13400,8);
    UPDATE messages SET active=0,compacted=1 WHERE id IN (1,2,11);
    UPDATE messages SET active=0 WHERE id=7;
    UPDATE messages SET display_metadata='{"model_only":true}' WHERE id=8;
    UPDATE messages SET display_kind='hidden' WHERE id IN (9,12);
    UPDATE messages SET _compressed_summary=1 WHERE id=10;`)
	if _, err := db.Exec("INSERT INTO messages(id,session_id,role,content,timestamp) VALUES (13,'main','user',?,13500)", "\x00json:"+`[{"type":"text","text":"attachment note"},{"type":"tool_result","text":"no"},{"type":"input_image","data":"no"}]`); err != nil {
		t.Fatal(err)
	}
	got, _ := readDBFixture(t, "hermes", path, Cursor{})
	if len(got) != 4 || !got[0].Subagent || got[1].Text != `{"text":"literal JSON"}` || got[1].Timestamp != 12345 || got[2].Text != "answer" || got[3].Text != "attachment note" {
		t.Fatalf("visible turns: %+v", got)
	}
	if _, err := db.Exec("UPDATE sessions SET hidden=1 WHERE id='main'"); err != nil {
		t.Fatal(err)
	}
	got, _ = readDBFixture(t, "hermes", path, Cursor{})
	if len(got) != 1 || got[0].Session != "delegated" {
		t.Fatalf("hidden: %+v", got)
	}
}

const openCodeFixture = `
CREATE TABLE session(id TEXT PRIMARY KEY, directory TEXT, parent_id TEXT, time_deleted INT);
CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT, data TEXT, time_created INTEGER, sequence INTEGER);
CREATE TABLE part(id TEXT PRIMARY KEY, session_id TEXT, message_id TEXT, data TEXT, sequence INTEGER);
INSERT INTO session VALUES ('a','/x',NULL,NULL),('b','/y','a',0),('c','/deleted',NULL,12);
INSERT INTO message VALUES('a1','a','{"role":"user"}',100,1),('b1','b','{"role":"user"}',120,1),('b2','b','{"role":"assistant","parentID":"b1"}',121,2),('c1','c','{"role":"assistant"}',122,1);
INSERT INTO part VALUES
('01','a','a1','{"type":"text","text":"old"}',0),
('02','b','b1','{"type":"text","text":"line 2"}',2),
('03','b','b1','{"type":"text","text":"line 1"}',1),
('04','b','b2','{"type":"text","text":"result"}',1),
('05','b','b2','{"type":"reasoning","text":"secret"}',2),
('06','b','b2','{"type":"text","text":"synthetic","synthetic":true}',3),
('07','b','b2','{"type":"tool","text":"private"}',4),
('08','c','c1','{"type":"text","text":"deleted"}',0);
`

func TestNativeOpenCodeHybrid(t *testing.T) {
	db, path := dbFixture(t, "opencode-next.db", openCodeFixture+`
    CREATE TABLE session_message(session_id TEXT, seq INTEGER, type TEXT, data TEXT);
    INSERT INTO session_message VALUES
        ('a',1,'user','{"text":"hello","content":[{"type":"text","text":"hello"}],"time":{"created":1710000000123}}'),
        ('a',2,'synthetic','{"text":"context"}'),
        ('a',3,'assistant','{"content":[{"type":"reasoning","text":"private"},{"type":"text","text":"reply"}]}'),
        ('b',1,'shell','{"text":"unrelated"}');`)
	got, c := readDBFixture(t, "opencode", path, Cursor{})
	if len(got) != 4 || got[0].Timestamp != 1710000000 || got[0].Text != "hello" || got[1].Text != "reply" || got[2].Text != "line 1\nline 2" || !got[2].Subagent || got[3].Text != "result" || got[3].Parent != "b1" {
		t.Fatalf("%+v", got)
	}
	if strings.Contains(c.State, "reply") {
		t.Fatal("private data in checkpoint")
	}
	if repeated, _ := readDBFixture(t, "opencode", path, c); len(repeated) > 0 {
		t.Fatal("unchanged block was replayed")
	}
	if _, err := db.Exec(`UPDATE part SET data='{"type":"text","text":"edited"}' WHERE id='04'`); err != nil {
		t.Fatal(err)
	}
	edited, _ := readDBFixture(t, "opencode", path, c)
	if len(edited) != 4 || edited[3].ID != got[3].ID || edited[3].Text != "edited" {
		t.Fatal("missing or duplicated turn after edit")
	}
}

func TestNativeZCodeAndKilo(t *testing.T) {
	_, path := dbFixture(t, "kilo.db", openCodeFixture)
	if got, _ := readDBFixture(t, "kilo", path, Cursor{}); len(got) != 3 {
		t.Fatalf("kilo: %+v", got)
	}
	_, path = dbFixture(t, "db.sqlite", openCodeFixture+`
    INSERT INTO message VALUES ('a2','a','{"role":"user","semantics":{"kind":"fork_notice"}}',200,2),
        ('a3','a','{"role":"user","semantics":{"origin":"system"}}',201,3),
        ('a4','a','{"role":"user","semantics":{"origin":"real_user"}}',202,4);
    INSERT INTO part VALUES
        ('10','a','a3','{"type":"text","text":"hidden"}',0),
        ('11','a','a4','{"type":"text","text":"new"}',0);`)
	if got, _ := readDBFixture(t, "zcode", path, Cursor{}); len(got) != 3 || got[0].Text != "new" {
		t.Fatalf("fork: %+v", got)
	}
	_, path = dbFixture(t, "db.sqlite", `
    CREATE TABLE conversations(uuid TEXT,workspace_cwd TEXT);
    CREATE TABLE chat_messages(uuid TEXT,conversation_id TEXT,sender TEXT,parts TEXT,createdAt INTEGER);
    INSERT INTO conversations VALUES('x','/example');
    INSERT INTO chat_messages VALUES('1','x','human','{"content":"ask"}',121),
    ('2','x','model','[{"type":"text","text":"ok"},{"type":"thinking","text":"secret"}]',122);`)
	if got, _ := readDBFixture(t, "zcode", path, Cursor{}); len(got) != 2 || got[0].Text != "ask" || got[1].Text != "ok" || got[1].CWD != "/example" || got[1].Timestamp != 122 {
		t.Fatalf("classic: %+v", got)
	}
}

func TestNativeDBReadBoundary(t *testing.T) {
	db, path := dbFixture(t, "state.db", `PRAGMA journal_mode=WAL;CREATE TABLE sessions(id TEXT);CREATE TABLE messages(id INTEGER,role TEXT,session_id TEXT,content TEXT,timestamp REAL);`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := withNativeDB(ctx, path, func(tx *sql.Tx) error { _, err := tx.Exec("INSERT INTO sessions(id) VALUES('forbidden')"); return err }); err == nil {
		t.Fatal("writable database")
	}
	if err := withNativeDB(ctx, path, func(tx *sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + ext); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected sidecar")
		}
	}
	if err := os.WriteFile(path+"-wal", []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := withNativeDB(ctx, path, func(tx *sql.Tx) error { return nil }); err == nil {
		t.Fatal("partial WAL allowed")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := withNativeDB(canceled, path, func(tx *sql.Tx) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if matchDBSource("hermes", "backup.db") || matchDBSource("kilo", "state.db") || matchDBSource("opencode", "opencode.db-wal") {
		t.Fatal("overbroad matcher")
	}
}

// Explicit opt-in. No conversation text, paths, IDs or database errors are printed.
func TestRealDBSources(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_DB") != "1" {
		t.Skip("real database checks require explicit opt-in")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("no home")
	}
	paths := []struct{ host, path string }{
		{"opencode", filepath.Join(home, ".local/share/opencode/opencode.db")},
		{"opencode", filepath.Join(home, ".local/share/opencode/opencode-next.db")},
		{"kilo", filepath.Join(home, ".local/share/kilo/kilo.db")},
		{"zcode", filepath.Join(home, ".zcode/cli/db/db.sqlite")},
		{"hermes", filepath.Join(home, ".hermes/state.db")},
	}
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		paths = append(paths, struct{ host, path string }{"hermes", filepath.Join(local, "hermes/state.db")})
	}
	for _, test := range paths {
		if _, err := os.Stat(test.path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		seen := map[string]bool{}
		sessions := map[string]bool{}
		users, answers, assigned, duplicates := 0, 0, 0, 0
		start := time.Now()
		cursor, err := parseDBSource(context.Background(), test.host, test.path, filepath.Dir(test.path), Cursor{}, 0, func(r Record) error {
			digest := key(r.Session, r.ID, r.Role)
			if seen[digest] {
				duplicates++
			}
			seen[digest] = true
			sessions[key(r.Session)] = true
			if r.Role == "user" {
				users++
			} else {
				answers++
			}
			if filepath.IsAbs(r.CWD) {
				assigned++
			}
			return nil
		})
		if err != nil {
			t.Errorf("%s read failed (%T)", test.host, err)
			continue
		}
		elapsed := time.Since(start)
		repeated := 0
		_, err = parseDBSource(context.Background(), test.host, test.path, filepath.Dir(test.path), cursor, 0, func(r Record) error { repeated++; return nil })
		t.Logf("%s sessions=%d users=%d answers=%d absolute_cwd=%d duplicate_IDs=%d first=%v replay_emitted=%d", test.host, len(sessions), users, answers, assigned, duplicates, elapsed, repeated)
		if err != nil || duplicates > 0 {
			t.Errorf("%s repeat or identity check failed", test.host)
		}
	}
}
