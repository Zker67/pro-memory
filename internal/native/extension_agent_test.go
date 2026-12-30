package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func agentTestRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readAgent(t *testing.T, host, root, path string, start Cursor) ([]Record, Cursor, error) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []Record
	cursor, err := parseAgentSource(t.Context(), host, path, root, start, info.Size(), func(r Record) error { rows = append(rows, r); return nil })
	return rows, cursor, err
}

func makeAgentDB(t *testing.T, path, schema string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestAgentCopilotSnapshot(t *testing.T) {
	root := agentTestRoot(t)
	path := filepath.Join(root, "session-store.db")
	db := makeAgentDB(t, path, `PRAGMA journal_mode=WAL;
 CREATE TABLE sessions(id TEXT,cwd TEXT);
 CREATE TABLE turns(session_id TEXT,turn_index INTEGER,user_message TEXT,assistant_response TEXT,timestamp TEXT);
 INSERT INTO sessions VALUES('s','/projects/demo');
 INSERT INTO turns VALUES('s',3,'same',NULL,'2026-01-02 02:00:00'),('s',2,'same','answer','2026-01-02 01:00:00');`)
	records, start, err := readAgent(t, "copilot", root, path, Cursor{})
	if err != nil || len(records) != 3 || records[0].ID == records[2].ID || records[1].Text != "answer" || records[1].Parent != records[0].ID || records[1].CWD != "/projects/demo" || records[0].Timestamp == 0 || records[2].Timestamp-records[0].Timestamp != 3600 {
		t.Fatalf("records=%+v err=%v", records, err)
	}
	stable, next, err := readAgent(t, "copilot", root, path, start)
	if err != nil || len(stable) != 0 || next != start || strings.Contains(start.State, "answer") {
		t.Fatalf("unexpected cached result %v %v %v", stable, next, err)
	}
	if _, err := db.Exec("UPDATE turns SET assistant_response='second reply' WHERE turn_index=3"); err != nil {
		t.Fatal(err)
	}
	updated, _, err := readAgent(t, "copilot", root, path, start)
	if err != nil || len(updated) != 4 || updated[2].ID != records[2].ID || updated[3].Text != "second reply" {
		t.Fatalf("partial turn update %+v %v", updated, err)
	}
}

func TestAgentOpenClawMirrors(t *testing.T) {
	root := agentTestRoot(t)
	events := []string{
		`{"type":"session","id":"s","cwd":"/work"}`,
		`{"type":"message","id":"u","message":{"role":"user","content":"request","timestamp":1700000000000}}`,
		`{"type":"message","id":"old","parentId":"u","message":{"role":"assistant","content":"discarded"}}`,
		`{"type":"message","id":"m","parentId":"u","message":{"role":"user","runtimeContextCarrier":true,"content":"hidden"}}`,
		`{"type":"message","id":"t","parentId":"m","message":{"role":"toolResult","content":"hidden"}}`,
		`{"type":"message","id":"a","parentId":"t","message":{"role":"assistant","content":[{"type":"thinking","text":"hidden"},{"type":"text","text":"reply"}]}}`,
	}
	path := extraFixture(t, root, "agent1/sessions/s.jsonl", strings.Join(events, "\n")+"\n")
	extraFixture(t, root, "agent1/sessions/sessions.json", `{"key":{"sessionId":"s","spawnDepth":1}}`)
	legacy, _, err := readAgent(t, "openclaw", root, path, Cursor{})
	if err != nil || len(legacy) != 2 || legacy[0].Text != "request" || legacy[0].Timestamp != 1700000000 || legacy[1].Text != "reply" || !legacy[0].Subagent || legacy[1].CWD != "/work" {
		t.Fatalf("legacy=%+v err=%v", legacy, err)
	}
	extraFixture(t, root, "agent1/sessions/s.jsonl", strings.Join(events, "\n")+"\n"+`{"type":`)
	if _, _, err := readAgent(t, "openclaw", root, path, Cursor{}); err == nil {
		t.Fatal("accepted partial authoritative snapshot")
	}
	path = filepath.Join(root, "agent1/agent/openclaw-agent.sqlite")
	db := makeAgentDB(t, path, `CREATE TABLE transcript_events(session_id TEXT,seq INTEGER,event_json TEXT);`)
	for i, line := range events {
		if _, err := db.Exec("INSERT INTO transcript_events VALUES('s',?,?)", i, line); err != nil {
			t.Fatal(err)
		}
	}
	dbRows, _, err := readAgent(t, "openclaw", root, path, Cursor{})
	if err != nil || len(dbRows) != 2 {
		t.Fatalf("db=%+v err=%v", dbRows, err)
	}
	for i, v := range legacy {
		if dbRows[i].Session != v.Session || dbRows[i].ID != v.ID || dbRows[i].Text != v.Text || dbRows[i].Role != v.Role || dbRows[i].Branch != v.Branch {
			t.Fatalf("mirror identity changed: %+v vs %+v", v, dbRows[i])
		}
	}
	if _, err := db.Exec(`CREATE TABLE session_windows(session_id TEXT,spawned_by TEXT);
 INSERT INTO session_windows VALUES('s','parent');
 CREATE TABLE session_transcript_active_events(session_id TEXT,event_seq INTEGER,active_position INTEGER);
 INSERT INTO session_transcript_active_events VALUES('s',2,2),('s',1,1);`); err != nil {
		t.Fatal(err)
	}
	selected, _, err := readAgent(t, "openclaw", root, path, Cursor{})
	if err != nil || len(selected) != 2 || selected[0].ID != "u" || selected[1].ID != "old" || !selected[1].Subagent || selected[1].CWD != "/work" {
		t.Fatalf("selected=%+v err=%v", selected, err)
	}
}

func TestAgentKiloVisibleTask(t *testing.T) {
	if kiloSessionID("abc") != "ses_migrated_a9993e364706816aba3e257178" {
		t.Fatal("incompatible Kilo import identity")
	}
	root := agentTestRoot(t)
	const base = "tasks/child/"
	const body = `[
 {"role":"user","ts":1700000000000,"content":"<task>request</task><environment_details># Current Workspace Directory (/work/app) Files</environment_details>"},
 {"role":"assistant","content":[{"type":"thinking","text":"hidden"},{"type":"tool_use","name":"read_file","input":{"path":"hidden"}}]},
 {"role":"user","content":[{"type":"text","text":"[read_file for 'test'] Result:"},{"type":"text","text":"<answer>hidden</answer>"}]},
 {"role":"user","isSummary":true,"content":"hidden"},
 {"role":"assistant","content":"<thinking>hidden</thinking>progress"},
 {"role":"assistant","content":[{"type":"tool_use","id":"tool","name":"ask_followup_question","input":{"question":"details?"}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"tool","content":"<answer>more</answer>"}]},
 {"role":"assistant","content":[{"type":"tool_use","name":"attempt_completion","input":{"result":"done"}}]}
 ]`
	path := extraFixture(t, root, base+"api_conversation_history.json", body)
	got, _, err := readAgent(t, "kilocode", root, path, Cursor{})
	if err != nil || len(got) != 5 || got[0].Timestamp != 1700000000 || got[0].CWD != "/work/app" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	for i, want := range []string{"request", "progress", "details?", "more", "done"} {
		if got[i].Text != want || got[i].Session != kiloSessionID("child") || got[i].ID == "" {
			t.Fatalf("entry %d = %+v", i, got[i])
		}
	}
	extraFixture(t, root, base+"history_item.json", `{"workspace":"/other","parentTaskId":"parent"}`)
	got2, _, err := readAgent(t, "kilocode", root, path, Cursor{})
	if err != nil || len(got2) != len(got) || got2[0].CWD != "/other" || !got2[0].Subagent || got2[0].ID != got[0].ID {
		t.Fatalf("metadata-only change %+v err=%v", got2, err)
	}
	if err := os.WriteFile(path, []byte(body[:len(body)-1]), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = readAgent(t, "kilocode", root, path, Cursor{}); err == nil {
		t.Fatal("accepted partial task array")
	}
}

func TestAgentBoundaries(t *testing.T) {
	root := agentTestRoot(t)
	for _, name := range []string{"sessions/s.reset.1.jsonl", "sessions/s.checkpoint.3.jsonl", "sessions/s.deleted.2.jsonl", "sessions/.hidden.jsonl", "data/other.jsonl"} {
		if matchAgentSource("openclaw", name) {
			t.Fatalf("unexpected transcript %s", name)
		}
	}
	path := extraFixture(t, root, "sessions/s.jsonl", "invalid\n")
	start := Cursor{State: "preserve"}
	if _, next, err := readAgent(t, "openclaw", root, path, start); err == nil || next != start {
		t.Fatalf("bad row advanced progress %+v %v", next, err)
	}
	if _, _, err := readAgent(t, "openclaw", agentTestRoot(t), path, start); !errors.Is(err, errExtraFormat) {
		t.Fatalf("unexpected authorization result %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := parseAgentSource(ctx, "openclaw", path, root, start, 8, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error %v", err)
	}
}

func TestAgentOpenClawMigrationSingleIdentity(t *testing.T) {
	base := agentTestRoot(t)
	home, root := filepath.Join(base, "home"), filepath.Join(base, "agents")
	events := []string{
		`{"type":"session","id":"s"}`,
		`{"type":"message","id":"u","message":{"role":"user","content":"request"}}`,
		`{"type":"message","id":"a","parentId":"u","message":{"role":"assistant","content":"reply"}}`,
	}
	file := extraFixture(t, root, "main/sessions/s.jsonl", strings.Join(events, "\n")+"\n")
	dbPath := filepath.Join(root, "main/agent/openclaw-agent.sqlite")
	db := makeAgentDB(t, dbPath, `CREATE TABLE transcript_events(session_id TEXT,seq INTEGER,event_json TEXT);`)
	for i, line := range events {
		if _, err := db.Exec("INSERT INTO transcript_events VALUES('s',?,?)", i, line); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Service.Enabled = true
	cfg.Collector.Mode = "native"
	cfg.Collector.Roots = map[string]string{"openclaw": root}
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i, paths := range [][]string{nil, {file, dbPath, dbPath}, nil} {
		report, err := Scan(t.Context(), st, cfg, paths)
		if err != nil || report.Errors != 0 || report.Files != 2 || (i == 0 && report.Added != 2) || (i > 0 && report.Added != 0) {
			t.Fatalf("pass %d report=%+v err=%v", i, report, err)
		}
	}
}
