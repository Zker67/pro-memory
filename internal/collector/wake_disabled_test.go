package collector

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestWakeAdapterSkipsDisabledHosts(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wake.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE sessions (
			key TEXT PRIMARY KEY,
			agent_id TEXT,
			project_path TEXT,
			spawned INTEGER DEFAULT 0
		);
		CREATE TABLE messages (
			id INTEGER PRIMARY KEY,
			session_key TEXT,
			role TEXT,
			text TEXT,
			ts INTEGER
		);
	`)
	if err != nil {
		t.Fatal(err)
	}

	ts := time.Now().Add(-10 * time.Minute).Unix()
	_, err = db.Exec(`
		INSERT INTO sessions(key, agent_id, project_path, spawned) VALUES
			('s-claude', 'claude-code', '/repo/demo', 0),
			('s-codex', 'codex', '/repo/demo', 0);
		INSERT INTO messages(id, session_key, role, text, ts) VALUES
			(1, 's-claude', 'user', 'Claude message that should be ignored when claude is disabled.', ?),
			(2, 's-codex', 'user', 'Codex message that should still be collected normally.', ?);
	`, ts, ts)
	if err != nil {
		t.Fatal(err)
	}

	wake := WakeAdapter{
		DBPath:        dbPath,
		SkipSubagents: true,
		MaxAgeDays:    14,
	}.WithDisabledHosts([]string{"claude"})

	msgs, maxID, err := wake.FetchSince("0", 10)
	if err != nil {
		t.Fatalf("FetchSince: %v", err)
	}
	if maxID != 2 {
		t.Fatalf("expected watermark to advance to 2, got %d", maxID)
	}
	if len(msgs) != 1 || msgs[0].AgentID != "codex" {
		t.Fatalf("expected only codex message, got %+v", msgs)
	}
}
