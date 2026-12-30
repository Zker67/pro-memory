package main

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestFreshSetupRequiresPerHostHookOptIn(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	check := func(enabled string) {
		t.Helper()
		cfg, err := config.Load(home)
		if err != nil || !cfg.Injection.Enabled || !cfg.Injection.PromptRecall {
			t.Fatal("setup unexpectedly disabled injection globally", err)
		}
		for _, host := range config.ValidHosts() {
			if cfg.IsHostDisabled(host) != (host != enabled) {
				t.Fatal("unexpected Hook opt-in", host, enabled)
			}
		}
	}
	setup := []string{"setup", "--collector", "off", "--provider", "none"}
	if err := run(setup); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := run([]string{"hooks", "enable", "--host", "codex"}); err != nil {
		t.Fatal(err)
	}
	check("codex")
	if err := run(setup); err != nil {
		t.Fatal(err)
	}
	check("codex")
}

func TestSavedExtractionTogglePreservesPendingAndStaged(t *testing.T) {
	for _, state := range []string{"pending", "staged", "stale worker"} {
		t.Run(state, func(t *testing.T) {
			var calls atomic.Int32
			home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				respondOK(w)
			})
			queueNativeMessage(t, home, cfg, "claude", "demo", "s", "user", "Keep the original release checklist in memory.")
			if state != "pending" {
				in := syncInputs{st: st, cfg: cfg, limit: 20}
				if batch, err := in.next(1, false); err != nil || len(batch.jobs) != 1 {
					t.Fatal("cannot stage test job", batch, err)
				}
			}
			toggle := func(value string) config.Config {
				t.Helper()
				if err := runConfigSetForTest(home, "collector.extract.claude", value); err != nil {
					t.Fatal(err)
				}
				live, err := config.Load(home)
				if err != nil || live.Collector.ExtractEnabled("claude") != (value == "true") {
					t.Fatal("toggle not saved", err)
				}
				return live
			}
			paused := toggle("false")
			if state == "stale worker" {
				paused = cfg
			}
			if err := cmdSync(home, paused, []string{"--no-scan"}); err != nil || calls.Load() != 0 {
				t.Fatal("paused client reached consolidation", calls.Load(), err)
			}
			if state == "pending" {
				if count, err := st.NativePendingFor(cfg.Collector.ActiveRoots()); err != nil || count != 1 {
					t.Fatal("pre-pause input was lost", count, err)
				}
			} else if jobs, err := st.ListSyncJobs(10); err != nil || len(jobs) != 1 || !jobs[0].Paused {
				t.Fatal("staged input was not held", jobs, err)
			}
			live := toggle("true")
			if err := cmdSync(home, live, []string{"--retry-failed"}); err != nil || calls.Load() != 1 {
				t.Fatal("expected one recovery of pre-pause input", calls.Load(), err)
			}
		})
	}
}

func runConfigSetForTest(home, key, value string) error {
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	return cmdConfig(home, cfg, []string{"set", key, value})
}
