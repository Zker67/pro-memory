package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestFolderRuleFiltersPendingAndRetryWithinOneRepository(t *testing.T) {
	for _, state := range []string{"pending", "retry"} {
		t.Run(state, func(t *testing.T) {
			var calls atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || strings.Contains(string(raw), "privatemarker") || !strings.Contains(string(raw), "publicmarker") {
					t.Errorf("worker included restricted input or lost an eligible sibling: %v", err)
				}
				calls.Add(1)
				respondOK(w)
			})
			parent := testutil.ProjectDir(t, filepath.Join(home, "app"))
			games := filepath.Join(parent, "games")
			child := filepath.Join(games, "puzzle")
			if err := os.MkdirAll(child, 0700); err != nil {
				t.Fatal(err)
			}
			message := func(id, session, cwd, body string) store.NativeMessage {
				return store.NativeMessage{UID: id, MessageID: id, Host: "codex", Root: cfg.Collector.Roots["codex"], Session: session, CWD: cwd, Role: "user", Body: body, Status: "pending", TS: time.Now().Unix() - 120}
			}
			rows := []store.NativeMessage{
				message("a", "one", child, "Remember privatemarker for this game only."),
				message("b", "two", parent, "Remember publicmarker for future releases."),
			}
			if state == "retry" {
				// Normalization advances the cursor beyond the restricted turn.
				rows = append(rows, message("c", "one", parent, "Include a second turn in the same session."))
			}
			_, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: "sample", Stamp: "1"}, rows)
			if err != nil {
				t.Fatal(err)
			}
			if state == "retry" {
				batch, err := (syncInputs{st: st, cfg: cfg, limit: 20}).next(1, false)
				if err != nil || len(batch.jobs) != 1 {
					t.Fatal("expected one mixed job", err, len(batch.jobs))
				}
				if err := st.FailSyncJob(batch.jobs[0].ID, -1); err != nil {
					t.Fatal(err)
				}
			}
			cfg.FolderRules = []config.FolderRule{{Path: games, Mode: "history", Recursive: true}}
			if err := config.Save(home, cfg); err != nil {
				t.Fatal(err)
			}
			cfg, err = config.Load(home)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"--no-scan", "--limit", "1"}
			if state == "retry" {
				jobs, err := st.ListSyncJobs(20)
				if err != nil || len(jobs) != 1 || !jobs[0].Hidden {
					t.Fatal("mixed preview should be hidden", err, jobs)
				}
				args = append(args, "--retry-failed")
			} else {
				roots := cfg.Collector.ExtractRoots()
				stats, err := st.StatsForConfig("", cfg)
				if err != nil || stats.PendingQueue != 1 {
					t.Fatal("eligible backlog", stats.PendingQueue, err)
				}
				count, err := st.NativePendingFor(roots, cfg.FolderRules...)
				if err != nil || count != 1 {
					t.Fatal("eligible count", count, err)
				}
				preview, err := st.ListNativePendingFor(roots, 10, cfg.FolderRules...)
				if err != nil || len(preview) != 1 || !strings.Contains(preview[0].Text, "publicmarker") {
					t.Fatal("eligible preview", preview, err)
				}
			}
			if err := cmdSync(home, cfg, args); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatalf("expected one eligible dispatch, got %d", calls.Load())
			}
		})
	}
}
