package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/llm"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func stagedWorker(t *testing.T, handler http.HandlerFunc) (*syncWorker, store.SyncJob) {
	t.Helper()
	home, cfg, st := syncFixture(t, handler)
	dir := testutil.ProjectDir(t, filepath.Join(home, "demo"))
	msg := collector.Message{Source: "native", CursorID: 43, AgentID: "codex", SessionKey: "sample",
		Project: project.Resolve(dir), Role: "user", Text: "Keep release artifacts for two weeks."}
	data, err := json.Marshal([]collector.Message{msg})
	if err != nil {
		t.Fatal(err)
	}
	jobs := []store.SyncJob{{Source: "native", Messages: data}}
	if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
		t.Fatal(err)
	}
	return &syncWorker{st: st, cons: llm.NewConsolidator(cfg, st)}, jobs[0]
}

func TestSyncJobUncertainOutcomeCannotReplay(t *testing.T) {
	for _, tc := range []struct{ name, kind, trigger string }{
		{"lost_response", "outcome_unknown", ""},
		{"redirect", "outcome_unknown", ""},
		{"apply_failed", "apply_failed", "CREATE TRIGGER fail_apply BEFORE INSERT ON projects BEGIN SELECT RAISE(ABORT,'fixture'); END"},
		{"ack_failed", "apply_failed", "CREATE TRIGGER fail_ack BEFORE DELETE ON sync_jobs BEGIN SELECT RAISE(ABORT,'fixture'); END"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			worker, job := stagedWorker(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.name == "redirect" {
					http.Redirect(w, r, "/second", http.StatusTemporaryRedirect)
					return
				}
				if tc.name == "lost_response" {
					// Return successful headers but interrupt the body.
					w.Header().Set("Content-Length", "100")
					fmt.Fprint(w, "partial")
					return
				}
				respondOK(w)
			})
			home := worker.st.HomeDir()
			if tc.trigger != "" {
				db, err := sql.Open("sqlite", config.StateDBPath(home))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(tc.trigger); err != nil {
					t.Fatal(err)
				}
			}
			if err := worker.process(job); err == nil {
				t.Fatal("expected unconfirmed completion")
			}
			if err := worker.st.ResumeSyncJobs("native"); err != nil {
				t.Fatal(err)
			}
			due, err := worker.st.DueSyncJobs("native", time.Now().Unix(), 10)
			if err != nil || len(due) != 0 {
				t.Fatalf("unexpected replay %v %v", due, err)
			}
			if err := worker.process(job); err == nil {
				t.Fatal("stale batch must not be sent again")
			}
			checkQueue(t, worker.st, 0, 0, 1)
			if calls.Load() != 1 {
				t.Fatalf("got %d model requests", calls.Load())
			}
			kinds := syncer.RecentFailureKinds(home)
			key := syncer.FailureTarget{Source: "native", ProjectKey: project.Resolve(filepath.Join(home, "demo")).Key, CursorID: 43, Messages: 1}
			if kinds[key] != tc.kind {
				t.Fatalf("unexpected failure metadata %v", kinds)
			}
		})
	}
}

func TestSyncJobRechecksAuthorizationForEveryRequest(t *testing.T) {
	for _, mode := range []string{"before_first", "parameter_downgrade", "strict_json"} {
		t.Run(mode, func(t *testing.T) {
			var revoked atomic.Bool
			revoked.Store(mode == "before_first")
			var calls atomic.Int32
			worker, job := stagedWorker(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				revoked.Store(true)
				if mode == "parameter_downgrade" {
					http.Error(w, "unsupported parameter temperature", http.StatusBadRequest)
					return
				}
				fmt.Fprint(w, `{"choices":[{"message":{"content":"invalid json"}}]}`)
			})
			worker.authorize = func(group []collector.Message) bool {
				return len(group) == 1 && group[0].AgentID == "codex" && !revoked.Load()
			}
			if err := worker.process(job); err != nil {
				t.Fatal(err)
			}
			want := int32(1)
			if mode == "before_first" {
				want = 0
			}
			if calls.Load() != want {
				t.Fatalf("sent after revocation: %d calls", calls.Load())
			}
			held, err := worker.st.GetSyncJob(job.ID)
			if err != nil || held.RetryAt != -1 || len(worker.failures) != 1 || worker.failures[0].Kind != "authorization_revoked" {
				t.Fatalf("expected paused job: %+v %v %+v", held, err, worker.failures)
			}
		})
	}
}

func TestSyncJobExplicitServiceFailurePreservesRetryBudget(t *testing.T) {
	var calls atomic.Int32
	worker, job := stagedWorker(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		respondOK(w)
	})
	if err := worker.process(job); err == nil {
		t.Fatal("expected a shared service error")
	}
	due, err := worker.st.DueSyncJobs("native", time.Now().Unix(), 10)
	if err != nil || len(due) != 1 || due[0].ID != job.ID || due[0].Failures != 0 {
		t.Fatalf("service failure consumed input retry budget: %+v %v", due, err)
	}
	if err := worker.process(due[0]); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, worker.st, 0, 0, 0)
	if calls.Load() != 2 {
		t.Fatalf("got %d model requests", calls.Load())
	}
}
