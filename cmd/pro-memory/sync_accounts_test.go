package main

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestAccountSwapPreservesPendingAndClaimedMessages(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		for _, state := range []string{"pending", "queued"} {
			t.Run(host+"/"+state, func(t *testing.T) {
				var first, second atomic.Int32
				home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
					data, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					first.Add(int32(strings.Count(string(data), "accountmarkerone")))
					second.Add(int32(strings.Count(string(data), "accountmarkertwo")))
					respondOK(w)
				})
				base := testutil.TempProject(t)
				a, b := filepath.Join(base, "one"), filepath.Join(base, "two")
				// syncFixture has already authorized a Claude primary. Replacing
				// it here would intentionally disable historical extraction.
				if host == "claude" {
					a = cfg.Collector.Roots[host]
				}
				at := time.Now().Unix() - 120
				for root, tag := range map[string]string{a: "accountmarkerone", b: "accountmarkertwo"} {
					if host == "claude" && root == a {
						root = filepath.Join(a, "project")
					}
					if err := clients.Write(root, host, base, "Use deployment plan "+tag+" for the next release.", "The plan is now recorded.", at); err != nil {
						t.Fatal(err)
					}
				}
				save := func(primary, other string) {
					t.Helper()
					cfg.Collector.Roots = map[string]string{host: primary}
					cfg.Collector.ExtraRoots[host] = []string{other}
					if err := config.Save(home, cfg); err != nil {
						t.Fatal(err)
					}
					var err error
					cfg, err = config.Load(home)
					if err != nil {
						t.Fatal(err)
					}
					if r, err := native.Scan(t.Context(), st, cfg, nil); err != nil || r.Errors != 0 {
						t.Fatal(r, err)
					}
				}
				save(a, b)
				if n, err := st.NativePendingFor(cfg.Collector.ActiveRoots()); err != nil || n != 4 {
					t.Fatal("fixture did not stage four initial messages", n, err)
				}
				if state == "queued" {
					in := syncInputs{st: st, cfg: cfg, limit: 20}
					batch, err := in.next(1, false)
					if err != nil || len(batch.jobs) == 0 {
						t.Fatal("no job staged", err)
					}
				}
				save(b, a)
				roots := cfg.Collector.ActiveRoots()
				if state == "queued" {
					jobs, err := st.ListSyncJobsFor(roots, 20)
					if err != nil || len(jobs) == 0 || jobs[0].Hidden {
						t.Fatal("same directories no longer visible", jobs, err)
					}
					if n, err := st.NativePendingFor(roots); err != nil || n != 0 {
						t.Fatal("staged turns replayed", n, err)
					}
				} else if n, err := st.NativePendingFor(roots); err != nil || n != 4 {
					t.Fatal("lost pending turns", n, err)
				}
				for range 2 {
					if err := cmdSync(home, cfg, []string{"--no-scan"}); err != nil {
						t.Fatal(err)
					}
				}
				save(a, b)
				if err := cmdSync(home, cfg, []string{"--no-scan"}); err != nil {
					t.Fatal(err)
				}
				if first.Load() != 1 || second.Load() != 1 {
					t.Fatal("unexpected requests per account", first.Load(), second.Load())
				}
			})
		}
	}
}

func TestStagedAccountDoesNotFollowAnotherClientOrDisabledGrant(t *testing.T) {
	for _, mode := range []string{"other-client", "hook-disabled", "replaced", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); respondOK(w) })
			queueNativeMessage(t, home, cfg, "claude", "demo", "s", "user", "Never dispatch this revoked sample to another account.")
			in := syncInputs{st: st, cfg: cfg, limit: 20}
			if batch, err := in.next(1, false); err != nil || len(batch.jobs) != 1 {
				t.Fatal(batch, err)
			}
			dir := cfg.Collector.Roots["claude"]
			cfg.Collector.Roots["claude"] = t.TempDir()
			switch mode {
			case "other-client":
				cfg.Collector.ExtraRoots["antigravity"] = []string{dir}
			case "hook-disabled":
				cfg.Collector.ExtraRoots["claude"] = []string{dir}
				cfg.Hosts.Disabled = []string{"claude"}
			case "revoked":
				delete(cfg.Collector.Roots, "claude")
			}
			if err := config.Save(home, cfg); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(home)
			if err != nil {
				t.Fatal(err)
			}
			jobs, err := st.ListSyncJobsFor(cfg.Collector.ActiveRoots(), 10)
			allowed := mode == "hook-disabled"
			if err != nil || len(jobs) != 1 || jobs[0].Hidden == allowed {
				t.Fatal("preview did not follow its history grant", jobs, err)
			}
			if err := cmdSync(home, cfg, []string{"--no-scan"}); err != nil {
				t.Fatal(err)
			}
			if allowed && calls.Load() != 1 || !allowed && calls.Load() != 0 {
				t.Fatal("dispatch did not follow its history grant", calls.Load())
			}
		})
	}
}

func TestLegacyJobUsesHistoryGrantIndependentOfHook(t *testing.T) {
	for _, source := range []string{"wake", "hook-queue"} {
		t.Run(source, func(t *testing.T) {
			var calls atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				respondOK(w)
			})
			msg := collector.Message{Source: source, CursorID: 49, AgentID: "claude", SessionKey: "legacy",
				Project: project.Resolve(testutil.TempProject(t)), Role: "user", Text: "Keep release artifacts for two weeks."}
			jobs, err := projectJobs([]collector.Message{msg})
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) {
				t.Helper()
				if err := config.Save(home, cfg); err != nil {
					t.Fatal(err)
				}
				loaded, err := config.Load(home)
				if err != nil {
					t.Fatal(err)
				}
				if err := cmdSync(home, loaded, args); err != nil {
					t.Fatal(err)
				}
			}
			paused := func() {
				t.Helper()
				kept, err := st.ListSyncJobs(10)
				if err != nil || len(kept) != 1 || kept[0].ID != jobs[0].ID || !kept[0].Paused || calls.Load() != 0 {
					t.Fatal("legacy input must remain paused", kept, err, calls.Load())
				}
			}
			root := cfg.Collector.Roots["claude"]
			delete(cfg.Collector.Roots, "claude")
			run("--no-scan")
			paused()
			cfg.Collector.Roots["claude"] = root
			cfg.Collector.ExtraRoots["claude"] = []string{t.TempDir()}
			run("--retry-failed")
			paused()
			delete(cfg.Collector.ExtraRoots, "claude")
			cfg.Hosts.Disabled = []string{"claude"}
			run("--retry-failed")
			run("--no-scan")
			if kept, err := st.ListSyncJobs(10); err != nil || len(kept) != 0 || calls.Load() != 1 {
				t.Fatal("legacy job should be recovered exactly once", kept, err, calls.Load())
			}
		})
	}
}
