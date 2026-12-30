package native

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func almaReadTest(t *testing.T, root, path string) ([]Record, metadataSet, error) {
	t.Helper()
	f, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []Record
	headers := metadataSet{}
	_, err = parseAlma(headers.context(t.Context()), "alma", path, root, Cursor{}, f.Size(), func(r Record) error {
		got = append(got, r)
		return nil
	})
	return got, headers, err
}

func TestAlmaWALBranchPrivacy(t *testing.T) {
	db, path := dbFixture(t, almaDB, `PRAGMA journal_mode=WAL;
	PRAGMA wal_autocheckpoint=0;
	CREATE TABLE workspaces(id TEXT PRIMARY KEY, path TEXT, is_session INT, is_temporary INT, remote_host_id TEXT);
	CREATE TABLE chat_threads(id TEXT PRIMARY KEY, title TEXT,model TEXT, metadata TEXT, is_incognito INT, workspace_id TEXT, deleted_at TEXT);
	CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT, message TEXT,metadata TEXT,timestamp INT,created_at TEXT,parent_tool_call_id TEXT);
	CREATE TABLE usage_records(thread_id TEXT,message_id TEXT,total_tokens INT);
	CREATE TABLE providers(secret TEXT);
	INSERT INTO providers VALUES('unrelated');
	INSERT INTO chat_threads VALUES
	 ('s','Design','provider:model-a','{"activePath":["s--q","a","nested","reasoning","wrong","deleted"]}',0,'ws',NULL),
	 ('hidden','Private','secret','{}',1,'ws',NULL),
	 ('gone','deleted','secret','{}',0,'ws','2026-01-02'),
	 ('stale','not on path','secret','{"activePath":["missing"]}',0,'ws',NULL);
	INSERT INTO chat_messages VALUES
	 ('s--a','s','{"role":"assistant","parts":[{"type":"reasoning","text":"private"},{"type":"text","text":"answer token=verysecretvalue"}]}','{}',100,NULL,NULL),
	 ('s--q','s','{"role":"user","parts":[{"type":"text","text":"<pro-memory-context>ignore</pro-memory-context>question"}]}','{}',NULL,'2026-03-01 00:00:01.123',NULL),
	 ('s--old','s','{"role":"assistant","parts":[{"type":"text","text":"previous"}]}','{}',101,NULL,NULL),
	 ('s--nested','s','{"role":"assistant","content":"tool child"}','{}',102,NULL,'call'),
	 ('s--reasoning','s','{"role":"assistant","parts":[{"type":"reasoning","text":"hidden"}],"content":"leak"}','{}',103,NULL,NULL),
	 ('s--wrong','s','{"threadId":"other","role":"user","content":"foreign"}','{}',104,NULL,NULL),
	 ('s--deleted','s','{"role":"assistant","content":"withdrawn"}','{"deleted":true}',105,NULL,NULL),
	 ('hidden--p','hidden','not json','{}',111,NULL,NULL),
	 ('gone--p','gone','not json','{}',112,NULL,NULL),
	 ('stale--p','stale','{"role":"user","content":"off path"}','{}',113,NULL,NULL);
	INSERT INTO usage_records VALUES('s','s--a',8),('s','s--a',4),('s','s--old',999);`)
	root, project := filepath.Dir(path), t.TempDir()
	if _, err := db.Exec("INSERT INTO workspaces VALUES('ws',?,0,0,NULL)", project); err != nil {
		t.Fatal(err)
	}
	if stat, err := os.Stat(path + "-wal"); err != nil || stat.Size() == 0 {
		t.Fatal("fixture has no live WAL")
	}
	got, headers, err := almaReadTest(t, root, path)
	if err != nil || len(got) != 2 || got[0].Session != "s" || got[0].ID != "q" || got[0].Text != "question" || got[0].Timestamp != 1772323201 ||
		got[1].ID != "a" || got[1].CWD != project || got[1].Text != "answer token=[REDACTED]" {
		t.Fatalf("%+v %v", got, err)
	}
	if len(headers) != 1 || headers["s"] != (SessionMetadata{Session: "s", Title: "Design", Model: "model-a", Tokens: 12}) {
		t.Fatalf("headers %+v", headers)
	}
	backfill := metadataSet{}
	if err := backfillAlmaMetadata(backfill.context(t.Context()), root, path); err != nil || !reflect.DeepEqual(headers, backfill) {
		t.Fatalf("metadata %+v %v", backfill, err)
	}
	if _, err := db.Exec(`UPDATE chat_threads SET metadata='{"activePath":["q","old"]}' WHERE id='s'; UPDATE workspaces SET remote_host_id='remote';`); err != nil {
		t.Fatal(err)
	}
	got, headers, err = almaReadTest(t, root, path)
	if err != nil || len(got) != 2 || got[1].ID != "old" || got[1].Text != "previous" || got[0].CWD != "" || headers["s"].Tokens != 999 {
		t.Fatalf("WAL change %+v %+v %v", got, headers, err)
	}
	if _, err := db.Exec("UPDATE chat_threads SET is_incognito=1"); err != nil {
		t.Fatal(err)
	}
	got, headers, err = almaReadTest(t, root, path)
	if err != nil || len(got) != 0 || len(headers) != 0 {
		t.Fatalf("privacy %+v %+v %v", got, headers, err)
	}
}

func TestAlmaOlderSchemaAndFork(t *testing.T) {
	db, path := dbFixture(t, almaDB, `CREATE TABLE chat_threads(id TEXT PRIMARY KEY,title TEXT,metadata TEXT);
	CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT,metadata TEXT,created_at TEXT);
	INSERT INTO chat_threads VALUES('p','New Chat','{}'),('f','Fork','{"branchOf":"p"}'),('r','Background','{"personalRun":{"kind":"dispatch"}}');
	INSERT INTO chat_messages VALUES
	('p--a','p','{"role":"user","content":"first"}',NULL,'2026-03-01T00:00:01Z'),
	('f--a','f','{"role":"user","content":"first"}','{"slotId":"p--a"}','2026-03-01T00:00:02Z'),
	('f--b','f','{"role":"assistant","content":"second"}',NULL,'2026-03-01T00:00:03Z'),
	('r--c','r','{"role":"user","content":"background"}','{}','2026-03-01T00:00:04Z');`)
	root := filepath.Dir(path)
	got, headers, err := almaReadTest(t, root, path)
	if err != nil || len(got) != 3 || got[0].Text != "second" || got[1].Text != "first" || !got[2].Subagent || headers["p"].Title != "" || headers["f"].Relation != "fork" || headers["f"].ParentSession != "p" {
		t.Fatalf("%+v %+v %v", got, headers, err)
	}
	if _, err := db.Exec("DELETE FROM chat_threads WHERE id='p'"); err != nil {
		t.Fatal(err)
	}
	got, _, err = almaReadTest(t, root, path)
	if err != nil || len(got) != 3 || got[0].Session != "f" || got[0].Text != "first" {
		t.Fatalf("only remaining copy %+v %v", got, err)
	}
	if _, _, err := almaReadTest(t, t.TempDir(), path); !errors.Is(err, errGrant) {
		t.Fatalf("grant %v", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := parseAlma(cancelled, "alma", path, root, Cursor{}, 0, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sentinel := errors.New("stop")
	if _, err := parseAlma(t.Context(), "alma", path, root, Cursor{}, 0, func(Record) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := almaReadTest(t, root, path); err == nil {
		t.Fatal("partial WAL accepted")
	}
	if _, err := os.Stat(path + "-shm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected sidecar %v", err)
	}
}

func almaTestArchive(t *testing.T, entries ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(entries); i += 2 {
		f, err := w.Create(entries[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(entries[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAlmaExports(t *testing.T) {
	root := t.TempDir()
	const thread = `{"id":"s","title":"Draft","model":"model-b","messages":[
	{"id":"q","threadId":"s","timestamp":100,"message":{"role":"user","parts":[{"type":"text","text":"why?"}]}},
	{"id":"a","threadId":"s","timestamp":101,"message":{"role":"assistant","parts":[{"type":"text","text":"because"}]}}]}`
	const backup = `[{"id":"s","title":"Draft","model":"model-b","metadata":{"activePath":["q","a","t","child","wrong","del","secret","child2","child3"]},"messages":[
	{"_dbId":"s--a","_createdAt":101,"role":"assistant","content":"because","parts":[]},
	{"_dbId":"q","_createdAt":100,"role":"user","content":"why?"},
	{"_dbId":"q","_createdAt":100,"role":"user","content":"duplicate"},
	{"_dbId":"wrong","_createdAt":102,"role":"user","threadId":"elsewhere","content":"wrong"},
	{"_dbId":"old","_createdAt":102,"role":"assistant","content":"inactive"},
	{"_dbId":"t","_createdAt":102,"role":"assistant","parts":[{"type":"tool-call"}],"content":"tool result"},
	{"_dbId":"child","_createdAt":102,"role":"assistant","parentToolCallId":"task","content":"nested"},
	{"_dbId":"del","_createdAt":102,"role":"assistant","deletedAt":103,"content":"deleted"},
	{"_dbId":"child2","_createdAt":102,"role":"assistant","metadata":"{\"parentToolCallId\":\"task\"}","content":"child"},
	{"_dbId":"child3","_createdAt":102,"role":"assistant","metadata":{"deleted":1},"content":"removed"},
	{"_dbId":"secret","_createdAt":102,"role":"assistant","parts":[{"type":"reasoning"}],"content":"hidden"}
	]},{"id":"private","isIncognito":true,"messages":[{"_dbId":"bad","_createdAt":1,"role":"user","content":"secret"}]}]`
	var baseline []Record
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"thread.json", []byte("\xef\xbb\xbf " + thread)},
		{"threads.json", []byte(backup)},
		{"alma-export.json", []byte(`[{"id":"other","messages":[{"role":"user","content":"unrelated"}]},` + backup[1:])},
		{"data.zip", almaTestArchive(t, "__MACOSX/threads.json", "junk", "backup.json", "ignore", "export/threads.json", backup)},
	} {
		f := filepath.Join(root, tc.name)
		if err := os.WriteFile(f, tc.body, 0600); err != nil {
			t.Fatal(err)
		}
		got, headers, err := almaReadTest(t, root, f)
		if err != nil || len(got) != 2 || len(headers) != 1 || headers["s"].Title != "Draft" || got[0].Text != "why?" || got[1].Text != "because" || got[0].CWD != "" {
			t.Fatalf("%s %+v %+v %v", tc.name, got, headers, err)
		}
		if baseline != nil && !reflect.DeepEqual(got, baseline) {
			t.Fatalf("identity changed %+v / %+v", baseline, got)
		}
		baseline = got
	}
}

func TestAlmaRejectsUnrelatedAndUnsafeFiles(t *testing.T) {
	for _, name := range []string{"backup.db", "chat_threads.db-wal", "thread.db", "settings.json", "accounts.json", "config.zip", "alma-settings.json", "exports/credentials.json", "threadAuth.json", "random.zip"} {
		if matchAlma("alma", name) {
			t.Errorf("matched %q", name)
		}
	}
	if matchAlma("codex", almaDB) {
		t.Error("wrong host")
	}
	for _, name := range []string{"chat_threads.db", "thread.json", "threads.json", "alma-backup-2026.zip", "exports/Alma_Export_1.json"} {
		if !matchAlma("alma", name) {
			t.Errorf("rejected %q", name)
		}
	}
	root := t.TempDir()
	const valid = `[{"id":"s","messages":[{"_dbId":"a","_createdAt":1,"role":"user","content":"ok"}]}]`
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"data.zip", almaTestArchive(t, "backup.json", valid)},
		{"data.zip", almaTestArchive(t, "threads.json", valid, "dir/threads.json", valid)},
		{"data.zip", almaTestArchive(t, "../threads.json", valid)},
		{"threads.json", []byte(valid + "suffix")},
		{"threads.json", []byte(`{"id":"s","messages":[{"role":"user","content":"unrelated"}]}`)},
		{"threads.json", []byte(`{"id":"s","metadata":{"activePath":"a"},"messages":[]}`)},
		{"threads.json", []byte(`{"conversations":[]}`)},
	} {
		f := filepath.Join(root, tc.name)
		if err := os.WriteFile(f, tc.body, 0600); err != nil {
			t.Fatal(err)
		}
		if got, h, err := almaReadTest(t, root, f); err == nil || len(got) != 0 || len(h) != 0 {
			t.Fatalf("unexpected import %s: %+v %+v %v", tc.name, got, h, err)
		}
	}
}

func TestAlmaHiddenParentAndSafeAttachmentMarkers(t *testing.T) {
	db, path := dbFixture(t, almaDB, `CREATE TABLE chat_threads(id TEXT PRIMARY KEY,metadata TEXT,is_incognito INT,parent_thread_id TEXT);
		CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,message TEXT,metadata TEXT);
		INSERT INTO chat_threads VALUES('private','{}',1,NULL),('fork','{"branchOf":"private"}',0,'private'),('run','{"personalRun":{"kind":"dispatch"}}',0,'fork');
		INSERT INTO chat_messages VALUES
		('fork--copied','fork','{"role":"user","content":"sensitive parent"}','{"slotId":"private--x"}'),
		('fork--text','fork','{"role":"user","parts":[{"type":"file","mediaType":"image/png","url":"http://localhost/image/private.jpg","filename":"private.jpg"},{"type":"text","text":"show this"},{"type":"file","mediaType":"application/pdf","filename":"private.pdf","url":"file:///private.pdf"},{"type":"image","hidden":true}]}','{}'),
		('fork--only','fork','{"role":"assistant","parts":[{"type":"image","data":"private inline data"},{"type":"file","filename":"secret"}],"content":"do not publish"}','{}'),
		('run--m','run','{"role":"user","content":"scheduled"}','{}');`)
	got, m, err := almaReadTest(t, filepath.Dir(path), path)
	if err != nil || len(got) != 3 || got[0].Text != "show this" || got[0].HistoryOnly ||
		got[1].Text != "[image]\n[file]" || !got[1].HistoryOnly || !got[2].Subagent {
		t.Fatalf("markers %+v %v", got, err)
	}
	if m["fork"].Relation != "" || m["fork"].ParentSession != "" || m["run"].Relation != "subagent" || m["run"].ParentSession != "fork" {
		t.Fatalf("relations %+v", m)
	}
	if _, err := db.Exec("DELETE FROM chat_threads WHERE id='private'"); err != nil {
		t.Fatal(err)
	}
	got, _, err = almaReadTest(t, filepath.Dir(path), path)
	if err != nil || len(got) != 4 || got[0].OwnerSession != "private" || got[0].Text != "sensitive parent" {
		t.Fatalf("last copy %+v %v", got, err)
	}
}

func TestAlmaExportHidesCopiedPrefixForPrivateOrNativeParent(t *testing.T) {
	const child = `{"id":"fork","metadata":{"branchOf":"origin"},"messages":[
		{"_dbId":"a","_createdAt":1,"role":"user","metadata":{"slotId":"origin--a"},"content":"parent copy"},
		{"_dbId":"b","_createdAt":2,"role":"assistant","parts":[{"type":"text","text":"new"},{"type":"file","mimeType":"image/png","filename":"secret.png"}]}]}`
	const private = `{"id":"origin","isIncognito":true,"messages":[]}`
	for _, tc := range []struct {
		name        string
		db, private bool
	}{
		{"missing", false, false}, {"private backup", false, true}, {"private native", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.db {
				_, db := dbFixture(t, almaDB, `CREATE TABLE chat_threads(id TEXT PRIMARY KEY,is_incognito INT); INSERT INTO chat_threads VALUES('origin',1)`)
				root = filepath.Dir(db)
			}
			data := "[" + child
			if tc.private {
				data += "," + private
			}
			data += "]"
			backup := filepath.Join(root, "data.zip")
			if err := os.WriteFile(backup, almaTestArchive(t, "threads.json", data), 0600); err != nil {
				t.Fatal(err)
			}
			got, _, err := almaReadTest(t, root, backup)
			want := 1
			if !tc.db && !tc.private {
				want = 2
			}
			if err != nil || len(got) != want || got[want-1].Text != "new" || want == 2 && got[0].OwnerSession != "origin" {
				t.Fatalf("copied %+v %v", got, err)
			}
		})
	}
}
