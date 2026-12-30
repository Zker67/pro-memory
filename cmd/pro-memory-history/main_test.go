package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/version"
)

func TestStandaloneHelpVersionAndInvalidCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	for _, name := range []string{"--version", "version"} {
		var out strings.Builder
		if err := run([]string{name}, nil, &out); err != nil || out.String() != "pro-memory-history "+version.CLI+"\n" {
			t.Fatal(out.String(), err)
		}
	}
	for _, args := range [][]string{nil, {"--help"}, {"history", "--help"}, {"search", "-h"}} {
		var out strings.Builder
		if err := run(args, nil, &out); err != nil || !strings.Contains(out.String(), "--scope") || !strings.Contains(out.String(), "pro-memory-history") {
			t.Fatal(args, err)
		}
	}
	for _, cmd := range []string{"sync", "add", "hook", "mcp", "setup"} {
		var out strings.Builder
		if err := run([]string{cmd}, nil, &out); err == nil || out.Len() != 0 {
			t.Fatalf("unexpected command %s", cmd)
		}
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestStandaloneScopeAndBatch(t *testing.T) {
	home, here, root := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Chdir(here)
	cfg := config.Default()
	cfg.LLM.Provider = "none"
	cfg.Sync.AutoTrigger = false
	cfg.Collector.Roots = map[string]string{"codex": root}
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for session, dir := range map[string]string{"here": here, "other": t.TempDir()} {
		message := store.NativeMessage{UID: session, Host: "codex", Root: root, Session: session, TS: 1, CWD: dir, Role: "user", Body: "示例 " + session, Status: "history"}
		if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: session, Stamp: "ok"}, []store.NativeMessage{message}); err != nil {
			t.Fatal(err)
		}
	}
	cli := func(input string, args ...string) string {
		t.Helper()
		var out strings.Builder
		if err := run(args, strings.NewReader(input), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	direct := cli("", "search", "示例", "--json")
	if prefixed := cli("", "history", "search", "示例", "--json"); direct != prefixed {
		t.Fatal("different responses with history prefix")
	}
	var result history.Results
	if err = json.Unmarshal([]byte(direct), &result); err != nil || result.Total != 1 || result.Scope != "project" || strings.Contains(direct, "other") {
		t.Fatal(direct, err)
	}
	batch := cli(`{"method":"search","params":{"query":"示例"}}`, "batch")
	if batch != `{"result":`+strings.TrimSpace(direct)+"}\n" {
		t.Fatalf("batch and direct search disagree: %s/%s", batch, direct)
	}
	ref := result.Sessions[0].Ref
	for _, tc := range []struct {
		args    []string
		request string
		field   string
	}{
		{[]string{"clients"}, `{"method":"clients","params":{}}`, `"agent":"codex"`},
		{[]string{"history", "inspect", ref}, `{"method":"inspect","params":{"session":"` + ref + `"}}`, `"info":{`},
		{[]string{"show", ref, "--prompts-only"}, `{"method":"show","params":{"session":"` + ref + `","prompts_only":true}}`, `"prompts_only":true`},
	} {
		value := strings.TrimSpace(cli("", append(tc.args, "--json")...))
		reply := cli(tc.request, "batch")
		if !strings.Contains(value, tc.field) || reply != `{"result":`+value+"}\n" {
			t.Fatalf("wrong standalone response for %q: %s / %s", tc.args, value, reply)
		}
	}
	global := cli("", "list", "--all", "--json")
	if err = json.Unmarshal([]byte(global), &result); err != nil || result.Total != 2 || result.Scope != "all" {
		t.Fatal(global, err)
	}
}
