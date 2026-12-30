package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func vendorToolFile(t *testing.T, root, rel, q string) ToolInput {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(q); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return ToolInput{Root: root, RelativePath: rel, Database: info}
}

func checkVendorTools(t *testing.T, host, id string, in ToolInput, want int, group string) {
	t.Helper()
	ref := dbSessionID(filepath.Dir(in.RelativePath), id)
	run := func(ref, project string) (ToolSummary, error) {
		return SummarizeTools(t.Context(), host, ref, project, []ToolInput{in})
	}
	got, err := run(ref, "/p")
	if want < 0 {
		if err == nil {
			t.Fatalf("accepted hidden scope %s %s", host, id)
		}
		return
	}
	if err != nil || got.Partial || got.Calls != want || want > 0 && (len(got.Groups) != 1 || got.Groups[0].Label != group || host == "devin" && got.Unknown != want || host != "devin" && got.Groups[0].Succeeded != want) {
		t.Fatalf("%s %s %#v %v", host, id, got, err)
	}
	if _, err = run(ref, "/other"); err == nil {
		t.Fatal("project mismatch allowed")
	}
	if ref != id {
		if _, err = run(id, "/p"); err == nil {
			t.Fatal("profile mismatch allowed")
		}
	}
}

func TestVendorToolDevin(t *testing.T) {
	in := vendorToolFile(t, t.TempDir(), filepath.Join("cli", "sessions.db"), `
	CREATE TABLE sessions(id TEXT,working_directory TEXT,hidden INTEGER,main_chain_id INTEGER);
	CREATE TABLE message_nodes(session_id TEXT,node_id INTEGER,parent_node_id INTEGER,chat_message TEXT);
	INSERT INTO sessions VALUES ('s','/p',0,3),('hidden','/p',1,1),('bad','/p',0,1);
	INSERT INTO message_nodes VALUES
	('s',1,NULL,'{"role":"assistant","tool_calls":[{"id":"ok","name":"read","arguments":{"token":"sensitive"}}]}'),
	('s',2,1,'{"role":"assistant","tool_calls":[{"id":"old","name":"edit"}]}'),
	('s',3,1,'{"role":"tool","content":"success"}'),
	('hidden',1,NULL,'{"role":"assistant","tool_calls":[{"id":"no","name":"edit"}]}'),
	('bad',1,1,'{"role":"assistant","tool_calls":[{"id":"no","name":"edit"}]}');`)
	checkVendorTools(t, "devin", "s", in, 1, "读取文件")
	checkVendorTools(t, "devin", "hidden", in, -1, "")
	checkVendorTools(t, "devin", "bad", in, -1, "")
}

const vendorPartsSQL = `CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT,parent_id TEXT,task_type TEXT,title TEXT,time_created INTEGER);
	CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,agent_id TEXT,time_created INTEGER,data TEXT);
	CREATE TABLE part(id TEXT PRIMARY KEY,message_id TEXT,session_id TEXT,data TEXT);
	INSERT INTO session VALUES('s','/p',NULL,'interactive','Session',100);
	INSERT INTO message VALUES ('a','s','main',101,'{"role":"assistant"}'),('b','s','main',103,'{"role":"assistant"}'),('c','s','main',104,'{"role":"assistant","hidden":true}');
	INSERT INTO part SELECT id,id,session_id,json_object('type','tool','tool','bash','callID',id,'state',json_object('status','completed')) FROM message;
	INSERT INTO part VALUES('cross','b','other','{"type":"tool","tool":"read","callID":"cross"}');`

func TestVendorToolMiMo(t *testing.T) {
	in := vendorToolFile(t, t.TempDir(), "mimocode.db", vendorPartsSQL+`
	CREATE TABLE external_import(session_id TEXT,message_ids TEXT);
	CREATE TABLE actor_registry(session_id TEXT,actor_id TEXT,agent TEXT);
	INSERT INTO actor_registry VALUES('s','bg','dream');
	INSERT INTO external_import VALUES('s','["a"]');
	INSERT INTO message VALUES('d','s','worker',105,'{"role":"assistant"}'),('e','s','bg',107,'{"role":"assistant"}');
	INSERT INTO part VALUES('d','d','s','{"type":"tool","tool":"edit","callID":"d","state":{"status":"completed"}}'),
	('e','e','s','{"type":"tool","tool":"read","callID":"e","state":{"status":"completed"}}');`)
	checkVendorTools(t, "mimo", "s", in, 1, commandGroup)
	checkVendorTools(t, "mimo", "s/worker", in, 1, "编辑文件")
	checkVendorTools(t, "mimo", "s/bg", in, -1, "")
	checkVendorTools(t, "mimo", "s/missing", in, -1, "")
}

func TestVendorToolZCode(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".zcode")
	in := vendorToolFile(t, root, filepath.Join("cli", "db", "db.sqlite"), vendorPartsSQL+`
	INSERT INTO session VALUES ('hidden','/p',NULL,'interactive','',100),('child','/p','hidden','workflow_child','',100),('import','/p',NULL,'interactive','',100);
	INSERT INTO message VALUES ('notice','s','main',102,'{"role":"user","semantics":{"kind":"fork_notice"}}');`)
	vendorToolFile(t, root, filepath.Join("v2", "tasks-index.sqlite"), `CREATE TABLE tasks(task_id TEXT,deleted INTEGER,migration_source TEXT);
	INSERT INTO tasks VALUES('hidden',1,NULL),('import',0,'x');`)
	in.Stamp = "snapshot|" + zcodeTaskStamp(root, filepath.Join(root, in.RelativePath))
	checkVendorTools(t, "zcode", "s", in, 1, commandGroup)
	for _, id := range []string{"child", "hidden", "import"} {
		checkVendorTools(t, "zcode", id, in, -1, "")
	}
	in.Stamp = "stale|missing"
	checkVendorTools(t, "zcode", "s", in, -1, "")
}
