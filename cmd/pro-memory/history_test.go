package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

// Exercise the actual CLI dispatcher and scanner. Codex and Claude deliberately
// reuse a native ID, and the third conversation belongs to a different realm.
func historyCLIFixture(t *testing.T) (home, workspace string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv(config.EnvHome, home)
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	newProject := func(name string) string {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Join(path, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		p := project.Resolve(path)
		if _, err := st.UpsertProjectRecord(store.ProjectRecord{Key: p.Key, Name: p.Name, Root: p.Root, Realm: name}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	workspace = newProject("studio")
	other := newProject("outside")
	cfg := config.Default()
	cfg.LLM.Provider = "none"
	cfg.Sync.AutoTrigger = false
	cfg.Collector.Roots = map[string]string{}
	for i, host := range []string{"codex", "claude", "gemini"} {
		dir := workspace
		if host == "gemini" {
			dir = other
		}
		root := filepath.Join(home, host)
		cfg.Collector.Roots[host] = root
		q := fmt.Sprintf("%s 讨论导出格式 --all", host)
		a := "在 export.go 中使用 UTC 时间。\n\x1b[31mpassword=syntheticCredential\u202e"
		if err := clients.Write(root, host, dir, q, a, time.Now().Unix()-int64(100+i*10)); err != nil {
			t.Fatal(err)
		}
		if host == "claude" {
			path := filepath.Join(root, "sample-claude.jsonl")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data = []byte(strings.ReplaceAll(string(data), "sample-claude", "sample-codex"))
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	report, err := native.Scan(t.Context(), st, cfg, nil)
	if err != nil || report.Errors != 0 || report.Added != 6 {
		t.Fatalf("unexpected scan %+v %v", report, err)
	}
	return home, workspace
}

func callHistoryCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captureStdout(t, func() error { return run(append([]string{"history"}, args...)) })
}

func readHistoryJSON[T any](t *testing.T, args ...string) T {
	t.Helper()
	out, err := callHistoryCLI(t, append([]string{args[0], "--json"}, args[1:]...)...)
	if err != nil {
		t.Fatalf("history %s failed: %v", args[0], err)
	}
	if strings.Contains(out, "syntheticCredential") {
		t.Fatal("unredacted JSON")
	}
	var result T
	if err = json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	return result
}

func TestHistoryCLIMatchDetails(t *testing.T) {
	_, dir := historyCLIFixture(t)
	t.Chdir(dir)
	res := readHistoryJSON[history.Results](t, "search", "export.go", "--role", "assistant", "--include-duplicates")
	if res.Total != 2 || len(res.Sessions) != 2 || res.Sessions[0].MatchRole != "assistant" {
		t.Fatalf("assistant search lost its role: %+v", res)
	}
	ref := res.Sessions[0].Ref
	within := readHistoryJSON[history.Results](t, "search", "--role", "assistant", "export.go", "--session", ref)
	if len(within.Matches) != 1 || within.Matches[0].MatchRole != "assistant" || within.Matches[0].MessageID != res.Sessions[0].MessageID {
		t.Fatalf("in-session role or anchor changed: %+v", within)
	}
	users := readHistoryJSON[history.Results](t, "search", "--role", "user", "export.go", "--session", ref)
	if users.Total != 0 || len(users.Matches) != 0 {
		t.Fatalf("assistant reply leaked into user search: %+v", users)
	}
	out, err := callHistoryCLI(t, "search", "导出格式", "--role", "user")
	if err != nil || !strings.Contains(out, " · user") || strings.Contains(out, " · assistant") {
		t.Fatalf("wrong role in terminal output: %q, %v", out, err)
	}
}

func TestHistoryCLISearchAndRead(t *testing.T) {
	home, dir := historyCLIFixture(t)
	t.Chdir(dir)
	first := readHistoryJSON[history.Results](t, "search", "导出格式", "--exact", "--limit", "1")
	if first.Total != 2 || len(first.Sessions) != 1 || first.NextOffset != 1 || first.Scope != "project" {
		t.Fatalf("project page %+v", first)
	}
	second := readHistoryJSON[history.Results](t, "search", "--offset", "1", "导出格式", "--limit", "1")
	if second.Total != 2 || len(second.Sessions) != 1 || second.NextOffset != 0 || first.Sessions[0].Ref == second.Sessions[0].Ref {
		t.Fatalf("second page %+v", second)
	}
	if out, err := callHistoryCLI(t, "show", "sample-codex", "--json"); err == nil || out != "" {
		t.Fatalf("ambiguous native ID selected a conversation: %s", out)
	}
	for _, hit := range []history.Hit{first.Sessions[0], second.Sessions[0]} {
		if hit.MessageID <= 0 || hit.Reference == "" || hit.Project != project.Resolve(dir).Key {
			t.Fatalf("incomplete hit %+v", hit)
		}
		ref := hit.Ref
		matches := readHistoryJSON[history.Results](t, "search", "导出格式", "--session", ref)
		if matches.Total != 1 || len(matches.Matches) != 1 || matches.Matches[0].MessageID != hit.MessageID || matches.Conversation == nil || matches.Conversation.Ref != ref {
			t.Fatal("wrong in-session match")
		}
		page := readHistoryJSON[history.Page](t, "show", ref, "--limit", "1")
		if page.Agent != hit.Agent || page.Count != 2 || len(page.Messages) != 1 || page.Messages[0].MessageID != hit.MessageID || page.NextOffset != 1 {
			t.Fatalf("wrong conversation %+v", page)
		}
		next := readHistoryJSON[history.Page](t, "show", "--agent", hit.Agent, "sample-codex", "--offset", "1")
		if len(next.Messages) != 1 || next.Messages[0].Role != "assistant" || !strings.Contains(next.Messages[0].Body, "export.go") {
			t.Fatalf("second turn %+v", next)
		}
		ctx := readHistoryJSON[history.Page](t, "context", "--before", "0", strconv.FormatInt(hit.MessageID, 10), "--session", ref, "--after", "0")
		if len(ctx.Messages) != 1 || !ctx.Messages[0].Target || ctx.Messages[0].MessageID != hit.MessageID {
			t.Fatalf("wrong target %+v", ctx)
		}
	}
	out, err := callHistoryCLI(t, "show", "sample-codex", "--agent", "codex")
	if err != nil || !strings.Contains(out, "export.go") || strings.Contains(out, "syntheticCredential") || strings.ContainsAny(out, "\x1b\u202e") {
		t.Fatalf("unsafe or incomplete output %q %v", out, err)
	}
	out, err = callHistoryCLI(t, "show", "--all", "sample-gemini", "--limit", "1")
	if err != nil || !strings.Contains(out, "项目 outside-") || !strings.Contains(out, "--offset 1 --scope all") {
		t.Fatalf("lost cross-project continuation: %q %v", out, err)
	}
	hit := first.Sessions[0]
	resume := readHistoryJSON[history.Page](t, "context", strconv.FormatInt(hit.MessageID, 10), "--char-offset", strconv.Itoa(len(hit.Agent)+3), "--after", "0")
	if len(resume.Messages) != 1 || !strings.HasPrefix(resume.Messages[0].Body, "导出格式") {
		t.Fatalf("wrong character position %+v", resume)
	}
	// Revoking a source must invalidate both the ID and the session reference.
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	delete(cfg.Collector.Roots, hit.Agent)
	if err = config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show", hit.Ref, "--all"}, {"context", strconv.FormatInt(hit.MessageID, 10), "--all"}} {
		if out, err := callHistoryCLI(t, args...); err == nil || out != "" || strings.Contains(err.Error(), "导出格式") {
			t.Fatalf("revoked result exposed: %q %v", out, err)
		}
	}
}

func TestHistoryCLIScopes(t *testing.T) {
	_, dir := historyCLIFixture(t)
	t.Chdir(dir)
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"list"}, 2},
		{[]string{"list", "--all-projects"}, 2},
		{[]string{"list", "--all"}, 3},
		{[]string{"search", "--scope", "all", "导出格式", "--agent", "gemini"}, 1},
		{[]string{"search", "--all", "export.go", "--project-key", project.Resolve(dir).Key}, 2},
		{[]string{"search", "export.go", "--all", "UTC", "--agent", "codex"}, 1},
		{[]string{"search", "--", "--all"}, 2},
		{[]string{"list", "--archive", "archived"}, 0},
	} {
		got := readHistoryJSON[history.Results](t, tc.args...)
		if got.Total != tc.want || len(got.Sessions) != tc.want {
			t.Fatalf("history %v: got %+v", tc.args, got)
		}
	}
	for _, args := range [][]string{
		{"search", "all", "导出格式", "--scope"}, {"search", " "}, {"list", "--scope", "elsewhere"},
		{"list", "--limit", "51"}, {"list", "--offset", "-1"}, {"list", "--archive", "unknown"},
		{"context", "1", "--before", "-1"}, {"context", "1", "--after", "13"}, {"context", "1", "--char-offset", "-1"},
	} {
		if out, err := callHistoryCLI(t, args...); err == nil || out != "" {
			t.Fatalf("invalid arguments accepted: history %v", args)
		}
	}
	t.Chdir(testutil.TempProject(t))
	result := readHistoryJSON[history.Results](t, "search", "导出格式", "--project", dir)
	if result.Total != 2 {
		t.Fatal("--project did not select the supplied directory")
	}
}

func TestHistoryCLIValidationAndHelp(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	for _, args := range [][]string{nil, {"--help"}, {"search", "-h"}, {"context", "--help"}} {
		out, err := callHistoryCLI(t, args...)
		if err != nil || !strings.Contains(out, "--scope") || !strings.Contains(out, "--char-offset") || !strings.Contains(out, "--on YYYY-MM-DD") {
			t.Fatalf("help unavailable: %s %v", out, err)
		}
	}
	for _, args := range [][]string{
		{"list", "unexpected"}, {"list", "--scope", "project", "--all"}, {"list", "--all", "--all-projects"},
		{"list", "--role", "user"}, {"show", "one", "--include-duplicates=invalid"}, {"batch", "--include-duplicates"},
		{"list", "--on", "2024-02-29"}, {"show", "one", "--on", "2024-02-29"}, {"context", "1", "--on", "2024-02-29"},
		{"batch", "--on", "2024-02-29"}, {"search", "term", "--on="}, {"search", "term", "--on", "syntheticCredential"},
		{"search", "term", "--on", "2025-02-29"}, {"search", "term", "--on", "2024-02-29", "--since", "7d"},
		{"search", "term", "--role="}, {"search", "term", "--role", "syntheticCredential"},
		{"search"}, {"search", "query", "--limit", "syntheticCredential"}, {"search", "term", "--since", "today"}, {"list", "--since", ""}, {"show", "one", "--chars", "0"}, {"context", "1", "--message-chars", "90"}, {"search", "query", "--agent="}, {"search", "query", "--limit", "0"},
		{"show"}, {"show", "one", "two"}, {"show", "one", "--exact"}, {"context", "0"}, {"context", "not-a-number"},
	} {
		out, err := callHistoryCLI(t, args...)
		if err == nil || out != "" || strings.Contains(err.Error(), "syntheticCredential") {
			t.Fatalf("invalid input was accepted or echoed: %q %v", out, err)
		}
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatal("invalid arguments or help initialized the home directory")
	}
}

func TestVersionWithoutConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	if err := os.WriteFile(config.ConfigPath(home), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"version", "--version"} {
		out, err := captureStdout(t, func() error { return run([]string{cmd}) })
		if err != nil || out != "pro-memory "+Version+"\n" {
			t.Fatalf("%s: %q %v", cmd, out, err)
		}
	}
}
