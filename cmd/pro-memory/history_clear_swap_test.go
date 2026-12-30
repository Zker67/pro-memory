package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestLocalHistoryClearGrantSwap(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		for _, direction := range []string{"primary-to-extra", "extra-to-primary"} {
			t.Run(host+"/"+direction, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv(config.EnvHome, home)
				ctx := t.Context()
				st, err := store.Open(home, config.StateDBPath(home))
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				project := filepath.Join(home, "studio")
				if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
				a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
				at := time.Now().Unix() - 2*86400
				for _, root := range []string{a, b} {
					if err := clients.Write(root, host, project, "same question", "same answer", at); err != nil {
						t.Fatal(err)
					}
				}
				cfg := config.Default()
				cfg.LLM.Provider = "none"
				cfg.Sync.AutoTrigger = false
				configure := func(primary, extra string, age int) map[string]string {
					cfg.Collector.Roots = map[string]string{}
					cfg.Collector.ExtraRoots = map[string][]string{}
					cfg.Collector.Since = map[string]int64{}
					cfg.Collector.History = true
					cfg.Collector.MaxMessageAgeDays = age
					if primary != "" {
						cfg.Collector.Roots[host] = primary
					}
					if extra != "" {
						cfg.Collector.ExtraRoots[host] = []string{extra}
					}
					if err := config.Save(home, cfg); err != nil {
						t.Fatal(err)
					}
					cfg, err = config.Load(home)
					if err != nil {
						t.Fatal(err)
					}
					return cfg.Collector.ActiveRoots()
				}
				scan := func(want int) {
					t.Helper()
					r, err := native.Scan(ctx, st, cfg, nil)
					if err != nil || r.Errors != 0 || r.Added != want {
						t.Fatal("unexpected scan", err, r, want)
					}
				}
				primary, extra := "", ""
				if direction == "primary-to-extra" {
					primary = a
				} else {
					extra = a
				}
				roots := configure(primary, extra, 1)
				scan(2)
				plan, err := st.PreviewHistoryClear(ctx, roots, host)
				if err != nil || plan.Messages != 2 {
					t.Fatal(err, plan)
				}
				if _, err := st.ClearHistory(ctx, roots, host, plan.Token); err != nil {
					t.Fatal(err)
				}
				if primary == a {
					roots = configure(b, a, 0)
				} else {
					roots = configure(a, b, 0)
				}
				scan(2)
				scan(0)
				batch, err := st.NativeBatch(roots, 30, 0)
				if err != nil {
					t.Fatal(err)
				}
				for _, msg := range batch {
					if msg.Root != b {
						t.Fatal("cleared turn pending", msg)
					}
				}
				page, err := st.History(ctx, roots, store.HistoryFilter{})
				if err != nil || page.Total != 1 || roots[page.Threads[0].Host] != b || page.Threads[0].Count != 2 {
					t.Fatal("expected only B visible", err, page)
				}
				pending := len(batch)
				path := filepath.Join(a, "sample-claude.jsonl")
				row := map[string]any{"id": "new", "uuid": "new", "type": "user", "sessionId": "sample-claude", "cwd": project, "timestamp": time.Unix(at+4, 0).UTC().Format(time.RFC3339), "message": map[string]string{"role": "user", "content": "new-tail"}}
				if host == "antigravity" {
					path = filepath.Join(a, "brain", "sample-antigravity", ".system_generated", "logs", "transcript.jsonl")
					row = map[string]any{"type": "USER_INPUT", "step_index": 3, "created_at": at + 4, "content": "<USER_REQUEST>new-tail</USER_REQUEST>"}
				}
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				err = json.NewEncoder(f).Encode(row)
				if closeErr := f.Close(); err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
				scan(1)
				scan(0)
				batch, err = st.NativeBatch(roots, 30, 0)
				if err != nil || len(batch) != pending+1 || batch[pending].Root != a || batch[pending].Body != "new-tail" {
					t.Fatal("expected new tail only from A", err, batch)
				}
			})
		}
	}
}
