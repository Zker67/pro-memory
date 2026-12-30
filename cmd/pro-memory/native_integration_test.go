package main

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestNativeSixHostsOnePass(t *testing.T) {
	for _, host := range config.ValidHosts() {
		t.Run(host, func(t *testing.T) {
			var requests atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				body := string(data)
				if err != nil || strings.Count(body, "Use the blue deployment plan") != 1 || strings.Count(body, "The plan is now recorded") != 1 ||
					strings.Contains(body, "privateToolData") || strings.Contains(body, "stale message") || strings.Contains(body, "origin_root") {
					t.Error("request did not contain exactly the two public, current messages")
				}
				requests.Add(1)
				respondOK(w) // An empty fact list must still consume both messages.
			})
			root := cfg.Collector.Roots[host]
			if root == "" {
				root = t.TempDir()
			}
			cfg.Collector.Roots = map[string]string{host: root}
			cfg.Injection.Enabled = false
			cfg.Collector.MaxMessageAgeDays = 1
			cfg.Collector.History = true
			if err := config.Save(home, cfg); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(home)
			if err != nil {
				t.Fatal(err)
			}
			cwd := testutil.ProjectDir(t, filepath.Join(home, "example"))
			now := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
			name := "session-fixture.jsonl"
			var input string
			switch host {
			case "codex":
				input = `{"type":"session_meta","payload":{"id":"session","cwd":%[1]q}}
{"type":"event_msg","timestamp":"2001-01-01T00:00:00Z","payload":{"type":"user_message","message":"stale message"}}
{"type":"event_msg","timestamp":%[2]q,"payload":{"type":"user_message","message":"Use the blue deployment plan"}}
{"type":"response_item","timestamp":%[2]q,"payload":{"type":"message","role":"user","content":"Use the blue deployment plan"}}
{"type":"response_item","timestamp":%[2]q,"payload":{"type":"function_call_output","output":"privateToolData"}}
{"type":"event_msg","timestamp":%[2]q,"payload":{"type":"agent_message","message":"The plan is now recorded"}}`
			case "claude":
				input = `{"type":"user","uuid":"u","sessionId":"session","cwd":%[1]q,"timestamp":%[2]q,"message":{"content":"Use the blue deployment plan"}}
{"type":"assistant","uuid":"a","sessionId":"session","timestamp":%[2]q,"message":{"content":[{"type":"thinking","text":"privateToolData"},{"type":"text","text":"The plan is now recorded"}]}}`
			case "factory", "cursor":
				if host == "cursor" {
					name = "agent-transcripts/session/session.jsonl"
				}
				input = `{"id":"u","sessionId":"session","cwd":%[1]q,"timestamp":%[2]q,"message":{"role":"user","content":"Use the blue deployment plan"}}
{"id":"a","timestamp":%[2]q,"message":{"role":"assistant","content":"The plan is now recorded"}}`
			case "gemini":
				name = "tmp/project/chats/session-fixture.json"
				input = `{"sessionId":"session","cwd":%[1]q,"messages":[{"id":"u","type":"user","timestamp":%[2]q,"content":"Use the blue deployment plan"},{"id":"a","type":"gemini","timestamp":%[2]q,"content":"The plan is now recorded"}]}`
			case "antigravity":
				name = "session/.system_generated/logs/transcript.jsonl"
				input = `{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","workspacePaths":[%[1]q]}
{"type":"USER_INPUT","step_index":1,"created_at":%[2]q,"content":"<USER_REQUEST>Use the blue deployment plan</USER_REQUEST>"}
{"type":"PLANNER_RESPONSE","step_index":2,"created_at":%[2]q,"content":"The plan is now recorded"}`
			default:
				t.Fatal("host fixture required")
			}
			file := filepath.Join(root, name)
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(fmt.Sprintf(input, cwd, now)+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			offline := cfg
			offline.LLM.Provider = "none"
			if err := cmdSync(home, offline, []string{"--scan-only"}); err != nil {
				t.Fatal(err)
			}
			checkQueue(t, st, 2, 0, 0)
			if requests.Load() != 0 {
				t.Fatal("scan-only sent a request")
			}
			for range 2 {
				if report, err := native.Scan(t.Context(), st, cfg, []string{file}); err != nil || report.Errors != 0 || report.Added != 0 {
					t.Fatalf("notification after sweep: %+v %v", report, err)
				}
				if err := cmdSync(home, cfg, nil); err != nil {
					t.Fatal(err)
				}
				checkQueue(t, st, 0, 0, 0)
			}
			// Rebuild file progress only. A completed job no longer exists, so
			// message ownership must protect the second handoff on its own.
			db, err := sql.Open("sqlite", config.StateDBPath(home))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec("DELETE FROM native_files"); err != nil {
				t.Fatal(err)
			}
			if err := cmdSync(home, cfg, nil); err != nil {
				t.Fatal(err)
			}
			checkQueue(t, st, 0, 0, 0)
			if requests.Load() != 1 {
				t.Fatalf("got %d consolidation calls", requests.Load())
			}
		})
	}
}

func TestNativeDispatchAfterGrantRemoved(t *testing.T) {
	var requests atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) { requests.Add(1); respondOK(w) }, "demo")
	inputs := syncInputs{st: st, cfg: cfg, limit: 20}
	batch, err := inputs.next(1, false)
	if err != nil || len(batch.jobs) != 1 {
		t.Fatalf("stage: %+v %v", batch, err)
	}
	delete(cfg.Collector.Roots, "codex")
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	if err := cmdSync(home, cfg, []string{"--no-scan"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 1)
	if requests.Load() != 0 {
		t.Fatal("revoked host sent to provider")
	}
}

func TestNativeAmbiguousClaimIsNotRetried(t *testing.T) {
	var requests atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) { requests.Add(1); respondOK(w) }, "demo")
	inputs := syncInputs{st: st, cfg: cfg, limit: 20}
	batch, err := inputs.next(1, false)
	if err != nil || len(batch.jobs) != 1 {
		t.Fatalf("stage: %+v %v", batch, err)
	}
	if err := st.ClaimSyncJob(batch.jobs[0]); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--retry-failed"}} {
		if err := cmdSync(home, cfg, args); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := st.ListSyncJobs(10)
	if err != nil || len(jobs) != 1 || jobs[0].RetryAt != store.SyncJobNeedsReview || requests.Load() != 0 {
		t.Fatalf("unknown outcome replayed: %v %v", jobs, err)
	}
}
