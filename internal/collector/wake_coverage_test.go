package collector

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestActiveHostSessionIDs(t *testing.T) {
	home := t.TempDir()
	w := WakeAdapter{DBPath: filepath.Join(home, "wake #1.db"), SkipSubagents: false}
	db, err := sql.Open("sqlite", w.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE sessions(agent_id TEXT, native_id TEXT, project_path TEXT, updated_at INTEGER, spawned INTEGER, parent_key TEXT)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	temp := filepath.Join(home, "chat-sessions", "demo")
	real := filepath.Join(temp, "repo")
	if err := os.MkdirAll(filepath.Join(real, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		agent, id, path string
		ts              int64
		child           int
		parent          string
	}{
		{"codex", "one", home, now, 0, ""},
		{"codex", "one", home, now * 1000, 0, ""},
		{"codex", "old-sec", home, now - 8*86400, 0, ""},
		{"codex", "old-ms", home, (now - 8*86400) * 1000, 0, ""},
		{"codex", "child", home, now, 1, ""},
		{"codex", "linked", home, now, 0, "one"},
		{"codex", "scratch", temp, now, 0, ""},
		{"codex", " ", home, now, 0, ""},
		{"codex", "", home, now, 0, ""},
		{"claude-code", "two", real, now * 1000, 0, ""},
		{"antigravity", "three", "", now, 0, ""},
		{"factory", "shared", "", now, 0, ""},
		{"factory-droid", "shared", "", now, 0, ""},
		{"factory-droid", "four", "", now * 1000, 0, ""},
		{"gemini", "five", "", now, 0, ""},
		{"cursor", "six", "", now, 0, ""},
		{"grok-bot", "other", "", now, 0, ""},
	} {
		if _, err := db.Exec("INSERT INTO sessions VALUES (?,?,?,?,?,?)", row.agent, row.id, row.path, row.ts, row.child, row.parent); err != nil {
			t.Fatal(err)
		}
	}
	got, err := w.ActiveHostSessionIDs(7)
	want := map[string][]string{"codex": {"one"}, "claude": {"two"}, "antigravity": {"three"}, "factory": {"shared", "four"}, "gemini": {"five"}, "cursor": {"six"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions=%v, want %v, err=%v", got, want, err)
	}
	ro, err := w.openRO()
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.Exec("DELETE FROM sessions"); err == nil {
		t.Fatal("Wake connection must be read-only")
	}
}
