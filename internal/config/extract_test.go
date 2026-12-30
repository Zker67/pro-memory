package config

import (
	"maps"
	"slices"
	"testing"
	"time"
)

func TestSavedExtractionPolicyFollowsAllClientAccounts(t *testing.T) {
	home, primary, extra := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := Default()
	cfg.Collector.History = true
	cfg.Collector.Roots = map[string]string{"claude": primary, "cursor": t.TempDir(), "cursor_ide": t.TempDir()}
	cfg.Collector.ExtraRoots["claude"] = []string{extra}
	cfg.Hosts.Disabled = []string{"claude"}
	save := func() {
		t.Helper()
		if err := Save(home, cfg); err != nil {
			t.Fatal(err)
		}
		var err error
		if cfg, err = Load(home); err != nil {
			t.Fatal(err)
		}
	}
	save()
	readable := cfg.Collector.ActiveRoots()
	if !maps.Equal(cfg.Collector.ExtractRoots(), readable) || len(readable) != 4 || len(cfg.Collector.Since) != 0 {
		t.Fatal("default extraction changed history permissions")
	}
	before := time.Now().Unix()
	for _, host := range []string{"claude", "cursor", "CLAUDE"} {
		if err := cfg.SetKey("collector.extract."+host, "false"); err != nil {
			t.Fatal(err)
		}
	}
	save()
	c := cfg.Collector
	if !slices.Equal(c.ExtractDisabled, []string{"claude", "cursor"}) || !maps.Equal(c.ActiveRoots(), readable) ||
		!maps.Equal(c.ExtractRoots(), map[string]string{"cursor_ide": readable["cursor_ide"]}) {
		t.Fatal("browse-only setting changed another client", c)
	}
	for _, key := range []string{"claude", SourceGrantID("claude", extra), "cursor"} {
		if c.ExtractEnabled(key) || c.Since[key] < before {
			t.Fatal("account was not paused", key, c.Since)
		}
	}
	clone := cfg.Clone()
	clone.Collector.ExtractDisabled[0] = "cursor_ide"
	if cfg.Collector.ExtractEnabled("claude") {
		t.Fatal("shared mutable extraction settings")
	}
	// A simultaneous account swap must not carry pre-pause permissions.
	cfg.Collector.Roots["claude"] = extra
	cfg.Collector.ExtraRoots["claude"] = []string{primary}
	if err := cfg.SetKey("collector.extract.claude", "true"); err != nil {
		t.Fatal(err)
	}
	resume := time.Now().Unix()
	save()
	for _, key := range []string{"claude", SourceGrantID("claude", primary)} {
		if !cfg.Collector.ExtractEnabled(key) || cfg.Collector.Since[key] <= resume {
			t.Fatal("resume would submit turns from the disabled interval", key, cfg.Collector.Since)
		}
	}
	if !cfg.IsHostDisabled("claude") || cfg.Collector.Since["cursor"] != c.Since["cursor"] ||
		cfg.Collector.Since["cursor_ide"] != 0 || cfg.Collector.ExtractEnabled("cursor") {
		t.Fatal("resume changed Hook settings or an unrelated cutoff")
	}
}

func TestExtractionKeyDoesNotGrantHistory(t *testing.T) {
	cfg := Default()
	for _, pair := range [][2]string{{"unknown", "false"}, {"codex", "maybe"}, {"codex@a", "true"}, {"", "false"}} {
		if err := cfg.SetKey("collector.extract."+pair[0], pair[1]); err == nil {
			t.Fatal("invalid extraction setting accepted", pair)
		}
	}
	for _, host := range SourceIDs() {
		for _, value := range []string{"false", "true"} {
			if err := cfg.SetKey("collector.extract."+host, value); err != nil || cfg.Collector.ExtractEnabled(host) != (value == "true") {
				t.Fatal(host, value, err)
			}
		}
	}
	if len(cfg.Collector.ActiveRoots()) != 0 || len(cfg.Collector.ExtractRoots()) != 0 {
		t.Fatal("extraction key created a source grant")
	}
}
