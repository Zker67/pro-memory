package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFreshInstallRequiresPerHostHookOptIn(t *testing.T) {
	home := t.TempDir()
	cfg, err := Load(home)
	if err != nil || !cfg.Service.Enabled || !cfg.Injection.Enabled || !cfg.Injection.PromptRecall ||
		!reflect.DeepEqual(cfg.Hosts.Disabled, ValidHosts()) {
		t.Fatalf("unexpected fresh Hook settings: %+v %v", cfg.Hosts, err)
	}
	if _, err := os.Stat(ConfigPath(home)); !os.IsNotExist(err) {
		t.Fatal("loading fresh settings wrote a config", err)
	}
	if err := cfg.SetHostDisabled("claude", false); err != nil {
		t.Fatal(err)
	}
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range ValidHosts() {
		if loaded.IsHostDisabled(host) != (host != "claude") {
			t.Fatalf("unexpected opt-in for %s", host)
		}
	}
}

func TestExistingHookChoicesSurviveUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		disabled  []string
	}{
		{"before hosts", `{"version":1}`, nil},
		{"all enabled", `{"hosts":{"disabled":[]}}`, nil},
		{"selected", `{"hosts":{"disabled":["codex","cursor"]},"injection":{"enabled":false}}`, []string{"codex", "cursor"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(ConfigPath(home), []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				cfg, err := Load(home)
				if err != nil || !reflect.DeepEqual(cfg.Hosts.Disabled, tc.disabled) || cfg.Injection.Enabled != (tc.name != "selected") {
					t.Fatalf("changed existing settings: %+v enabled=%v err=%v", cfg.Hosts, cfg.Injection.Enabled, err)
				}
				if err := Save(home, cfg); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestLegacyConfigDefaultsServiceEnabled(t *testing.T) {
	home := t.TempDir()
	// Simulate an existing config.json saved before service/hosts sections existed.
	legacy := `{"version":1,"injection":{"enabled":true,"prompt_recall":true}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Service.Enabled {
		t.Fatal("expected Service.Enabled to default to true for legacy config")
	}
	if len(cfg.Hosts.Disabled) != 0 {
		t.Fatalf("expected empty Hosts.Disabled, got %v", cfg.Hosts.Disabled)
	}
}

func TestServiceAndDisabledHostsKeys(t *testing.T) {
	cfg := Default()
	if err := cfg.SetKey("service.enabled", "false"); err != nil {
		t.Fatalf("SetKey service.enabled: %v", err)
	}
	if cfg.Service.Enabled {
		t.Fatal("expected Service.Enabled to be false")
	}
	if err := cfg.SetKey("service.enabled", "not-a-bool"); err == nil {
		t.Fatal("expected error for invalid service.enabled")
	}

	if err := cfg.SetKey("hosts.disabled", "cursor, CLAUDE, claude"); err != nil {
		t.Fatalf("SetKey hosts.disabled: %v", err)
	}
	want := []string{"claude", "cursor"}
	if !reflect.DeepEqual(cfg.Hosts.Disabled, want) {
		t.Fatalf("got %v, want %v", cfg.Hosts.Disabled, want)
	}
	if !cfg.IsHostDisabled("claude") || !cfg.IsHostDisabled("CURSOR") || cfg.IsHostDisabled("codex") {
		t.Fatalf("unexpected IsHostDisabled state: %v", cfg.Hosts.Disabled)
	}

	if err := cfg.SetHostDisabled("claude", false); err != nil {
		t.Fatalf("SetHostDisabled false: %v", err)
	}
	if cfg.IsHostDisabled("claude") || !cfg.IsHostDisabled("cursor") {
		t.Fatalf("unexpected Hosts.Disabled after re-enabling claude: %v", cfg.Hosts.Disabled)
	}

	if err := cfg.SetKey("hosts.disabled", "unknown-agent"); err == nil {
		t.Fatal("expected error for unsupported host")
	}
	if err := cfg.SetKey("hosts.disabled", ""); err != nil {
		t.Fatalf("clear hosts.disabled: %v", err)
	}
	if len(cfg.Hosts.Disabled) != 0 {
		t.Fatalf("expected cleared Hosts.Disabled, got %v", cfg.Hosts.Disabled)
	}

	home := t.TempDir()
	cfg.Service.Enabled = false
	_ = cfg.SetHostDisabled("claude", true)
	if err := Save(home, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(home)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if reloaded.Service.Enabled || !reloaded.IsHostDisabled("claude") {
		t.Fatalf("roundtrip mismatch: service=%v disabled=%v", reloaded.Service.Enabled, reloaded.Hosts.Disabled)
	}
	sanitized := reloaded.SanitizedMap(home)
	if _, ok := sanitized["service"]; !ok {
		t.Fatal("SanitizedMap missing service section")
	}
	if _, ok := sanitized["hosts"]; !ok {
		t.Fatal("SanitizedMap missing hosts section")
	}
}
