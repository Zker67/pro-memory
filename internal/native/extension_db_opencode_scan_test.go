package native_test

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

func TestOpenCodeSplitPartsWALAndReplay(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"opencode": f.root}
	f.save(t)
	path := filepath.Join(f.root, "opencode.db")
	db := historyFixtureDB(t, path)
	db.SetMaxOpenConns(1)
	historyFixtureExec(t, db, `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE session_v2(id TEXT PRIMARY KEY,directory TEXT);
		CREATE TABLE session_message(id TEXT PRIMARY KEY,session_id TEXT,seq INTEGER,type TEXT,data TEXT,time_created INTEGER);
		CREATE TABLE session_part(session_id TEXT,message_id TEXT,ordinal INTEGER,type TEXT,data TEXT);`)
	historyFixtureExec(t, db, `INSERT INTO session_v2 VALUES ('s',?)`, f.cwd)
	historyFixtureExec(t, db, `INSERT INTO session_message VALUES
		('q','s',1,'user','{"text":"question"}',?),
		('a','s',2,'assistant','{"content":[]}',?)`, f.ts, f.ts+1)
	if got := f.scan(t); got.Added != 1 {
		t.Fatalf("empty answer counted: %+v", got)
	}
	historyFixtureExec(t, db, `INSERT INTO session_part VALUES ('s','a',1,'text','{"text":"first"}')`)
	if got := f.scan(t, path+"-wal", path); got.Added != 1 {
		t.Fatalf("part-only insert missed: %+v", got)
	}
	before, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(before) != 2 || before[1].Body != "first" {
		t.Fatalf("new reply: %+v %v", before, err)
	}
	historyFixtureExec(t, db, `UPDATE session_part SET data='{"text":'`)
	if got, err := native.Scan(t.Context(), f.st, f.cfg, []string{path + "-wal"}); err != nil || got.Errors != 1 || got.Added != 0 {
		t.Fatalf("broken answer accepted: %+v %v", got, err)
	}
	unchanged, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(unchanged) != 2 || unchanged[1].Body != "first" || unchanged[1].Revision != before[1].Revision {
		t.Fatalf("parse error replaced last complete answer: %+v %v", unchanged, err)
	}
	historyFixtureExec(t, db, `UPDATE session_part SET data='{"text":"final"}'`)
	if got := f.scan(t); got.Errors != 0 || got.Added != 0 {
		t.Fatalf("repair duplicated the reply: %+v", got)
	}
	after, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(after) != 2 || before[1].ID == 0 || after[1].ID != before[1].ID || after[1].Body != "final" {
		t.Fatalf("reply identity or correction lost: %+v %v", after, err)
	}
	if got := f.scan(t, path+"-wal"); got.Added != 0 {
		t.Fatalf("replayed WAL duplicated the reply: %+v", got)
	}
}

func TestOpenCodeNewSplitTableKeepsInlineClaim(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"opencode": f.root}
	f.save(t)
	path := filepath.Join(f.root, "opencode-next.db")
	db := historyFixtureDB(t, path)
	db.SetMaxOpenConns(1)
	historyFixtureExec(t, db, `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT);
		CREATE TABLE session_message(id TEXT PRIMARY KEY,session_id TEXT,seq INTEGER,type TEXT,data TEXT,time_created INTEGER);`)
	historyFixtureExec(t, db, `INSERT INTO session VALUES ('s',?)`, f.cwd)
	historyFixtureExec(t, db, `INSERT INTO session_message VALUES
		('q','s',1,'user','{"text":"question"}',?),
		('a','s',2,'assistant','{"content":[{"type":"text","text":"answer"}]}',?)`, f.ts, f.ts+1)
	if got := f.scan(t); got.Added != 2 {
		t.Fatal(got)
	}
	before, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(before) != 2 || before[1].Body != "answer" {
		t.Fatalf("original inline reply: %+v %v", before, err)
	}
	if err := f.st.StageNativeJobs(nil, before); err != nil {
		t.Fatal(err)
	}
	local := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	var uid string
	if err := local.QueryRow(`SELECT uid FROM native_messages WHERE id=?`, before[1].ID).Scan(&uid); err != nil || uid == "" {
		t.Fatalf("missing inline identity: %v", err)
	}
	historyFixtureExec(t, db, `BEGIN;
		CREATE TABLE session_part(session_id TEXT,message_id TEXT,ordinal INTEGER,type TEXT,data TEXT);
		INSERT INTO session_part VALUES ('s','a',1,'text','{"text":"answer"}');
		UPDATE session_message SET data='{"content":[]}' WHERE id='a'; COMMIT`)
	if got := f.scan(t, path+"-wal"); got.Added != 0 || got.Changed != 1 {
		t.Fatalf("moving inline reply to new table replayed it: %+v", got)
	}
	historyFixtureExec(t, db, `INSERT INTO session_part VALUES ('s','a',2,'text','{"text":"detail"}')`)
	if got := f.scan(t, path+"-wal"); got.Added != 0 {
		t.Fatalf("updated answer was treated as a new message: %+v", got)
	}
	var body, status string
	if err := local.QueryRow(`SELECT body,status FROM native_messages WHERE id=? AND uid=?`, before[1].ID, uid).Scan(&body, &status); err != nil || body != "answer\ndetail" || status != "queued" {
		t.Fatalf("lost identity or claim: %q %q %v", body, status, err)
	}
	if pending, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0); err != nil || len(pending) != 0 {
		t.Fatalf("queued duplicate turns: %+v %v", pending, err)
	}
	if got := f.scan(t); got.Added != 0 || got.Changed != 0 {
		t.Fatalf("idle sweep replayed turns: %+v", got)
	}
}

func TestOpenCodeCachedVisibilityUpgradeAndRestore(t *testing.T) {
	for _, host := range []string{"opencode", "kilo"} {
		t.Run(host, func(t *testing.T) {
			f := newScanFixture(t)
			f.cfg.Collector.Roots = map[string]string{host: f.root}
			f.save(t)
			path := filepath.Join(f.root, host+".db")
			db := historyFixtureDB(t, path)
			db.SetMaxOpenConns(1)
			historyFixtureExec(t, db, `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
				CREATE TABLE session_v2(id TEXT PRIMARY KEY,directory TEXT,hidden INTEGER,is_incognito INTEGER);
				CREATE TABLE session_message(id TEXT PRIMARY KEY,session_id TEXT,seq INTEGER,type TEXT,data TEXT,time_created INTEGER);
				CREATE TABLE session_part(session_id TEXT,message_id TEXT,ordinal INTEGER,type TEXT,data TEXT);`)
			historyFixtureExec(t, db, `INSERT INTO session_v2 VALUES ('a',?,0,0),('b',?,0,0)`, f.cwd, f.cwd)
			// One full, unchanged block before the affected session.
			historyFixtureExec(t, db, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<128)
				INSERT INTO session_message SELECT 'u'||n,'a',n,'user',json_object('text','question '||n),? FROM seq`, f.ts)
			historyFixtureExec(t, db, `INSERT INTO session_message VALUES ('q','b',1,'user','{"text":"followup"}',?),('r','b',2,'assistant','{"content":[]}',?)`, f.ts+1, f.ts+2)
			historyFixtureExec(t, db, `INSERT INTO session_part VALUES ('b','r',1,'text','{"text":"answer"}')`)
			if r := f.scan(t); r.Added != 130 {
				t.Fatal(r)
			}
			local := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
			batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 200, 0)
			if err != nil || len(batch) != 130 || batch[129].Body != "answer" {
				t.Fatalf("original turns: %d %v", len(batch), err)
			}
			if err := f.st.StageNativeJobs(nil, batch[129:]); err != nil {
				t.Fatal(err)
			}
			check := func(wantVisible, wantPending int, paths ...string) {
				t.Helper()
				if r := f.scan(t, paths...); r.Added != 0 {
					t.Fatalf("duplicated existing rows: %+v", r)
				}
				var visible, claimed int
				if err := local.QueryRow(`SELECT count(*) FILTER(WHERE o.hidden=0),count(*) FILTER(WHERE m.id=? AND m.status='queued')
					FROM native_origins o JOIN native_messages m ON m.id=o.message_row`, batch[129].ID).Scan(&visible, &claimed); err != nil || visible != wantVisible || claimed != 1 {
					t.Fatalf("visible=%d want=%d claims=%d err=%v", visible, wantVisible, claimed, err)
				}
				if rows, err := f.st.NativeBatch(f.cfg.Collector.Roots, 200, 0); err != nil || len(rows) != wantPending {
					t.Fatalf("pending=%d want=%d err=%v", len(rows), wantPending, err)
				}
			}
			historyFixtureExec(t, local, `UPDATE native_files SET stamp=replace(stamp,'|part-v3','|part-v2')`)
			historyFixtureExec(t, db, `UPDATE session_message SET data='{"model_only":true}' WHERE id='r'`)
			check(129, 129)
			historyFixtureExec(t, db, `UPDATE session_message SET data='{}' WHERE id='r'`)
			check(130, 129, path+"-wal")
			historyFixtureExec(t, db, `UPDATE session_message SET data='{"hidden":true}' WHERE id='q'`)
			check(129, 128, path+"-wal")
			historyFixtureExec(t, db, `UPDATE session_message SET data='{"text":"followup"}' WHERE id='q'`)
			check(130, 129)
			historyFixtureExec(t, db, `UPDATE session_v2 SET hidden=1 WHERE id='b'`)
			check(128, 128, path+"-wal")
			historyFixtureExec(t, db, `UPDATE session_v2 SET is_incognito=1`)
			check(0, 0)
			historyFixtureExec(t, db, `UPDATE session_v2 SET hidden=0,is_incognito=0`)
			check(130, 129, path+"-wal")
			check(130, 129, path+"-wal")
		})
	}
}
