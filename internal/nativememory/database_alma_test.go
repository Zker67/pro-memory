package nativememory

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func almaMemoryFixture(t *testing.T) (Grant, *sql.DB) {
	t.Helper()
	g := Grant{ID: "a", Agent: "alma", Path: filepath.Join(t.TempDir(), "chat_threads.db")}
	db, err := sql.Open("sqlite", g.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
 CREATE TABLE memories(id TEXT PRIMARY KEY,content TEXT NOT NULL,metadata TEXT NOT NULL,thread_id TEXT,message_id TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,user_id TEXT);
 CREATE TABLE chat_threads(id TEXT PRIMARY KEY,is_incognito INTEGER,metadata TEXT);
 CREATE TABLE chat_messages(id TEXT PRIMARY KEY,thread_id TEXT,metadata TEXT,parent_tool_call_id TEXT);
 CREATE TABLE memory_archive(original_id TEXT);
 CREATE TABLE thread_trash(thread_id TEXT);
 INSERT INTO chat_threads VALUES('a',0,'{}'),('b',1,'{}'),('c',0,'{"hidden":true}'),('d',0,'{}');
 INSERT INTO chat_messages VALUES('a--m','a','{}',NULL),('a--hidden','a','{"isDeleted":1}',NULL);
 INSERT INTO thread_trash VALUES('d');
 INSERT INTO memory_archive VALUES('arch');
 INSERT INTO memories VALUES
 ('normal','blue theme 编辑工作流','{}','a','m','1','2024-01-01T00:00:00Z',''),
 ('standalone','local preference','{"expiresAt":"2120-01-01T00:00:00Z"}',NULL,NULL,'1','2',NULL),
 ('metadata-bot','private','{"botId":"bot-1"}',NULL,NULL,'1','2',NULL),
 ('bot','private','{}',NULL,NULL,'1','2','bot'),
 ('hidden','private','{"flags":{"is_private":true}}',NULL,NULL,'1','2',NULL),
 ('stale','private','{"expiresAt":"2000-01-01T00:00:00Z"}',NULL,NULL,'1','2',NULL),
 ('unknown','private','bad',NULL,NULL,'1','2',NULL),
 ('parent','private','{}','c',NULL,'1','2',NULL),
 ('incognito','private','{}','b',NULL,'1','2',NULL),
 ('lost','private','{}',NULL,'m','1','2',NULL),
 ('trash','private','{}','d',NULL,'1','2',NULL),
 ('msg','private','{}','a','hidden','1','2',NULL),
 ('arch','private','{}',NULL,NULL,'1','2',NULL);`); err != nil {
		t.Fatal(err)
	}
	return g, db
}

func TestAlmaMemorySQLite(t *testing.T) {
	g, db := almaMemoryFixture(t)
	if _, err := Validate(g); err != nil {
		t.Fatal(err)
	}
	bad := g
	bad.ProjectKey = "project"
	if _, err := Validate(bad); err == nil {
		t.Fatal("project gained global database")
	}
	bad = g
	bad.Writable = true
	if _, err := Validate(bad); err == nil {
		t.Fatal("writable database")
	}
	page, err := List(t.Context(), g, Query{})
	if err != nil || page.Total != 2 || page.Items[0].UpdatedAt != 1704067200 || page.Items[0].Snippet != "" || page.Items[0].Editable || page.Items[0].CanEdit {
		t.Fatal(page, err)
	}
	if hits, err := List(t.Context(), g, Query{Query: "private"}); err != nil || hits.Total != 0 {
		t.Fatal(hits, err)
	}
	hit := only(t, g, "编辑")
	if hit.Ref != page.Items[0].Ref || !strings.Contains(hit.Snippet, "编辑") {
		t.Fatal(hit)
	}
	d, err := Read(t.Context(), g, hit.Ref, 11, 2)
	if err != nil || d.Body != "编辑" || d.Version == "" || d.NextChar != 13 {
		t.Fatal(d, err)
	}
	if _, err := db.Exec("UPDATE chat_threads SET is_incognito=1 WHERE id='a'"); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(t.Context(), g, hit.Ref, 0, 100); err == nil {
		t.Fatal("stale reference read private row")
	}
	if _, err := db.Exec("ALTER TABLE memories ADD COLUMN is_deleted INTEGER"); err != nil {
		t.Fatal(err)
	}
	if _, err := List(t.Context(), g, Query{}); err == nil {
		t.Fatal("unknown visibility schema accepted")
	}
}

func TestAlmaMemoryRejectsSharedIdentifiers(t *testing.T) {
	g, db := almaMemoryFixture(t)
	if _, err := db.Exec(`DROP TABLE memories;
 CREATE TABLE memories(id TEXT,content TEXT,metadata TEXT,thread_id TEXT,message_id TEXT,created_at TEXT,updated_at TEXT,user_id TEXT,PRIMARY KEY(id,user_id));
 INSERT INTO memories VALUES ('shared','private','{}',NULL,NULL,'1','2','bot'),('shared','visible','{}',NULL,NULL,'1','2','');`); err != nil {
		t.Fatal(err)
	}
	if _, err := List(t.Context(), g, Query{}); err == nil {
		t.Fatal("ambiguous memory identifier accepted")
	}
}

func TestAlmaMemoryScanBudget(t *testing.T) {
	g, db := almaMemoryFixture(t)
	if _, err := db.Exec("DELETE FROM memories"); err != nil {
		t.Fatal(err)
	}
	body := budgetDocument(maxDocument)
	for i := 0; i < 9; i++ {
		if _, err := db.Exec("INSERT INTO memories VALUES(?,?,'{}',NULL,NULL,'1','2',NULL)", i, body); err != nil {
			t.Fatal(err)
		}
	}
	p, err := List(t.Context(), g, Query{Query: "marker"})
	if err != nil || p.Total != 8 || p.NextScanOffset != 8 || p.Skipped != 1 {
		t.Fatal(p, err)
	}
	p, err = List(t.Context(), g, Query{Query: "marker", ScanOffset: p.NextScanOffset})
	if err != nil || p.Total != 1 || p.NextScanOffset != 0 {
		t.Fatal(p, err)
	}
	if d, err := Read(t.Context(), g, p.Items[0].Ref, 0, 6); err != nil || d.Body != "marker" {
		t.Fatal(d.Body, err)
	}
}
