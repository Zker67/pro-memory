package nativememory

import (
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/zeebo/blake3"
)

const grokTestText = "已提交主题：偏好紧凑图标"

func grokTestExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func grokTestDigest(body string) string {
	d := blake3.Sum256([]byte(body))
	return hex.EncodeToString(d[:])
}

func grokFixture(t *testing.T, home, scope string) (Grant, *sql.DB) {
	t.Helper()
	base := filepath.Join(home, ".grok/memory-v2", scope)
	file := writeFixture(t, base, "topics/ui.md", grokTestText)
	g := Grant{ID: "grok-scope", Agent: "grok", Path: file}
	if scope != "global" {
		g.ProjectKey = "demo"
	}
	db, err := sql.Open("sqlite", filepath.Join(base, "memory_state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	grokTestExec(t, db, `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
	CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
	INSERT INTO meta VALUES ('schema_version','4');
	CREATE TABLE memory_v2_tombstones(relative_path TEXT NOT NULL UNIQUE);
	CREATE TABLE memory_v2_hidden_observations(relative_path TEXT PRIMARY KEY);
	CREATE TABLE memory_v2_quarantined_paths(relative_path TEXT PRIMARY KEY);
	CREATE TABLE consolidation_operations(operation_id TEXT PRIMARY KEY,status TEXT NOT NULL,generation INTEGER NOT NULL);
	CREATE TABLE consolidation_topic_changes(operation_id TEXT NOT NULL,path TEXT NOT NULL,content_hash TEXT,content TEXT,PRIMARY KEY(operation_id,path));
	INSERT INTO consolidation_operations VALUES('first','completed',1);`)
	grokTestExec(t, db, `INSERT INTO consolidation_topic_changes VALUES ('first','topics\ui.md',?,?)`, grokTestDigest(grokTestText), grokTestText)
	return g, db
}

func TestGrokV2ScopedReadAndRevocation(t *testing.T) {
	home := t.TempDir()
	global, db := grokFixture(t, home, "global")
	project, _ := grokFixture(t, home, "workspaces/demo-bc1234ab")
	for _, g := range []Grant{global, project} {
		if _, err := Validate(g); err != nil {
			t.Fatal(err)
		}
		hit := only(t, g, "紧凑")
		if hit.Kind != "memory" || hit.Snippet != grokTestText {
			t.Fatal(hit)
		}
		detail, err := Read(t.Context(), g, hit.Ref, 0, 0)
		if err != nil || detail.Body != grokTestText {
			t.Fatalf("%+v %v", detail, err)
		}
	}
	hit := only(t, global, "紧凑")
	grokTestExec(t, db, `INSERT INTO memory_v2_tombstones VALUES ('topics/ui.md')`)
	if _, err := Read(t.Context(), global, hit.Ref, 0, 0); err == nil {
		t.Fatal("revoked reference remained readable")
	}
	only(t, project, "紧凑")
	project.ProjectKey = ""
	if _, err := Validate(project); err == nil {
		t.Fatal("workspace topic accepted as global")
	}
	global.Writable = true
	if _, err := Validate(global); err == nil {
		t.Fatal("writable topic")
	}
}

func TestGrokV2UnknownAndSupersededTopics(t *testing.T) {
	for name, stmt := range map[string]string{
		"hidden":            `INSERT INTO memory_v2_hidden_observations VALUES('topics\ui.md')`,
		"quarantined":       `INSERT INTO memory_v2_quarantined_paths VALUES('topics/UI.md')`,
		"version":           `UPDATE meta SET value='5'`,
		"missing":           `DROP TABLE memory_v2_tombstones`,
		"view":              `DROP TABLE memory_v2_tombstones; CREATE VIEW memory_v2_tombstones AS SELECT '' AS relative_path`,
		"incomplete batch":  `CREATE TABLE batch_dream_changes(path TEXT)`,
		"no proof":          `DELETE FROM consolidation_topic_changes`,
		"missing operation": `DELETE FROM consolidation_operations`,
		"hash":              `UPDATE consolidation_topic_changes SET content_hash='bad'`,
		"content":           `UPDATE consolidation_topic_changes SET content='changed'`,
		"pending":           `UPDATE consolidation_operations SET status='topics_written'`,
		"newer delete":      `INSERT INTO consolidation_operations VALUES ('delete','completed',2); INSERT INTO consolidation_topic_changes VALUES('delete','topics/ui.md',NULL,NULL)`,
		"newer pending":     `INSERT INTO consolidation_operations VALUES ('plan','planned',2); INSERT INTO consolidation_topic_changes SELECT 'plan','topics/ui.md',content_hash,content FROM consolidation_topic_changes`,
		"ambiguous":         `INSERT INTO consolidation_operations VALUES ('tie','completed',1); INSERT INTO consolidation_topic_changes SELECT 'tie','topics/ui.md',content_hash,content FROM consolidation_topic_changes`,
	} {
		t.Run(name, func(t *testing.T) {
			g, db := grokFixture(t, t.TempDir(), "global")
			grokTestExec(t, db, stmt)
			if _, err := Validate(g); err == nil {
				t.Fatal("accepted invalid topic")
			}
			if _, err := List(t.Context(), g, Query{}); err == nil {
				t.Fatal("listed invalid topic")
			}
		})
	}
}

func TestGrokV2BatchCommit(t *testing.T) {
	g, db := grokFixture(t, t.TempDir(), "global")
	grokTestExec(t, db, `CREATE TABLE batch_dream_batches(operation_id TEXT PRIMARY KEY,status TEXT NOT NULL,generation INTEGER NOT NULL);
	CREATE TABLE batch_dream_changes(operation_id TEXT NOT NULL,path TEXT NOT NULL,post_hash TEXT NOT NULL, PRIMARY KEY(operation_id,path));
	INSERT INTO consolidation_operations VALUES('batch','completed',2);
	INSERT INTO batch_dream_batches VALUES('batch','completed',2);`)
	body := "最新批次主题"
	grokTestExec(t, db, `INSERT INTO batch_dream_changes VALUES('batch','topics/ui.md',?)`, grokTestDigest(body))
	if err := grokTopicVisible(t.Context(), g.Path); err == nil {
		t.Fatal("accepted stale previous bytes")
	}
	if err := os.WriteFile(g.Path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	only(t, g, "最新")
	grokTestExec(t, db, `DROP TABLE consolidation_topic_changes`)
	only(t, g, "最新")
	grokTestExec(t, db, `UPDATE batch_dream_batches SET status='blocked'`)
	if err := grokTopicVisible(t.Context(), g.Path); err == nil {
		t.Fatal("accepted blocked batch")
	}
}

func TestGrokV2NoImplicitScope(t *testing.T) {
	home := t.TempDir()
	g, _ := grokFixture(t, home, "global")
	for _, rel := range []string{"global/observations/_inbox/ui.md", "global/topics/nested/ui.md", "workspaces/unknown/topics/ui.md", "workspaces/demo-22222222/topics/ui.md", "global/topics/.stage.md"} {
		path := writeFixture(t, home, ".grok/memory-v2/"+rel, grokTestText)
		if err := grokTopicVisible(t.Context(), path); err == nil {
			t.Fatal(rel)
		}
	}
	if err := grokTopicMatches(t.Context(), g.Path, []byte("external change")); err == nil {
		t.Fatal("accepted substituted read bytes")
	}
}
