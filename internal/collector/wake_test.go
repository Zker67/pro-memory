package collector

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestWakeCountMatureSinceMatchesFetchSinceWithGrace(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wake.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE sessions (key TEXT PRIMARY KEY, agent_id TEXT, project_path TEXT);
		CREATE TABLE messages (id INTEGER PRIMARY KEY, session_key TEXT, role TEXT, text TEXT, ts INTEGER);
	`)
	if err != nil {
		t.Fatalf("create schema: %v", err)
	}
	now := time.Now().Unix()
	_, err = db.Exec(`INSERT INTO sessions(key, agent_id, project_path) VALUES ('s1', 'codex', '/tmp/demo')`)
	if err != nil {
		t.Fatalf("insert session: %v", err)
	}
	// Row 1: old (sec), Row 2: old (ms), Row 3: fresh (sec), Row 4: fresh (ms)
	_, err = db.Exec(`
		INSERT INTO messages(id, session_key, role, text, ts) VALUES
		(1, 's1', 'user', 'Architecture decision one using Go SQLite', ?),
		(2, 's1', 'assistant', 'Confirmed we use pure Go modernc sqlite driver', ?),
		(3, 's1', 'user', 'Recent active turn still inside grace window', ?),
		(4, 's1', 'assistant', 'Recent assistant reply inside grace window', ?)
	`, now-300, (now-240)*1000, now-30, (now-10)*1000)
	if err != nil {
		t.Fatalf("insert messages: %v", err)
	}
	_ = db.Close()

	wake := WakeAdapter{DBPath: dbPath}
	mature, err := wake.CountMatureSince("", 120)
	if err != nil {
		t.Fatalf("CountMatureSince: %v", err)
	}
	if mature != 2 {
		t.Fatalf("expected 2 mature messages (>120s old), got %d", mature)
	}

	all, err := wake.CountMatureSince("", 0)
	if err != nil {
		t.Fatalf("CountMatureSince(0): %v", err)
	}
	if all != 4 {
		t.Fatalf("expected 4 messages when idleGrace=0, got %d", all)
	}

	msgs, maxID, err := wake.FetchSinceWithGrace("", 40, 120)
	if err != nil {
		t.Fatalf("FetchSinceWithGrace: %v", err)
	}
	if len(msgs) != 2 || maxID != 2 {
		t.Fatalf("expected 2 fetched mature messages with maxID=2, got len=%d maxID=%d", len(msgs), maxID)
	}
}

func TestWakeSkipsSubagentsSidechainAndAncientReindexedRows(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wake_full.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE sessions (
			key TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			project_path TEXT NOT NULL DEFAULT '',
			parent_key TEXT NOT NULL DEFAULT '',
			spawned INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE messages (
			id INTEGER PRIMARY KEY,
			session_key TEXT NOT NULL,
			sidechain_id TEXT,
			role TEXT,
			ts INTEGER,
			text TEXT NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create schema: %v", err)
	}
	now := time.Now().Unix()
	_, err = db.Exec(`
		INSERT INTO sessions(key, agent_id, project_path, parent_key, spawned) VALUES
		('main-1', 'claude-code', '/tmp/proj', '', 0),
		('sub-1', 'claude-code', '/tmp/proj', 'main-1', 1)
	`)
	if err != nil {
		t.Fatalf("insert sessions: %v", err)
	}
	// 1: valid mature main message
	// 2: subagent message (spawned=1) -> must skip
	// 3: sidechain message -> must skip
	// 4: ancient re-indexed message (60 days old) -> must skip from msgs while advancing maxID
	_, err = db.Exec(`
		INSERT INTO messages(id, session_key, sidechain_id, role, ts, text) VALUES
		(1, 'main-1', NULL, 'user', ?, 'Main session architecture decision to keep'),
		(2, 'sub-1', NULL, 'assistant', ?, 'Subagent chatter that should be excluded'),
		(3, 'main-1', 'sc-1', 'assistant', ?, 'Sidechain message that should be excluded'),
		(4, 'main-1', NULL, 'user', ?, 'Ancient transcript reindexed 60 days later')
	`, (now-300)*1000, (now-300)*1000, (now-300)*1000, (now-60*86400)*1000)
	if err != nil {
		t.Fatalf("insert messages: %v", err)
	}
	_ = db.Close()

	wake := WakeAdapter{
		DBPath:        dbPath,
		SkipSubagents: true,
		MaxAgeDays:    14,
	}

	mature, err := wake.CountMatureSince("", 120)
	if err != nil {
		t.Fatalf("CountMatureSince: %v", err)
	}
	if mature != 1 {
		t.Fatalf("expected exactly 1 mature non-subagent non-ancient message, got %d", mature)
	}

	msgs, maxID, err := wake.FetchSinceWithGrace("", 40, 120)
	if err != nil {
		t.Fatalf("FetchSinceWithGrace: %v", err)
	}
	if len(msgs) != 1 || msgs[0].CursorID != 1 {
		t.Fatalf("expected only message id=1, got %+v", msgs)
	}
	if maxID != 4 {
		t.Fatalf("expected watermark maxID=4 to advance past ancient row, got %d", maxID)
	}
}

func TestCollapseConsecutiveAssistantPreservesTurnsAcrossInterleavedSessions(t *testing.T) {
	in := []Message{
		{SessionKey: "s1", Role: "user", Text: "Question 1 in s1"},
		{SessionKey: "s1", Role: "assistant", Text: "Let me read file A..."},
		{SessionKey: "s1", Role: "assistant", Text: "Now checking file B..."},
		{SessionKey: "s2", Role: "user", Text: "Question 1 in s2"},
		{SessionKey: "s1", Role: "assistant", Text: "Final conclusion for s1 turn 1"},
		{SessionKey: "s2", Role: "assistant", Text: "Final conclusion for s2 turn 1"},
		{SessionKey: "s1", Role: "user", Text: "Follow-up in s1"},
		{SessionKey: "s1", Role: "assistant", Text: "Final conclusion for s1 turn 2"},
	}

	got := CollapseConsecutiveAssistant(in)
	if len(got) != 6 {
		t.Fatalf("expected 6 messages after collapsing consecutive assistants, got %d: %+v", len(got), got)
	}
	wantTexts := []string{
		"Question 1 in s1",
		"Question 1 in s2",
		"Final conclusion for s1 turn 1",
		"Final conclusion for s2 turn 1",
		"Follow-up in s1",
		"Final conclusion for s1 turn 2",
	}
	for i, w := range wantTexts {
		if got[i].Text != w {
			t.Fatalf("idx %d: want %q, got %q", i, w, got[i].Text)
		}
	}
}

func TestWakePureToolCallsDoNotBreakAdjacentUserMerging(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wake_tools.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE sessions (key TEXT PRIMARY KEY, agent_id TEXT, project_path TEXT);
		CREATE TABLE messages (id INTEGER PRIMARY KEY, session_key TEXT, role TEXT, text TEXT, ts INTEGER);
	`)
	if err != nil {
		t.Fatalf("create schema: %v", err)
	}
	now := time.Now().Unix()
	_, _ = db.Exec(`INSERT INTO sessions(key, agent_id, project_path) VALUES ('s1', 'claude-code', '/tmp/demo')`)
	_, err = db.Exec(`
		INSERT INTO messages(id, session_key, role, text, ts) VALUES
		(1, 's1', 'user', '帮我重构一下订单清理脚本', ?),
		(2, 's1', 'assistant', ' Bash ls -la /tmp/demo', ?),
		(3, 's1', 'assistant', ' Read /tmp/demo/cleanup.sql', ?),
		(4, 's1', 'user', '别删表', ?),
		(5, 's1', 'assistant', ' exec text(await tools.exec_command({cmd:"go test ./..."}))', ?),
		(6, 's1', 'user', '改用软删除', ?),
		(7, 's1', 'assistant', '已全部改成软删除方案并通过测试。', ?)
	`, now-300, now-295, now-290, now-285, now-280, now-275, now-260)
	if err != nil {
		t.Fatalf("insert rows: %v", err)
	}
	_ = db.Close()

	wake := WakeAdapter{DBPath: dbPath}
	msgs, maxID, err := wake.FetchSinceWithGrace("", 40, 120)
	if err != nil {
		t.Fatalf("FetchSinceWithGrace: %v", err)
	}
	if maxID != 7 {
		t.Fatalf("expected maxID=7, got %d", maxID)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 finalized messages (merged user burst + final assistant), got %d: %+v", len(msgs), msgs)
	}
	wantUser := "帮我重构一下订单清理脚本\n别删表\n改用软删除"
	if msgs[0].Role != "user" || msgs[0].Text != wantUser {
		t.Fatalf("expected merged user burst %q, got %+v", wantUser, msgs[0])
	}
	if msgs[1].Role != "assistant" || !strings.Contains(msgs[1].Text, "软删除") {
		t.Fatalf("expected final assistant reply, got %+v", msgs[1])
	}
}
