package nativememory

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func databaseFixture(t *testing.T) (Grant, *sql.DB) {
	t.Helper()
	g := Grant{ID: "db", Agent: "codex", Path: filepath.Join(t.TempDir(), "memories_1.sqlite")}
	db, err := sql.Open("sqlite", g.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE stage1_outputs(thread_id TEXT PRIMARY KEY,rollout_slug TEXT,rollout_summary TEXT,raw_memory TEXT,generated_at);
		INSERT INTO stage1_outputs VALUES
		  ('thread-a','Topic A','摘要一','first memory',1700000000000),
		  ('thread-b',NULL,NULL,'other memory','2024-01-01T00:00:00Z'),
		  ('thread-c','title',NULL,'',1),
		  ('thread-d','title',NULL,x'ff',2)`); err != nil {
		t.Fatal(err)
	}
	return g, db
}

func TestCodexThreadSnapshot(t *testing.T) {
	g, db := databaseFixture(t)
	if _, err := Validate(g); err != nil {
		t.Fatal(err)
	}
	restricted := g
	restricted.ProjectKey = "project"
	if _, err := Validate(restricted); err == nil {
		t.Fatal("granted a cross-project thread database to one project")
	}
	page, err := List(t.Context(), g, Query{Limit: 1})
	if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].Kind != "memory" ||
		page.Items[0].UpdatedAt != 1704067200 || page.NextOffset != 1 {
		t.Fatal(page, err)
	}
	row := only(t, g, "摘要一")
	if row.Ref != only(t, g, "FIRST memory").Ref || row.UpdatedAt != 1700000000 || row.Kind != "summary" || row.Title != "Topic A" {
		t.Fatal(row)
	}
	detail, err := Read(t.Context(), g, row.Ref, 0, 0)
	if err != nil || !strings.Contains(detail.Body, "摘要一") || !strings.Contains(detail.Body, "first memory") ||
		strings.Contains(detail.Body, "other memory") || detail.Version == "" {
		t.Fatal(detail, err)
	}
	if _, err := db.Exec(`UPDATE stage1_outputs SET raw_memory='new value' WHERE thread_id='thread-a'`); err != nil {
		t.Fatal(err)
	}
	next, err := Read(t.Context(), g, row.Ref, 0, 0)
	if err != nil || next.Version == detail.Version || !strings.Contains(next.Body, "new value") {
		t.Fatal("committed WAL change not seen", next, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := Read(t.Context(), g, row.Ref, 0, 0); err != nil || got.Version != next.Version {
		t.Fatal(got, err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(g.Path + suffix); !os.IsNotExist(err) {
			t.Fatal("read created a sidecar", suffix, err)
		}
	}
	if err := os.WriteFile(g.Path+"-wal", []byte("PRIVATE"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(t.Context(), g, row.Ref, 0, 0); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal("incomplete WAL accepted", err)
	}
}

func TestCodexRejectsForeignLayout(t *testing.T) {
	g, db := databaseFixture(t)
	if _, err := db.Exec(`ALTER TABLE stage1_outputs RENAME TO private_table;
		CREATE VIEW stage1_outputs AS SELECT * FROM private_table`); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(g); err == nil {
		t.Fatal("accepted view during grant")
	}
	if _, err := List(t.Context(), g, Query{}); err == nil || strings.Contains(err.Error(), "private_table") || strings.Contains(err.Error(), g.Path) {
		t.Fatal("foreign layout accepted", err)
	}
}

func TestOversizedThreadsAreCountedWithoutReadingTheirContents(t *testing.T) {
	g, db := databaseFixture(t)
	if _, err := db.Exec("INSERT INTO stage1_outputs VALUES('too-big', 'oversized', NULL, ?, 0)", strings.Repeat("x", maxDocument+1)); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"", "memory"} {
		page, err := List(t.Context(), g, Query{Query: term})
		if err != nil || page.Total != 2 || len(page.Items) != 2 || page.Skipped != 1 {
			t.Fatal(page, err)
		}
		if page.Items[0].DedupeKey() == "" || page.Items[0].DedupeKey() == page.Items[1].DedupeKey() {
			t.Fatal("two threads collapsed")
		}
		if term != "" && !strings.Contains(page.Items[0].Snippet, term) {
			t.Fatal(page.Items[0])
		}
	}
}

func TestGeneratedLabelsAreNotSearchEvidence(t *testing.T) {
	codex, db := databaseFixture(t)
	alma, _ := almaMemoryFixture(t)
	for _, test := range []struct {
		g Grant
		q string
	}{{codex, "记忆"}, {codex, "线程"}, {codex, "会话"}, {alma, "Alma"}, {alma, "记忆"}} {
		page, err := List(t.Context(), test.g, Query{Query: test.q})
		if err != nil || page.Total != 0 {
			t.Fatalf("matched generated %s %s: %+v %v", test.g.Agent, test.q, page, err)
		}
	}
	if _, err := db.Exec("UPDATE stage1_outputs SET raw_memory='真实记忆结果' WHERE thread_id='thread-a'"); err != nil {
		t.Fatal(err)
	}
	hit := only(t, codex, "记忆")
	if !strings.Contains(hit.Snippet, "真实记忆结果") {
		t.Fatal("missed real body", hit)
	}
}
