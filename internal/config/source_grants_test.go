package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAccountUpgradeKeepsExistingPrimaryAndCutoff(t *testing.T) {
	home, main, extra := t.TempDir(), t.TempDir(), t.TempDir()
	legacy := fmt.Sprintf(`{"collector":{"mode":"native","roots":{"claude":%q},"since":{"claude":1234}}}`, main)
	if err := os.WriteFile(ConfigPath(home), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil || len(cfg.Collector.ActiveRoots()) != 1 || cfg.Collector.Roots["claude"] != main {
		t.Fatal(cfg.Collector, err)
	}
	if err := cfg.SetKey("collector.extra_roots.claude", ExtraRootsValue([]string{extra})); err != nil {
		t.Fatal(err)
	}
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home)
	if err != nil || got.Collector.Since["claude"] != 1234 || got.Collector.Roots["claude"] != main ||
		got.Collector.Since[SourceGrantID("claude", extra)] == 0 || len(got.Collector.ActiveRoots()) != 2 {
		t.Fatal(got.Collector, err)
	}
}

func TestAccountGrantLifetimes(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			home, main, left, right := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			l, r := SourceGrantID(host, left), SourceGrantID(host, right)
			cfg := Default()
			cfg.Collector.Roots[host] = main
			cfg.Collector.History = true
			save := func(dirs ...string) {
				t.Helper()
				if err := cfg.SetKey("collector.extra_roots."+host, ExtraRootsValue(dirs)); err != nil {
					t.Fatal(err)
				}
				if err := Save(home, cfg); err != nil {
					t.Fatal(err)
				}
				var err error
				cfg, err = Load(home)
				if err != nil {
					t.Fatal(err)
				}
			}
			save(left, right)
			roots := cfg.Collector.ActiveRoots()
			keys := GrantKeys(roots, host)
			if len(keys) != 3 || keys[0] != host || roots[l] != left || roots[r] != right || SourceBase(l) != host || !slices.Equal(GrantKeys(roots, r), []string{r}) {
				t.Fatal(roots, keys)
			}
			cfg.Hosts.Disabled = []string{strings.ToUpper(host)}
			if !cfg.IsHostDisabled(host) || !slices.Equal(GrantKeys(cfg.Collector.ActiveRoots(), host), keys) {
				t.Fatal("Hook setting changed account grants")
			}
			cfg.Hosts.Disabled = nil
			copy := cfg.Clone()
			copy.Collector.ExtraRoots[host][0] = main
			if cfg.Collector.ExtraRoots[host][0] != left {
				t.Fatal("aliased permission list")
			}
			save(right, left)
			if runtime.GOOS == "windows" {
				save(strings.ToUpper(right), left)
				if cfg.Collector.ExtraRoots[host][0] != right {
					t.Fatal("lost original path spelling")
				}
			}
			if !slices.Equal(GrantKeys(cfg.Collector.ActiveRoots(), ""), keys) || len(cfg.Collector.Since) != 0 {
				t.Fatal("reordering reset grant", cfg.Collector.Since)
			}
			now := time.Now().Unix()
			delete(cfg.Collector.Roots, host)
			save(right)
			if cfg.Collector.Since[l] < now || cfg.Collector.Since[r] != 0 || !slices.Equal(GrantKeys(cfg.Collector.ActiveRoots(), host), []string{r}) {
				t.Fatal("wrong account revoked", cfg.Collector)
			}
			save(left, right, main)
			if cfg.Collector.Since[l] < now || cfg.Collector.Since[SourceGrantID(host, main)] < now || cfg.Collector.Since[r] != 0 {
				t.Fatal("re-grant replay or sibling reset", cfg.Collector.Since)
			}
			cfg.Hosts.Disabled = []string{host}
			save(left, right)
			if !cfg.IsHostDisabled(host) || cfg.IsHostDisabled(l) || cfg.IsHostDisabled(r) || len(cfg.Collector.ActiveRoots()) != 2 {
				t.Fatal("account grants and Hook settings are not independent")
			}
			cfg.Hosts.Disabled = nil
			save(left, right)
			if cfg.Collector.Since[r] != 0 {
				t.Fatal("Hook toggles introduced a gap in an active account")
			}
		})
	}
}

func TestAccountGrantValidation(t *testing.T) {
	home, main, extra := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := Default()
	cfg.Collector.Roots["claude"] = main
	key := "collector.extra_roots.claude"
	file := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"null", "relative", "[1]", ExtraRootsValue([]string{"relative"}), ExtraRootsValue([]string{extra, extra}), ExtraRootsValue([]string{extra, filepath.Join(extra, "nested")})} {
		if err := cfg.SetKey(key, invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	if err := cfg.SetKey("collector.extra_roots.codex", ExtraRootsValue([]string{extra})); err == nil {
		t.Fatal("unsupported account host")
	}
	if len(cfg.Collector.ExtraRoots) > 0 {
		t.Fatal("invalid edit mutated grants")
	}
	for _, invalid := range []string{main, filepath.Join(main, "nested"), home, filepath.Join(home, "data"), file} {
		cfg.Collector.ExtraRoots["claude"] = []string{invalid}
		if err := Save(home, cfg); err == nil {
			t.Errorf("saved invalid %q", invalid)
		}
	}
	if _, err := os.Stat(ConfigPath(home)); !os.IsNotExist(err) {
		t.Fatal("rejected config was persisted")
	}
	cfg.Collector.ExtraRoots["claude"] = []string{extra}
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home)
	if err != nil || got.Collector.Since[SourceGrantID("claude", extra)] == 0 {
		t.Fatal("new account replayed history by default", err)
	}
}
