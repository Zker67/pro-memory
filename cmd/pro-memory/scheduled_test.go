package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/hook"
)

func TestScheduledPrompts(t *testing.T) {
	const prompt = "Run the daily report"
	var calls atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if strings.Count(string(raw), prompt) != 1 {
			t.Error("expected exactly one copy of the launch prompt")
		}
		if calls.Add(1) == 1 && (!strings.Contains(string(raw), "Keep the human followup") || !strings.Contains(string(raw), "/assistant] "+prompt)) {
			t.Error("expected only the assistant copy of the launch prompt and the human followup")
		}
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
	submit(hook.EventPrompt, "scheduled", prompt)
	submit(hook.EventStop, "scheduled", prompt)
	submit(hook.EventPrompt, "manual", prompt)
	submit(hook.EventPrompt, "scheduled", "Please change the report format")
	submit(hook.EventStop, "another", prompt)
	checkQueue(t, st, 0, 0, 0)

	// A durable job may predate the host linking its scheduled session.
	msg := collector.Message{SessionKey: "scheduled", AgentID: "claude", Role: "user", Text: prompt, Source: "native"}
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
	queueNativeMessage(t, home, cfg, "claude", "demo", "scheduled", "user", prompt)
	if err := cmdSync(home, cfg, []string{"--retry-failed"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if calls.Load() != 0 {
		t.Fatal("scheduled launch prompt reached the model")
	}

	queueNativeMessage(t, home, cfg, "claude", "demo", "scheduled", "user", prompt)
	queueNativeMessage(t, home, cfg, "claude", "demo", "scheduled", "user", "Keep the human followup")
	queueNativeMessage(t, home, cfg, "claude", "demo", "scheduled", "assistant", prompt)
	if err := cmdSync(home, cfg, nil); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if calls.Load() != 1 {
		t.Fatalf("expected one consolidation, got %d", calls.Load())
	}

	queueNativeMessage(t, home, cfg, "claude", "demo", "manual", "user", prompt)
	if err := cmdSync(home, cfg, nil); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if calls.Load() != 2 {
		t.Fatal("manual launch prompt was filtered")
	}
}
