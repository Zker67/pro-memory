package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/historycli"
)

func TestHistoryCLIClientsInspectAndPrompts(t *testing.T) {
	home, dir := historyCLIFixture(t)
	t.Chdir(dir)
	first := readHistoryJSON[history.ClientPage](t, "clients", "--limit", "1")
	second := readHistoryJSON[history.ClientPage](t, "clients", "--offset", "1", "--limit", "1")
	global := readHistoryJSON[history.ClientPage](t, "clients", "--all", "--project", dir)
	if first.Total != 2 || first.NextOffset != 1 || len(first.Clients) != 1 || len(second.Clients) != 1 ||
		second.NextOffset != 0 || first.Clients[0].Agent == second.Clients[0].Agent || global.Total != 3 {
		t.Fatalf("unexpected client pages: %#v %#v %#v", first, second, global)
	}
	clientText, err := callHistoryCLI(t, "clients", "--limit", "1")
	if err != nil || !strings.Contains(clientText, "["+first.Clients[0].Agent+"]") || !strings.Contains(clientText, "--offset 1") ||
		strings.Contains(clientText, "["+second.Clients[0].Agent+"]") || strings.Contains(clientText, home) {
		t.Fatalf("wrong client page: %q %v", clientText, err)
	}
	search := readHistoryJSON[history.Results](t, "search", "导出格式", "--agent", "codex", "--prompts-only")
	if len(search.Sessions) != 1 || search.Sessions[0].MatchRole != "user" {
		t.Fatalf("missing direct prompt: %+v", search)
	}
	hit := search.Sessions[0]
	other := readHistoryJSON[history.Results](t, "search", "export.go", "--prompts-only", "--session", hit.Ref)
	if other.Total != 0 {
		t.Fatal("assistant included in prompts search")
	}
	show := readHistoryJSON[history.Page](t, "show", "--prompts-only", hit.Ref, "--scope", "project")
	if !show.PromptsOnly || len(show.Messages) != 1 || show.Messages[0].MessageID != hit.MessageID || show.Count != 1 {
		t.Fatalf("incorrect prompt page: %+v", show)
	}
	filtered := readHistoryJSON[history.ClientPage](t, "clients", "--all-projects", "--project-key", hit.Project, "--agent", "codex")
	if filtered.Total != 1 || len(filtered.Clients) != 1 || filtered.Clients[0].Messages != 2 || filtered.Clients[0].Sessions != 1 || !filtered.Clients[0].ToolsSupported {
		t.Fatalf("filtered clients: %+v", filtered)
	}
	info := readHistoryJSON[history.Inspection](t, "inspect", "--agent", "codex", hit.Ref, "--project-key", hit.Project)
	if info.Info == nil || info.Info.Ref != hit.Ref || info.Section != "info" || info.Info.Count != 2 {
		t.Fatalf("wrong default: %+v", info)
	}
	for _, tc := range []struct{ section, hint string }{
		{"info", "session="}, {"relations", "项关联"}, {"tools", "工具调用"}, {"source", "来源状态"}, {"resume", "续聊提示"},
	} {
		t.Run(tc.section, func(t *testing.T) {
			args := []string{"inspect", hit.Ref, "--section", tc.section}
			if tc.section == "relations" {
				args = append(args, "--offset", "0", "--limit", "1")
			}
			text, err := callHistoryCLI(t, args...)
			if err != nil || !strings.Contains(text, tc.hint) {
				t.Fatalf("wrong text: %q %v", text, err)
			}
			raw, err := callHistoryCLI(t, append(args, "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			var data map[string]json.RawMessage
			if json.Unmarshal([]byte(raw), &data) != nil || data[tc.section] == nil || len(data) != 4 {
				t.Fatalf("unexpected inspection: %s", raw)
			}
			for _, secret := range []string{home, filepath.ToSlash(home), strings.ReplaceAll(home, `\`, `\\`), "syntheticCredential", "export.go", "sample-codex.jsonl"} {
				if strings.Contains(raw+text, secret) {
					t.Fatal("inspection exposed file path or unrequested message")
				}
			}
		})
	}
}

func TestHistoryCLIInspectionBatchAndSafeErrors(t *testing.T) {
	_, dir := historyCLIFixture(t)
	t.Chdir(dir)
	ref := readHistoryJSON[history.Results](t, "list", "--agent", "codex").Sessions[0].Ref
	for _, args := range [][]string{
		{"inspect"}, {"inspect", "sample-codex"}, {"inspect", ref, "PRIVATE"}, {"inspect", ref, "--section", "PRIVATE"},
		{"inspect", ref, "--section", ""}, {"inspect", ref, "--offset", "0"}, {"inspect", ref, "--section", "tools", "--limit", "1"},
		{"inspect", ref, "--section", "relations", "--limit", "51"}, {"inspect", ref, "--agent", "claude"},
		{"clients", "PRIVATE"}, {"clients", "--limit", "0"}, {"clients", "--offset", "-1"}, {"clients", "--since", "PRIVATE"},
		{"search", "PRIVATE", "--role", "assistant", "--prompts-only"}, {"context", "1", "--prompts-only"},
		{"list", "--prompts-only"}, {"show", ref, "--prompts-only=PRIVATE"},
	} {
		out, err := callHistoryCLI(t, args...)
		if err == nil || out != "" || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("bad command %q: %q %v", args, out, err)
		}
	}
	bad := []string{
		`{"method":"clients","params":{"scope":"all"}}`,
		`{"method":"clients","params":{"agent":null}}`,
		`{"method":"clients","params":{"agent":"PRIVATE","agent":"codex"}}`,
		`{"method":"inspect","params":{"session":"PRIVATE"}}`,
		fmt.Sprintf(`{"method":"inspect","params":{"session":%q,"offset":0}}`, ref),
		fmt.Sprintf(`{"method":"inspect","params":{"session":%q,"section":null}}`, ref),
		fmt.Sprintf(`{"method":"inspect","params":{"session":%q,"section":"relations","offset":null}}`, ref),
		fmt.Sprintf(`{"method":"inspect","params":{"session":%q,"section":"PRIVATE"}}`, ref),
		`{"method":"search","params":{"query":"PRIVATE","prompts_only":null}}`,
	}
	good := []struct {
		request string
		args    []string
	}{
		{`{"method":"clients","params":{"limit":1}}`, []string{"clients", "--limit", "1"}},
		{`{"method":"list","params":{"metadata_only":true}}`, []string{"list", "--metadata-only"}},
		{`{"method":"search","params":{"query":"导出格式","metadata_only":true}}`, []string{"search", "导出格式", "--metadata-only"}},
		{fmt.Sprintf(`{"method":"inspect","params":{"session":%q}}`, ref), []string{"inspect", ref}},
		{fmt.Sprintf(`{"method":"inspect","params":{"session":%q,"section":"relations","offset":0,"limit":1}}`, ref), []string{"inspect", ref, "--section", "relations", "--limit", "1", "--offset", "0"}},
		{fmt.Sprintf(`{"method":"show","params":{"session":%q,"prompts_only":true}}`, ref), []string{"show", ref, "--prompts-only"}},
		{`{"method":"search","params":{"query":"导出格式","prompts_only":true}}`, []string{"search", "导出格式", "--prompts-only"}},
	}
	lines := append([]string{}, bad...)
	for _, tc := range good {
		lines = append(lines, tc.request)
	}
	var out strings.Builder
	if err := historycli.Run([]string{"batch"}, strings.NewReader(strings.Join(lines, "\n")), &out); err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(got) != len(lines) || strings.Contains(out.String(), "PRIVATE") {
		t.Fatal("unsafe or incomplete batch response")
	}
	for i, line := range got {
		var reply struct {
			Error  string
			Result json.RawMessage
		}
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatal(err)
		}
		if i < len(bad) {
			if reply.Error == "" || reply.Result != nil {
				t.Fatalf("request %d accepted", i)
			}
			continue
		}
		want, err := callHistoryCLI(t, append(good[i-len(bad)].args, "--json")...)
		if err != nil || reply.Error != "" || string(reply.Result) != strings.TrimSpace(want) {
			t.Fatalf("batch request %d differs from CLI: %v %s %s", i, err, line, want)
		}
	}
}
