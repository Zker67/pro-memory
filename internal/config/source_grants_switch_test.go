package config

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAccountSlotSwapPreservesOnlyContinuousCutoffs(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			home, a, b := t.TempDir(), t.TempDir(), t.TempDir()
			ka, kb := SourceGrantID(host, a), SourceGrantID(host, b)
			cfg := Default()
			cfg.Collector.Roots[host] = a
			cfg.Collector.ExtraRoots[host] = []string{b}
			cfg.Collector.Since = map[string]int64{host: 1234, kb: 5678}
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(ConfigPath(home), data, 0600); err != nil {
				t.Fatal(err)
			}
			save := func(primary string, other ...string) {
				t.Helper()
				cfg.Collector.Roots[host] = primary
				cfg.Collector.ExtraRoots[host] = other
				if err := Save(home, cfg); err != nil {
					t.Fatal(err)
				}
				cfg, err = Load(home)
				if err != nil {
					t.Fatal(err)
				}
			}
			if runtime.GOOS == "windows" {
				save(strings.ToUpper(b), strings.ToUpper(a))
			} else {
				save(b, a)
			}
			if cfg.Collector.Roots[host] != b || cfg.Collector.ExtraRoots[host][0] != a || cfg.Collector.Since[ka] != 1234 || cfg.Collector.Since[host] != 5678 {
				t.Fatal("cutoff did not follow original directory", cfg.Collector.Since)
			}
			save(a, b)
			if cfg.Collector.Since[host] != 1234 || cfg.Collector.Since[kb] != 5678 {
				t.Fatal("cutoff lost after swap back", cfg.Collector.Since)
			}
			now := time.Now().Unix()
			save(a)
			save(b, a)
			if cfg.Collector.Since[host] < now || cfg.Collector.Since[ka] != 1234 {
				t.Fatal("revoked account inherited old cutoff", cfg.Collector.Since)
			}
			bCutoff := cfg.Collector.Since[host]
			cfg.Hosts.Disabled = []string{host}
			save(b, a)
			cfg.Hosts.Disabled = nil
			save(a, b)
			if cfg.Collector.Since[host] != 1234 || cfg.Collector.Since[kb] != bCutoff {
				t.Fatal("Hook toggles changed directory cutoffs", cfg.Collector.Since)
			}
		})
	}
}

func TestAccountQueueGrantResolution(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	ka, kb := SourceGrantID("claude", a), SourceGrantID("claude", b)
	roots := map[string]string{"claude": b, ka: a}
	for _, tc := range []struct{ from, dir, want string }{
		{"claude", a, ka}, {kb, b, "claude"}, {ka, a, ka}, {"claude", b, "claude"},
		{kb, a, ""}, {ka, b, ""}, {"antigravity", a, ""}, {"claude@wrong", a, ""}, {"claude", "", ""},
	} {
		if key, ok := ResolveSourceGrant(roots, tc.from, tc.dir); key != tc.want || ok != (tc.want != "") {
			t.Fatal(tc, key, ok)
		}
	}
}
