package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCollectorMigrationDoesNotGrantFilesystemAccess(t *testing.T) {
	for _, mode := range []string{"auto", "hook", "wake"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			p := ConfigPath(home)
			raw := fmt.Sprintf(`{"collector":{"mode":"%s","wake_db_path":"never-read"},"sync":{"idle_grace_seconds":77}}`, mode)
			if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(home)
			if err != nil {
				t.Fatal(err)
			}
			want := "native"
			if mode == "hook" {
				want = "off"
			}
			if cfg.Collector.Mode != want || cfg.Collector.MigrationHint() == "" || len(cfg.Collector.ActiveRoots()) != 0 || cfg.Sync.IdleGraceSeconds != 77 {
				t.Fatalf("invalid migration %+v", cfg.Collector)
			}
			if _, err := os.Stat(p + ".pre-native.bak"); !os.IsNotExist(err) {
				t.Fatal("load must be read-only")
			}
			if err := Save(home, cfg); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(p + ".pre-native.bak")
			if err != nil || string(original) != raw {
				t.Fatalf("backup %v", err)
			}
			current, err := os.ReadFile(p)
			if err != nil || strings.Contains(string(current), "never-read") || strings.Contains(string(current), "wake_db_path") {
				t.Fatal("legacy fields survived migration")
			}
			cfg, err = Load(home)
			if err != nil || cfg.Collector.MigrationHint() != "" {
				t.Fatal("migration did not settle")
			}
		})
	}
}

func TestMigrationPreservesBothRestoredAndOriginalConfigs(t *testing.T) {
	home := t.TempDir()
	p := ConfigPath(home)
	for _, old := range []string{`{"collector":{"mode":"auto"}}`, `{"collector":{"wake_db_path":"ignored"}}`} {
		if err := os.WriteFile(p, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(home)
		if err != nil || cfg.Collector.MigrationHint() == "" {
			t.Fatalf("missing migration hint: %v", err)
		}
		if err := Save(home, cfg); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(p + ".pre-native*.bak")
	if err != nil || len(files) != 2 {
		t.Fatalf("expected both backups, got %v, %v", files, err)
	}
	if data, err := os.ReadFile(p + ".pre-native.bak"); err != nil || string(data) != `{"collector":{"mode":"auto"}}` {
		t.Fatalf("first backup must stay intact: %v", err)
	}
}

func TestNativeRootGrants(t *testing.T) {
	cfg := Default()
	root := t.TempDir()
	for _, pair := range [][2]string{{"collector.root.unknown", root}, {"collector.root.codex", "relative"}, {"collector.root.codex", filepath.VolumeName(root) + string(os.PathSeparator)}, {"collector.mode", "auto"}, {"collector.mode", "hook"}, {"collector.mode", "wake"}, {"collector.wake_db_path", root}, {"collector.history", "x"}} {
		if err := cfg.SetKey(pair[0], pair[1]); err == nil {
			t.Fatalf("accepted invalid %v", pair)
		}
	}
	if len(cfg.Collector.ActiveRoots()) != 0 {
		t.Fatal("default must be unprivileged")
	}
	for _, host := range ValidHosts() {
		if err := cfg.SetKey("collector.root."+host, filepath.Join(root, host)); err != nil {
			t.Fatal(err)
		}
	}
	if err := cfg.SetKey("hosts.disabled", "CODEX"); err != nil {
		t.Fatal(err)
	}
	active := cfg.Collector.ActiveRoots()
	if !cfg.IsHostDisabled("codex") || len(active) != len(ValidHosts()) || active["codex"] != filepath.Join(root, "codex") {
		t.Fatalf("disabling a Hook changed history grants %v", active)
	}
	delete(active, "claude")
	if cfg.Collector.ActiveRoots()["claude"] == "" {
		t.Fatal("mutated shared state")
	}
	if err := cfg.SetKey("collector.root.claude", ""); err != nil || cfg.Collector.ActiveRoots()["claude"] != "" {
		t.Fatal("revocation failed")
	}
	if err := cfg.SetKey("collector.mode", "off"); err != nil || len(cfg.Collector.ActiveRoots()) != 0 {
		t.Fatal("off mode still active")
	}
}

func TestNativeReenableDoesNotReplayHistory(t *testing.T) {
	for _, pair := range [][3]string{{"collector.mode", "off", "native"}, {"service.enabled", "false", "true"}, {"hosts.disabled", "codex", ""}, {"collector.root.codex", "", t.TempDir()}} {
		t.Run(pair[0], func(t *testing.T) {
			home := t.TempDir()
			cfg := Default()
			save := func() {
				t.Helper()
				if err := Save(home, cfg); err != nil {
					t.Fatal(err)
				}
				var err error
				cfg, err = Load(home)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := cfg.SetKey("collector.root.codex", t.TempDir()); err != nil {
				t.Fatal(err)
			}
			if err := cfg.SetKey("collector.history", "true"); err != nil {
				t.Fatal(err)
			}
			save()
			if cfg.Collector.Since["codex"] != 0 {
				t.Fatal("explicit history missed")
			}
			if err := cfg.SetKey(pair[0], pair[1]); err != nil {
				t.Fatal(err)
			}
			save()
			before := time.Now().Unix()
			if err := cfg.SetKey(pair[0], pair[2]); err != nil {
				t.Fatal(err)
			}
			save()
			if pair[0] == "hosts.disabled" {
				if cfg.Collector.Since["codex"] != 0 {
					t.Fatal("toggling a Hook reset the history cutoff")
				}
			} else if cfg.Collector.Since["codex"] < before {
				t.Fatal("resume must exclude old history")
			}
		})
	}
}

func TestNativeNoReplayByDefault(t *testing.T) {
	home := t.TempDir()
	cfg := Default()
	grant := time.Now().Unix()
	if err := cfg.SetKey("collector.root.codex", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(home)
	if err != nil || loaded.Collector.Since["codex"] < grant {
		t.Fatal("first grant did not exclude existing history")
	}
	cfg.Collector.History = true
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(home)
	if err != nil || loaded.Collector.Since["codex"] != reloaded.Collector.Since["codex"] {
		t.Fatal("saving unrelated settings must not reset progress")
	}
}

func TestWindowsSourceCaseKeepsOriginalGrant(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows authorization spelling")
	}
	home, dir := t.TempDir(), t.TempDir()
	cfg := Default()
	cfg.Collector.Roots["hermes"] = dir
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	since := cfg.Collector.Since["hermes"]
	if err := cfg.SetKey("collector.root.hermes", strings.ToUpper(dir)); err != nil {
		t.Fatal(err)
	}
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home)
	if err != nil || got.Collector.Roots["hermes"] != dir || got.Collector.Since["hermes"] != since {
		t.Fatal("case change reset grant", err)
	}
}
