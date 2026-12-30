package native_test

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestDelayedNativeActivation(t *testing.T) {
	for _, mode := range []string{"auto", "wake", "hook"} {
		for _, history := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/history=%v", mode, history), func(t *testing.T) {
				f := newScanFixture(t)
				raw := fmt.Sprintf(`{"service":{"enabled":true},"collector":{"mode":%q}}`, mode)
				if err := os.WriteFile(config.ConfigPath(f.home), []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
				if err := f.st.SetWatermark("native_cutover", fmt.Sprint(f.ts)); err != nil {
					t.Fatal(err)
				}
				cfg, err := config.Load(f.home)
				if err != nil || len(cfg.Collector.ActiveRoots()) != 0 || cfg.Collector.MigrationHint() == "" {
					t.Fatal("loading legacy config must not grant any directories", err)
				}
				f.cfg = cfg
				prefix := f.head("migration") + turn("before", "user", "before", f.ts-1) +
					turn("boundary", "user", "boundary", f.ts) + turn("gap", "user", "gap", f.ts+1)
				writeScanFile(t, f.path, prefix)
				if report := f.scan(t); report.Added != 0 {
					t.Fatal("read without activation")
				}
				f.cfg.Collector.Mode = "native"
				f.cfg.Collector.Roots["codex"] = f.root
				f.cfg.Collector.History = history
				f.save(t)
				if report := f.scan(t); report.Added != 3 {
					t.Fatalf("missing historical messages: %+v", report)
				}
				var want []string
				if history {
					want = append(want, "gap")
				}
				f.check(t, want...)
				writeScanFile(t, f.path, prefix+turn("new", "user", "new", time.Now().Unix()))
				if report := f.scan(t); report.Added != 1 {
					t.Fatalf("activation replayed history: %+v", report)
				}
				batch := f.check(t, append(want, "new")...)
				if err := f.st.StageNativeJobs(nil, batch); err != nil {
					t.Fatal(err)
				}
				f.cfg.Collector.History = true
				f.save(t)
				if report := f.scan(t); report.Added != 0 {
					t.Fatal("changing history later must not replay the gap")
				}
				f.check(t)
			})
		}
	}
}
