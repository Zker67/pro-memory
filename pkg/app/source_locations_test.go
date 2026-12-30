package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFindLocalSourcesOnlyMatchesFilesAndNeverGrants(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(k, home)
	}
	for _, k := range []string{"MIMOCODE_HOME", "CODEX_HOME", "KIMI_CODE_HOME", "ZCODE_STORAGE_DIR", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "HERMES_HOME", "OPENCLAW_STATE_DIR", "WORKBUDDY_CONFIG_DIR", "CODEBUDDY_CONFIG_DIR", "QODER_CONFIG_DIR", "KILO_DB", "OPENCODE_DB"} {
		t.Setenv(k, "")
	}
	t.Setenv("PRO_MEMORY_HOME", filepath.Join(home, "never-create"))
	write := func(path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("not valid chat content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for host, suffix := range map[string]string{
		"codex": "archived_sessions/old.jsonl", "antigravity": "antigravity-cli/brain/id/.system_generated/logs/transcript.jsonl", "grok_bot": "data.kblob", "cursor": "a/agent-transcripts/test/session.jsonl", "cursor_ide": "globalStorage/state.vscdb", "qwen_legacy": "foo/old.jsonl", "qwen_work": "foo/new.jsonl",
	} {
		write(filepath.Join(SuggestedSourceRoots(host)[0], suffix))
	}
	write(filepath.Join(home, ".hermes", "backups", "archive", "state.db"))
	write(filepath.Join(home, "hermes", "state.db"))
	write(filepath.Join(home, ".claude", "history.jsonl"))
	write(filepath.Join(home, ".gemini", "not-tmp", "session-not-a-chat.json"))
	write(filepath.Join(home, ".zcode", "v2", "db.sqlite"))
	got, err := FindLocalSources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"antigravity", "codex", "grok_bot", "cursor", "cursor_ide", "qwen_legacy", "qwen_work"}
	for _, id := range want {
		if got[id] != SuggestedSourceRoots(id)[0] {
			t.Errorf("missed %s", id)
		}
	}
	if got["hermes"] != filepath.Join(home, "hermes") {
		t.Error("expected LOCALAPPDATA/hermes when the home only has backups")
	}
	for id := range got {
		if id != "hermes" && !slices.Contains(want, id) {
			t.Errorf("unexpected directory %s", id)
		}
	}
	if _, err := os.Stat(os.Getenv("PRO_MEMORY_HOME")); !os.IsNotExist(err) {
		t.Fatal("discovery touched configuration")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := FindLocalSources(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}

func TestLocalSourceInventory(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_INVENTORY") != "1" {
		t.Skip("directory-only inventory requires explicit opt-in")
	}
	start := time.Now()
	found, err := FindLocalSources(t.Context())
	if err != nil {
		t.Fatal("directory check failed")
	}
	var ids []string
	for _, spec := range Sources() {
		if found[spec.ID] != "" {
			ids = append(ids, spec.ID)
		}
	}
	t.Logf("first file candidates: %d roots %v in %v; discovery does not parse content", len(ids), ids, time.Since(start))
}
