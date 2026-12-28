package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/doctor"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

func syncFixture(t *testing.T, handler http.HandlerFunc, names ...string) (string, config.Config, *store.Store) {
	t.Helper()
	home := t.TempDir()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.LLM.Provider = "openai"
	cfg.LLM.Model = "fake"
	cfg.LLM.BaseURL = server.URL
	cfg.LLM.APIKeyEnv = "PRO_MEMORY_TEST_KEY"
	t.Setenv(cfg.LLM.APIKeyEnv, "fake")
	cfg.Sync.IdleGraceSeconds = 0
	cfg.Sync.CooldownSeconds = 0
	cfg.Sync.MinNewMessages = 1
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, name := range names {
		err := st.EnqueueCapture(store.QueuedEvent{
			ProjectKey: name, ProjectName: name, ProjectRoot: filepath.Join(home, name),
			SessionID: name, Host: "test", Text: "Remember the deployment process for fixture-" + name + " and verify each release.",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return home, cfg, st
}

func respondOK(w http.ResponseWriter) {
	fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"}}]}`)
}

func TestMixedSourcesSurviveServiceOutage(t *testing.T) {
	var calls atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), "wake-only message") || !strings.Contains(string(raw), "hook-only message") {
			t.Error("lost source data")
		}
		if calls.Add(1) == 1 {
			http.Error(w, "unavailable", 503)
			return
		}
		respondOK(w)
	})
	cfg.Collector.Mode = "auto"
	cfg.Collector.WakeDBPath = filepath.Join(home, "wake.db")
	db, err := sql.Open("sqlite", cfg.Collector.WakeDBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE sessions(key TEXT,agent_id TEXT,project_path TEXT);
 CREATE TABLE messages(id INTEGER PRIMARY KEY,session_key TEXT,role TEXT,text TEXT,ts INTEGER)`)
	if err != nil {
		t.Fatal(err)
	}
	proj := project.Resolve(filepath.Join(home, "demo"))
	if _, err := db.Exec("INSERT INTO sessions VALUES ('one','test',?)", proj.Root); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO messages VALUES (42,'one','user','Keep this wake-only message for the migration.',?)", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueCapture(store.QueuedEvent{ProjectRoot: proj.Root, SessionID: "two", Text: "Keep this hook-only message for the migration."}); err != nil {
		t.Fatal(err)
	}
	if err := cmdSync(home, cfg, []string{"--background"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if cursor, err := st.GetWatermark("wake"); err != nil || cursor != "42" || calls.Load() != 2 {
		t.Fatalf("cursor=%q err=%v calls=%d", cursor, err, calls.Load())
	}
}

func checkQueue(t *testing.T, st *store.Store, captures, jobs, paused int64) {
	t.Helper()
	stats, err := st.Stats("")
	if err != nil {
		t.Fatal(err)
	}
	if stats.PendingQueue != captures || stats.PendingSyncJobs != jobs || stats.PausedSyncJobs != paused {
		t.Fatalf("got captures/jobs/paused %d/%d/%d, want %d/%d/%d", stats.PendingQueue, stats.PendingSyncJobs, stats.PausedSyncJobs, captures, jobs, paused)
	}
}

func TestSyncIsolatesAndPausesRejectedInput(t *testing.T) {
	var rejected, healthy atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "fixture-alpha") {
			if rejected.Add(1) <= 3 {
				http.Error(w, `{"error":{"code":"context_length_exceeded"}}`, 400)
				return
			}
		} else {
			healthy.Add(1)
		}
		respondOK(w)
	}, "alpha", "bravo", "charlie")
	if err := cmdSync(home, cfg, []string{"--background", "--wait-idle", "--limit", "2", "--max-batches", "1"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 1)
	if healthy.Load() != 2 || rejected.Load() != 3 {
		t.Fatalf("healthy=%d rejected=%d", healthy.Load(), rejected.Load())
	}
	if err := cmdSync(home, cfg, []string{"--retry-failed"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if healthy.Load() != 2 || rejected.Load() != 4 {
		t.Fatal("manual retry replayed a successful project or skipped failed input")
	}
}

func TestPolicySplitResumesOnlyUnfinishedChildren(t *testing.T) {
	var calls, accepted atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		call := calls.Add(1)
		if call == 4 {
			http.Error(w, `{"error":{"reason":"cc_not_claude_code"}}`, 400)
			return
		}
		if strings.Contains(string(raw), "reject-fixture") {
			http.Error(w, `{"error":{"code":"content_policy_violation","message":"reject-fixture"}}`, 403)
			return
		}
		accepted.Add(1)
		respondOK(w)
	})
	for _, marker := range []string{"first", "second", "reject-fixture", "fourth", "fifth"} {
		err := st.EnqueueCapture(store.QueuedEvent{
			ProjectKey: "demo", ProjectName: "demo", ProjectRoot: filepath.Join(home, "demo"),
			SessionID: marker, Host: "test", Text: "Remember this fixture message: " + marker,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := cmdSync(home, cfg, []string{"--dry-run"}); err != nil || calls.Load() != 1 {
		t.Fatalf("preview calls=%d err=%v", calls.Load(), err)
	}
	checkQueue(t, st, 5, 0, 0)
	if err := cmdSync(home, cfg, nil); err == nil {
		t.Fatal("expected service interruption after first successful half")
	}
	checkQueue(t, st, 0, 1, 0)
	if err := cmdSync(home, cfg, []string{"--background"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 1)
	if accepted.Load() != 2 || calls.Load() != 7 {
		t.Fatalf("accepted=%d calls=%d", accepted.Load(), calls.Load())
	}
	log, err := os.ReadFile(filepath.Join(home, "sync.log"))
	if err != nil || !strings.Contains(string(log), `"cursor_id":3`) || strings.Contains(string(log), "reject-fixture") {
		t.Fatalf("unexpected failure metadata: %s, %v", log, err)
	}
}

func TestSyncSplitsOnlySizeBoundInputs(t *testing.T) {
	for _, failure := range []string{"context_length", "output_truncated", "quota"} {
		t.Run(failure, func(t *testing.T) {
			var calls, first, second atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				raw, _ := io.ReadAll(r.Body)
				a := strings.Contains(string(raw), "size-fixture-first")
				b := strings.Contains(string(raw), "size-fixture-second")
				switch {
				case a && b:
					switch failure {
					case "context_length":
						http.Error(w, `{"error":{"code":"context_length_exceeded"}}`, 400)
					case "output_truncated":
						fmt.Fprint(w, `{"choices":[{"message":{"content":"{"},"finish_reason":"length"}]}`)
					case "quota":
						http.Error(w, `{"error":{"code":"insufficient_quota","message":"maximum context length"}}`, 400)
					}
					return
				case a:
					first.Add(1)
				case b:
					second.Add(1)
				default:
					t.Error("lost normalized message content")
				}
				respondOK(w)
			})
			for _, id := range []string{"first", "second"} {
				if err := st.EnqueueCapture(store.QueuedEvent{
					ProjectKey: "demo", ProjectName: "demo", ProjectRoot: filepath.Join(home, "demo"),
					SessionID: id, Host: "test", Text: "Remember this complete message size-fixture-" + id,
				}); err != nil {
					t.Fatal(err)
				}
			}
			out, err := captureStdout(t, func() error { return cmdSync(home, cfg, nil) })
			if failure == "quota" {
				if err == nil || calls.Load() != 1 {
					t.Fatalf("quota failure should stop the batch: calls=%d err=%v", calls.Load(), err)
				}
				checkQueue(t, st, 0, 1, 0)
				return
			}
			if err != nil || calls.Load() != 3 || first.Load() != 1 || second.Load() != 1 ||
				!strings.Contains(out, `"size_splits": 1`) || !strings.Contains(out, `"policy_splits": 0`) {
				t.Fatalf("calls=%d first=%d second=%d err=%v output=%q", calls.Load(), first.Load(), second.Load(), err, out)
			}
			checkQueue(t, st, 0, 0, 0)
		})
	}
}

func TestSyncRecoversOnlyUnfinishedJobs(t *testing.T) {
	var calls atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			http.Error(w, `{"error":{"reason":"cc_not_claude_code"}}`, 400)
			return
		}
		respondOK(w)
	}, "alpha", "bravo", "charlie")
	if err := cmdSync(home, cfg, nil); err == nil {
		t.Fatal("expected a global error")
	}
	checkQueue(t, st, 0, 2, 0)
	if err := cmdSync(home, cfg, []string{"--dry-run"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 2, 0)
	if err := cmdSync(home, cfg, []string{"--background"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if calls.Load() != 6 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestSyncDrainsPastRoundLimit(t *testing.T) {
	var calls atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respondOK(w)
	}, "alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india")
	cfg.Sync.MinNewMessages = 2
	args := []string{"--limit", "2", "--max-batches", "1"}
	if err := cmdSync(home, cfg, args); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 7, 0, 0)
	if err := cmdSync(home, cfg, append(args, "--background")); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 0)
	if calls.Load() != 9 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestListPausedDoesNotInitializeStore(t *testing.T) {
	home := t.TempDir()
	out, err := captureStdout(t, func() error { return cmdSync(home, config.Default(), []string{"--list-paused"}) })
	if err != nil || !strings.Contains(out, "No paused sync jobs.") {
		t.Fatalf("uninitialized list: %q %v", out, err)
	}
	if _, err := os.Stat(config.StateDBPath(home)); !os.IsNotExist(err) {
		t.Fatalf("listing a missing store must not initialize it: %v", err)
	}
}

func TestListAndDropPausedJobs(t *testing.T) {
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "reject-fixture") {
			http.Error(w, `{"error":{"code":"content_policy_violation"}}`, 403)
			return
		}
		respondOK(w)
	})
	err := st.EnqueueCapture(store.QueuedEvent{
		ProjectKey: "demo", ProjectName: "demo", ProjectRoot: filepath.Join(home, "demo"),
		SessionID: "s1", Host: "test", Text: "Remember reject-fixture with token sk-abcdefghijklmnopqrstuvwx for the deploy.",
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return cmdSync(home, cfg, []string{"--list-paused"}) })
	if err != nil || !strings.Contains(out, "No paused sync jobs.") {
		t.Fatalf("empty list: %q %v", out, err)
	}
	if err := cmdSync(home, cfg, []string{"--background"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 0, 0, 1)
	jobs, _ := st.ListSyncJobs(0)
	id := jobs[0].ID

	out, err = captureStdout(t, func() error { return cmdSync(home, cfg, []string{"--list-paused"}) })
	if err != nil || !strings.Contains(out, fmt.Sprintf(`"id": %d`, id)) || !strings.Contains(out, "reject-fixture") ||
		!strings.Contains(out, `"cursor_id"`) || !strings.Contains(out, `"failure_kind": "content_rejection"`) ||
		strings.Contains(out, "sk-abcdefghijklmnop") {
		t.Fatalf("list output: %q %v", out, err)
	}

	for _, args := range [][]string{
		{"--list-paused", "--drop-paused", "1"},
		{"--drop-paused", "1", "--retry-failed"},
		{"--list-paused", "--background"},
		{"--drop-paused", "-3"},
	} {
		if err := cmdSync(home, cfg, args); err == nil {
			t.Fatalf("expected %v to be rejected", args)
		}
	}
	if err := cmdSync(home, cfg, []string{"--drop-paused", "9999"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing id: %v", err)
	}
	checkQueue(t, st, 0, 0, 1)

	out, err = captureStdout(t, func() error { return cmdSync(home, cfg, []string{"--drop-paused", strconv.FormatInt(id, 10)}) })
	if err != nil || !strings.Contains(out, `"dropped"`) {
		t.Fatalf("drop: %q %v", out, err)
	}
	checkQueue(t, st, 0, 0, 0)
	if msg, _ := st.GetWatermark(syncer.LastSyncErrorKey); msg != "" {
		t.Fatalf("stale last error kept after the queue emptied: %q", msg)
	}
	log, _ := os.ReadFile(filepath.Join(home, "sync.log"))
	if !strings.Contains(string(log), `"kind":"job_dropped"`) {
		t.Fatalf("missing audit line: %s", log)
	}
	for _, c := range doctor.Run(home, cfg).Checks {
		if c.Name == "sync_pipeline" && c.Status != "ok" {
			t.Fatalf("doctor still warns: %+v", c)
		}
	}
}

func TestForegroundSyncReportsRunningHolder(t *testing.T) {
	home, cfg, _ := syncFixture(t, func(w http.ResponseWriter, r *http.Request) { respondOK(w) }, "alpha")
	lock := fmt.Sprintf("pid=%d\ntime=%d\nstate=running\n", os.Getppid(), time.Now().Unix())
	if err := os.WriteFile(syncer.LockPath(home), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	err := cmdSync(home, cfg, nil)
	if !errors.Is(err, syncer.ErrAlreadyRunning) || !strings.Contains(err.Error(), "actively running") {
		t.Fatalf("expected running-holder error, got %v", err)
	}
	// A waiting background holder hands over the lock.
	lock = strings.Replace(lock, "running", "waiting", 1)
	if err := os.WriteFile(syncer.LockPath(home), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		for i := 0; i < 100 && !syncer.PreemptRequested(home); i++ {
			time.Sleep(20 * time.Millisecond)
		}
		_ = os.Remove(syncer.LockPath(home))
	}()
	if err := cmdSync(home, cfg, nil); err != nil {
		t.Fatalf("expected foreground takeover, got %v", err)
	}
}
