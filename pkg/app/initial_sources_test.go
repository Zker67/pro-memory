package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopInitialSourcesOnce(t *testing.T) {
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(k, profile)
	}
	for _, k := range []string{"CODEX_HOME", "GEMINI_CLI_HOME", "CLAUDE_CONFIG_DIR", "HERMES_HOME", "OPENCODE_DB", "KILO_DB", "MIMOCODE_HOME", "OPENCLAW_STATE_DIR", "WORKBUDDY_CONFIG_DIR", "CODEBUDDY_CONFIG_DIR", "QODER_CONFIG_DIR", "KIMI_CODE_HOME", "ZCODE_STORAGE_DIR"} {
		t.Setenv(k, "")
	}
	t.Setenv("PRO_MEMORY_HOME", filepath.Join(profile, "data"))
	d := filepath.Join(profile, ".codex", "sessions")
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "test.jsonl"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(Options{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.Config()
	if !cfg.IsHostDisabled("codex") || cfg.Collector.ExtractRoots()["codex"] == "" || cfg.Collector.Since["codex"] == 0 {
		t.Fatal("new desktop missing defaults")
	}
	if _, err := s.SetConfigs([][2]string{{"collector.root.codex", ""}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if len(s.Config().Collector.ActiveRoots()) != 0 {
		t.Fatal("revoked location reappeared on restart")
	}
}
