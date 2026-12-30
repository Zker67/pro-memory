package native_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

func TestExportLinkedOpenCode(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"opencode": f.root}
	f.save(t)
	path := func(rel string) string { return filepath.Join(f.root, "storage", rel) }
	writeScanFile(t, path("session/p/s.json"), fmt.Sprintf("{\"id\":\"s\",\"directory\":%q}", f.cwd))
	writeScanFile(t, path("message/s/u.json"), fmt.Sprintf("{\"id\":\"u\",\"sessionID\":\"s\",\"role\":\"user\",\"time\":{\"created\":%d}}", f.ts))
	writeScanFile(t, path("part/u/p1.json"), "{\"type\":\"text\",\"text\":\"first\"}")
	writeScanFile(t, path("part/u/p2.json"), "{\"type\":\"reasoning\",\"text\":\"hidden\"}")
	if r := f.scan(t); r.Added != 1 {
		t.Fatalf("initial scan = %+v", r)
	}
	if r := f.scan(t); r.Skipped != 1 || r.Changed != 0 {
		t.Fatalf("unmodified = %+v", r)
	}
	writeScanFile(t, path("part/u/p1.json"), "{\"type\":\"text\",\"text\":\"rewritten\"}")
	if r := f.scan(t, path("part/u/p1.json")); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("part-only change = %+v", r)
	}
	writeScanFile(t, path("message/s/a.json"), fmt.Sprintf("{\"id\":\"a\",\"role\":\"assistant\",\"time\":{\"created\":%d}}", f.ts+1))
	writeScanFile(t, path("part/a/p3.json"), "{\"type\":\"text\",\"text\":\"answer\"}")
	if r := f.scan(t); r.Added != 1 {
		t.Fatalf("repair scan = %+v", r)
	}
	got, err := f.st.NativeBatch(f.cfg.Collector.Roots, 100, 0)
	if err != nil || len(got) != 2 || got[0].Body != "rewritten" || got[0].Session != "s" || got[0].Role != "user" || got[1].Body != "answer" {
		t.Fatalf("queue = %+v, %v", got, err)
	}

	// OpenCode can leave storage/ in place after migrating to SQLite.
	// A grant covering both must keep the existing message identities.
	db, err := sql.Open("sqlite", filepath.Join(f.root, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT);
CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,data TEXT);
CREATE TABLE part(id TEXT PRIMARY KEY,message_id TEXT,data TEXT);
INSERT INTO session VALUES ('s','');
INSERT INTO message VALUES ('u','s','{"role":"user"}'), ('new','s','{"role":"assistant"}');
INSERT INTO part VALUES ('p','u','{"type":"text","text":"rewritten"}'),('q','new','{"type":"text","text":"SQLite only"}');`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Added != 1 || r.Changed != 1 || r.Skipped != 1 {
		t.Fatalf("SQLite mirror should add only the new turn: %+v", r)
	}
}
