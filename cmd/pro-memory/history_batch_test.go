package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/historycli"
)

// Use valid references in both transports so an invalid budget cannot pass
// just because the session or the message was inaccessible.
func invalidHistoryBudgets(h history.Hit) map[string][]toolArgs {
	return map[string][]toolArgs{
		"list":    {{"limit": 0}, {"limit": json.RawMessage("-0")}},
		"clients": {{"limit": 0}},
		"search":  {{"query": "导出格式", "limit": 0}},
		"inspect": {{"session": h.Ref, "section": "relations", "limit": 0}},
		"show": {
			{"session": h.Ref, "limit": 0},
			{"session": h.Ref, "max_chars": 0},
			{"session": h.Ref, "message_chars": 0},
		},
		"context": {
			{"message_id": h.MessageID, "max_chars": 0},
			{"message_id": h.MessageID, "message_chars": 0},
			{"message_id": h.MessageID, "before": 13},
			{"message_id": h.MessageID, "after": -1},
			{"message_id": h.MessageID, "char_offset": -1},
		},
	}
}

func TestHistoryBatchStdio(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_BATCH") == "1" {
		if err := run([]string{"history", "batch", "--all"}); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	home, dir := historyCLIFixture(t)
	t.Chdir(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHistoryBatchStdio$")
	cmd.Env = append(os.Environ(), "PRO_MEMORY_TEST_BATCH=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("batch did not exit successfully on EOF: %v", err)
		}
	}()
	lines := bufio.NewReader(out)
	call := func(method string, params map[string]any, dst any) {
		t.Helper()
		if err := json.NewEncoder(in).Encode(map[string]any{"method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error"`
		}
		if err := json.Unmarshal(line, &reply); err != nil {
			t.Fatal(err)
		}
		if dst == nil {
			if reply.Error == "" || reply.Result != nil {
				t.Fatalf("expected error only: %s", line)
			}
			return
		}
		if reply.Error != "" || json.Unmarshal(reply.Result, dst) != nil {
			t.Fatalf("unexpected %s response: %s", method, line)
		}
	}
	var local, global history.Results
	call("list", map[string]any{"scope": "project"}, &local)
	call("list", map[string]any{}, &global)
	if local.Total != 2 || global.Total != 3 {
		t.Fatalf("wrong scope or request filter carried over: %d then %d", local.Total, global.Total)
	}
	var found history.Results
	call("search", map[string]any{"query": "导出格式", "role": "user", "agent": "codex"}, &found)
	oneShot := readHistoryJSON[history.Results](t, "search", "--all", "导出格式", "--role", "user", "--agent", "codex")
	if len(found.Sessions) != 1 || !reflect.DeepEqual(found, oneShot) {
		t.Fatalf("batch and one-shot search disagree: %+v / %+v", found, oneShot)
	}
	h := found.Sessions[0]
	for method, requests := range invalidHistoryBudgets(h) {
		for _, args := range requests {
			call(method, args, nil)
		}
	}
	var clients history.ClientPage
	call("clients", toolArgs{"scope": "project", "project": h.Project, "limit": 1}, &clients)
	if cli := readHistoryJSON[history.ClientPage](t, "clients", "--project-key", h.Project, "--limit", "1"); !reflect.DeepEqual(clients, cli) || clients.Total != 2 || clients.NextOffset != 1 {
		t.Fatalf("batch client visibility or pagination disagrees: %+v / %+v", clients, cli)
	}
	var direct history.Results
	call("search", toolArgs{"query": "导出格式", "agent": "codex", "prompts_only": true}, &direct)
	if !reflect.DeepEqual(direct, oneShot) {
		t.Fatalf("batch prompt search lost the direct question: %+v", direct)
	}
	var prompts history.Page
	call("show", toolArgs{"session": h.Ref, "prompts_only": true}, &prompts)
	if cli := readHistoryJSON[history.Page](t, "show", "--all", h.Ref, "--prompts-only"); !reflect.DeepEqual(prompts, cli) || !prompts.PromptsOnly || prompts.Count != 1 || len(prompts.Messages) != 1 || prompts.Messages[0].MessageID != h.MessageID {
		t.Fatalf("batch prompt page disagrees: %+v / %+v", prompts, cli)
	}
	for _, section := range inspectSections {
		args := toolArgs{"session": h.Ref}
		flags := []string{"inspect", "--all", h.Ref}
		if section != "info" {
			args["section"] = section
			flags = append(flags, "--section", section)
		}
		if section == "relations" {
			args["offset"], args["limit"] = 0, 1
			flags = append(flags, "--offset", "0", "--limit", "1")
		}
		var inspection history.Inspection
		call("inspect", args, &inspection)
		if cli := readHistoryJSON[history.Inspection](t, flags...); !reflect.DeepEqual(inspection, cli) || inspection.Section != section || inspection.Session != h.Ref {
			t.Fatalf("batch %s differs from one-shot inspection: %+v / %+v", section, inspection, cli)
		}
	}
	call("inspect", toolArgs{"session": h.Ref, "section": "source", "limit": 0}, nil)
	call("inspect", toolArgs{"session": h.Ref, "section": "relations", "offset": nil}, nil)
	call("inspect", toolArgs{"session": h.Ref, "section": "resume", "execute": true}, nil)
	call("inspect", toolArgs{"session": "sample-codex", "agent": "codex"}, nil)
	day := history.LocalTime(h.FirstTS).Format(time.DateOnly)
	var dated, other history.Results
	call("search", map[string]any{"query": "导出格式", "role": "user", "agent": "codex", "on": day}, &dated)
	call("search", map[string]any{"query": "导出格式", "on": "2000-01-01"}, &other)
	if !reflect.DeepEqual(dated, oneShot) || other.Total != 0 {
		t.Fatalf("date filter not applied consistently: %+v / %+v", dated, other)
	}
	args := map[string]any{"session": h.Ref, "message_id": h.MessageID}
	var hit, page, explicitZero history.Page
	call("context", args, &hit)
	call("context", toolArgs{"session": h.Ref, "message_id": h.MessageID, "before": 0, "after": 0, "char_offset": 0}, &explicitZero)
	if !reflect.DeepEqual(hit, explicitZero) {
		t.Fatalf("zero-width context differs from default: %+v / %+v", hit, explicitZero)
	}
	call("show", map[string]any{"session": h.Ref, "limit": 1}, &page)
	if len(hit.Messages) != 1 || hit.Messages[0].MessageID != h.MessageID || len(page.Messages) != 1 || page.NextOffset != 1 {
		t.Fatalf("unexpected read windows: %+v / %+v", hit, page)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	delete(cfg.Collector.Roots, h.Agent)
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	call("context", args, nil)
	call("inspect", toolArgs{"session": h.Ref}, nil)
	var remaining history.ClientPage
	call("clients", toolArgs{"agent": h.Agent}, &remaining)
	if remaining.Total != 0 || len(remaining.Clients) != 0 {
		t.Fatalf("revoked source remained visible in batch: %+v", remaining)
	}
	var after history.Results
	call("list", map[string]any{}, &after)
	if after.Total != 2 {
		t.Fatalf("stale authorization after revocation: %+v", after)
	}
}

func TestHistoryBatchLineRecovery(t *testing.T) {
	_, dir := historyCLIFixture(t)
	const historyLineLimit = 1 << 20 // documented input limit in bytes
	const request = `{"method":"list","params":{}}`
	bad := []string{
		"", "{PRIVATE", "\xff", request + request, `{"method":"PRIVATE","params":{}}`,
		`{"method":"list","params":{"scope":"all"}}`, `{"method":"list","params":{"scope":"realm"}}`,
		`{"method":"list","params":{"scope":"all","scope":"project"}}`, `{"method":"list","params":{"scope":null}}`,
		`{"method":"list","params":{"agent":""}}`, `{"method":"list","params":null}`,
		`{"method":"clients","params":{"scope":"all"}}`, `{"method":"clients","params":{"scope":null}}`,
		`{"method":"clients","params":{"agent":"PRIVATE","agent":"codex"}}`, `{"method":"clients","params":{"project":""}}`,
		`{"method":"inspect","params":{"session":"PRIVATE","section":"PRIVATE"}}`, `{"method":"inspect","params":{"section":"resume"}}`,
		`{"method":"search","params":{"query":"PRIVATE","prompts_only":true,"role":"assistant"}}`,
		`{"method":"search","params":{"query":"PRIVATE","prompts_only":null}}`, `{"method":"list","params":{"prompts_only":true}}`,
		`{"method":"list","params":{"on":"2024-02-29"}}`, `{"method":"search","params":{"query":"x","on":"PRIVATE"}}`,
		`{"method":"search","params":{"query":"x","on":"2024-02-29","since":"7d"}}`,
		`{"method":"list","params":{"PRIVATE":true}}`, `{"method":"list","params":{"limit":"PRIVATE"}}`,
		`{"method":"search","params":{"query":"PRIVATE","limit":100}}`, `{"method":"context","params":{"message_id":-2}}`,
		`{"method":"show","params":{"session":"PRIVATE","max_chars":90000}}`,
		strings.Repeat(" ", historyLineLimit+1-len(request)) + request,
		strings.Repeat("x", 2*(historyLineLimit+2)) + request,
	}
	edge := request + strings.Repeat(" ", historyLineLimit-len(request))
	data := strings.Join(bad, "\r\n") + "\r\n" + edge + "\r\n" + request
	var output bytes.Buffer
	if err := historycli.Run([]string{"batch", "--project", dir}, strings.NewReader(data), &output); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != len(bad)+2 || strings.Contains(output.String(), "PRIVATE") {
		t.Fatalf("expected %d safe responses, got %d", len(bad)+2, len(lines))
	}
	for i, line := range lines {
		var reply struct {
			Result *history.Results `json:"result"`
			Error  string           `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatal(err)
		}
		if i < len(bad) {
			if reply.Error == "" || reply.Result != nil {
				t.Fatalf("request %d did not fail safely", i)
			}
		} else if reply.Error != "" || reply.Result == nil || reply.Result.Total != 2 || reply.Result.Scope != "project" {
			t.Fatalf("valid request %d lost after bad input: %+v", i, reply)
		}
	}
}

func TestHistoryBatchStartupValidation(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	for _, args := range [][]string{
		{"batch", "--agent", "codex"}, {"batch", "search"}, {"batch", "--scope", "PRIVATE"},
		{"batch", "--scope", "project", "--all"}, {"batch", "--project-key", "PRIVATE"},
	} {
		out, err := callHistoryCLI(t, args...)
		if err == nil || out != "" || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("invalid batch startup was accepted or echoed: %q, %v", out, err)
		}
	}
}
