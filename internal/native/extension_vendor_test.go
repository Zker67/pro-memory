package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func vendorFixture(t *testing.T, host, setup string) []Record {
	t.Helper()
	name, root := "mimocode.db", t.TempDir()
	if host == "devin" {
		name = "sessions.db"
		root = filepath.Join(root, "cli")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, name)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(setup); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var turns []Record
	collect := func(r Record) error { turns = append(turns, r); return nil }
	mark, err := parseVendorSource(t.Context(), host, path, root, Cursor{}, 0, collect)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mark.State, "visible") {
		t.Fatal("checkpoint contains user text")
	}
	count := len(turns)
	if _, err := parseVendorSource(t.Context(), host, path, root, mark, 0, collect); err != nil {
		t.Fatal(err)
	}
	if count != len(turns) {
		t.Fatal("replayed snapshot delivered twice")
	}
	if _, err := parseVendorSource(t.Context(), host, path, t.TempDir(), Cursor{}, 0, collect); err == nil {
		t.Fatal("ungranted path accepted")
	}
	return turns
}

func TestMiMoVisibleSource(t *testing.T) {
	turns := vendorFixture(t, "mimo", `
    CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT,title TEXT,time_created INTEGER);
    CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,agent_id TEXT,time_created INTEGER,data TEXT);
    CREATE TABLE part(id TEXT PRIMARY KEY,message_id TEXT,data TEXT);
    CREATE TABLE actor_registry(session_id TEXT,actor_id TEXT,agent TEXT);
    CREATE TABLE external_import(session_id TEXT,message_ids TEXT);
    INSERT INTO session VALUES ('s','/project','test',1800000000000),('auto','/project','Auto Dream',0);
    INSERT INTO external_import VALUES ('s','["i"]');
    INSERT INTO actor_registry VALUES ('s','bg','checkpoint-writer');
    INSERT INTO message VALUES
    ('a','s',NULL,1799999999998,'{"role":"user"}'),
    ('b','s','main',1800000000010,'{"role":"assistant","parentID":"a","time":{"completed":1800000000030}}'),
    ('c','s','main',1800000000011,'{"role":"assistant","summary":true}'),
    ('d','s','main',1800000000012,'{"role":"user","provenance":{"origin":"hook"}}'),
    ('e','s','bg',1800000000013,'{"role":"user"}'),
    ('f','s','main',1799999990000,'{"role":"user"}'),
    ('g','s','worker',1800000000014,'{"role":"assistant"}'),
    ('h','auto','main',1800000000015,'{"role":"user"}'),
    ('i','s','main',1800000000016,'{"role":"user"}'),
    ('j','s','main',1800000000017,'{"role":"assistant","time":{"created":1800000000017}}');
    INSERT INTO part VALUES ('p1','a','{"type":"text","text":"visible question"}'),
    ('p2','b','{"type":"reasoning","text":"secret"}'),
    ('p3','b','{"type":"text","text":"visible answer"}'),
    ('p4','b','{"type":"tool","text":"secret"}'),
    ('p5','b','{"type":"text","synthetic":true,"text":"secret"}'),
    ('p6','g','{"type":"text","text":"visible child"}');
    INSERT INTO part SELECT id,id,'{"type":"text","text":"hidden"}' FROM message WHERE id NOT IN ('a','b','g');
    `)
	if len(turns) != 3 || turns[0].Text != "visible question" || turns[1].Text != "visible answer" || turns[1].Parent != "a" || turns[1].Timestamp != 1800000000 || turns[2].Session != "s/worker" || !turns[2].Subagent {
		t.Fatalf("wrong MiMo turns: %+v", turns)
	}
}

func TestDevinActiveBranch(t *testing.T) {
	turns := vendorFixture(t, "devin", `
    CREATE TABLE sessions(id TEXT, working_directory TEXT, hidden INTEGER, main_chain_id INTEGER);
    CREATE TABLE message_nodes(row_id INTEGER PRIMARY KEY,session_id TEXT,node_id INTEGER,parent_node_id INTEGER,created_at INTEGER,chat_message TEXT);
    INSERT INTO sessions VALUES ('s','/project',0,7),('hidden','/project',1,1);
    INSERT INTO message_nodes VALUES
    (1,'s',1,NULL,1800000000,'{"role":"user","content":"visible question"}'),
    (2,'s',2,1,1800000001,'{"role":"assistant","content":"abandoned"}'),
    (3,'s',3,1,1800000002,'{"role":"user","content":"internal","metadata":{"is_user_input":false}}'),
    (4,'s',4,3,1800000003,'{"role":"user","content":"internal","metadata":{"telemetry":{"source":"cache_keepalive"}}}'),
    (5,'s',5,4,1800000004,'{"role":"assistant","content":"<summary>hidden</summary>"}'),
    (6,'s',6,5,1800000005,'{"role":"tool","content":"secret"}'),
    (7,'s',7,6,1800000006,'{"role":"assistant","content":"visible answer","thinking":{"thinking":"secret"}}'),
    (8,'hidden',1,NULL,1800000007,'{"role":"user","content":"hidden"}');
    `)
	if len(turns) != 2 || turns[0].Text != "visible question" || turns[1].Text != "visible answer" || turns[1].ID != "7" || turns[1].Parent != "6" {
		t.Fatalf("wrong Devin turns: %+v", turns)
	}
}

func TestDevinDamagedChain(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cli")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sessions.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE sessions(id TEXT,working_directory TEXT,main_chain_id INTEGER);
        CREATE TABLE message_nodes(row_id INTEGER PRIMARY KEY,session_id TEXT,node_id INTEGER,parent_node_id INTEGER,created_at INTEGER,chat_message TEXT);
        INSERT INTO sessions VALUES ('s','/project',1);
        INSERT INTO message_nodes VALUES (1,'s',1,1,1800000000,'{"role":"user","content":"cycle"}');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := parseVendorSource(t.Context(), "devin", path, root, Cursor{}, 0, func(Record) error { t.Fatal("invalid chain emitted"); return nil }); err != errExtraFormat {
		t.Fatalf("expected invalid format, got %v", err)
	}
}
