package native_test

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestCodexUserUpgradePreservesClaims(t *testing.T) {
	f := newScanFixture(t)
	text := f.head("legacy") + turn("q", "user", "问题一", f.ts) + turn("a", "assistant", "答复", f.ts+1)
	mixed := "<context>自动</context>\n问题二"
	writeScanFile(t, f.path, text+turn("b", "user", mixed, f.ts+2))
	f.scan(t)
	batch := f.check(t, "问题一", "答复", "问题二")
	if err := f.st.StageNativeJobs(nil, batch[:2]); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(f.home, "native.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`DELETE FROM watermarks WHERE source LIKE 'native_user_v2_%';
 UPDATE native_messages SET body='<context>自动</context>问题二' WHERE body='问题二';
 INSERT INTO native_messages(uid,host,root,session,cwd,role,body,ts,status)
 SELECT 'legacy-plugin',host,root,session,cwd,role,'<recommended_plugins>自动</recommended_plugins>',ts,'pending' FROM native_messages WHERE body='问题一';
 INSERT INTO native_origins(file_key,message_row) SELECT o.file_key,m.id FROM native_origins o CROSS JOIN native_messages m WHERE m.uid='legacy-plugin' LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Changed != 1 || r.Added != 0 {
		t.Fatalf("migration %+v", r)
	}
	f.check(t, "问题二")
	if r := f.scan(t); r.Changed != 0 || r.Added != 0 {
		t.Fatalf("repeated migration %+v", r)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM native_messages WHERE status='queued'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("claims %d %v", n, err)
	}
	if row := historyFixtureThread(t, f, "legacy"); row.Count != 3 {
		t.Fatalf("unexpected history: %+v", row)
	}
}

func TestCodexDesktopRequestRecovery(t *testing.T) {
	f := newScanFixture(t)
	const raw = "# Files pasted by the user:\n\n## Files\nlog\n\n## My request:\n保留尾部提问"
	writeScanFile(t, f.path, f.head("desktop")+turn("q", "user", raw, f.ts))
	f.scan(t)
	batch := f.check(t, "保留尾部提问")
	if err := f.st.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(f.home, "native.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE native_messages SET body=?", raw); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE watermarks SET cursor='ready' WHERE source LIKE 'native_user_v2_%';
 UPDATE native_origins SET hidden=1`); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Added != 0 || r.Changed != 1 {
		t.Fatal(r)
	}
	f.check(t)
	if got := historyFixtureThread(t, f, "desktop"); got.Title != "保留尾部提问" || got.Count != 1 {
		t.Fatalf("lost the user's request %+v", got)
	}
	if r := f.scan(t); r.Added != 0 || r.Changed != 0 {
		t.Fatal(r)
	}
}
