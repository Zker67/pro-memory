package main

import (
	"github.com/Zker67/pro-memory/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestSetupInitialSourcesAndExistingChoices(t *testing.T) {
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateDiscoveryEnvironment(t, profile)
	for _, key := range []string{"OPENCODE_DB", "KILO_DB", "WORKBUDDY_CONFIG_DIR", "MIMOCODE_HOME"} {
		t.Setenv(key, "")
	}
	for _, rel := range []string{".codex/sessions/chat.jsonl", ".claude/projects/test/chat.jsonl"} {
		p := filepath.Join(profile, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("PRO_MEMORY_HOME", home)
	load := func() config.Config {
		t.Helper()
		c, err := config.Load(home)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	setup := func(args ...string) config.Config {
		t.Helper()
		if err := cmdSetup(home, load(), args); err != nil {
			t.Fatal(err)
		}
		return load()
	}
	c := setup("--provider", "none")
	for _, id := range []string{"codex", "claude"} {
		if !c.IsHostDisabled(id) || c.Collector.ExtractRoots()[id] == "" || c.Collector.Since[id] == 0 || c.Collector.History {
			t.Fatalf("unexpected initial state for %s", id)
		}
	}
	if err := c.SetHostDisabled("codex", false); err != nil {
		t.Fatal(err)
	}
	if err := c.SetKey("collector.root.claude", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SetKey("collector.extract.codex", "false"); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(home, c); err != nil {
		t.Fatal(err)
	}
	c = setup()
	if c.IsHostDisabled("codex") || c.Collector.ActiveRoots()["codex"] == "" || len(c.Collector.ExtractRoots()) != 0 || c.Collector.ActiveRoots()["claude"] != "" {
		t.Fatal("setup overrode an existing choice")
	}
	c = setup("--enable-local-sources")
	if !c.IsHostDisabled("claude") || c.Collector.ExtractRoots()["claude"] == "" || c.Collector.ExtractEnabled("codex") {
		t.Fatal("explicit discovery overrode a toggle")
	}
}
