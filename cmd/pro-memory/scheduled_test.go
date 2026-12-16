package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestScheduledPrompts(t *testing.T) {
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("scheduled input reached the model")
		respondOK(w)
	})
	cfg.Collector.CodegDBPath = filepath.Join(home, "codeg.db")
	cfg.Sync.AutoTrigger = false
	cfg.Injection.PromptRecall = false
	cfg.Injection.TimeoutMS = 1000
	db, err := sql.Open("sqlite", cfg.Collector.CodegDBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE automation(id INTEGER, config TEXT);
 CREATE TABLE automation_run(automation_id INTEGER,conversation_id INTEGER,"trigger" TEXT);
 CREATE TABLE conversation(id INTEGER,external_id TEXT);
 INSERT INTO automation VALUES (1,'{"action":"launch_session","display_text":"Run the daily report"}');
 INSERT INTO conversation VALUES (1,'scheduled'),(2,'manual');
 INSERT INTO automation_run VALUES (1,1,'schedule'),(1,2,'manual');`)
	if err != nil {
		t.Fatal(err)
	}

	submit := func(event, sid, text string) {
		t.Helper()
		raw, err := json.Marshal(hook.IncomingPayload{SessionID: sid, Prompt: text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := hook.Execute(home, cfg, hook.HostClaude, event, home, strings.NewReader(string(raw))); err != nil {
			t.Fatal(err)
		}
	}
	const prompt = "Run the daily report"
	submit(hook.EventPrompt, "scheduled", prompt)
	submit(hook.EventStop, "scheduled", prompt)
	checkQueue(t, st, 0, 0, 0)

	// An existing job and a capture from before the host linked the session.
	msg := collector.Message{SessionKey: "scheduled", Role: "user", Text: prompt, Source: collector.HookQueueSourceName}
	jobs, err := projectJobs([]collector.Message{msg})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.FailSyncJob(jobs[0].ID, -1); err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueCapture(store.QueuedEvent{SessionID: "scheduled", Text: prompt}); err != nil {
		t.Fatal(err)
	}
	if err := cmdSync(home, cfg, []string{"--retry-failed"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	submit(hook.EventPrompt, "manual", prompt)
	submit(hook.EventPrompt, "scheduled", "Please change the report format")
	submit(hook.EventStop, "another", prompt)
	checkQueue(t, st, 3, 0, 0)

	cfg.Collector.WakeDBPath = filepath.Join(home, "wake.db")
	wakeDB, err := sql.Open("sqlite", cfg.Collector.WakeDBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer wakeDB.Close()
	_, err = wakeDB.Exec(`CREATE TABLE sessions(key TEXT,agent_id TEXT,project_path TEXT);
 CREATE TABLE messages(id INTEGER,session_key TEXT,role TEXT,text TEXT,ts INTEGER);
 INSERT INTO sessions VALUES ('claude-code:scheduled','claude-code','');
 INSERT INTO messages VALUES (1,'claude-code:scheduled','user','Run the daily report',0),
 (2,'claude-code:scheduled','user','Keep the human followup',0),
 (3,'claude-code:scheduled','assistant','Run the daily report',0);`)
	if err != nil {
		t.Fatal(err)
	}
	wake := collector.NewWakeAdapter(cfg.Collector)
	wake.Scheduled = collector.LoadScheduledPrompts(t.Context(), cfg.Collector.CodegDBPath, "")
	messages, cursor, err := wake.FetchSince("", 20)
	if err != nil || cursor != 3 || len(messages) != 2 || messages[0].Text != "Keep the human followup" || messages[1].Role != "assistant" {
		t.Fatalf("unexpected wake output: %v %d %v", messages, cursor, err)
	}
}
