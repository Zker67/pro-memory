package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Zker67/pro-memory/internal/history"
)

var inspectSections = []string{"info", "relations", "tools", "source", "resume"}

func checkHistorySchemas(t *testing.T, tool *mcp.Tool) {
	t.Helper()
	type schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
		Additional *bool                      `json:"additionalProperties"`
	}
	parse := func(raw any, fields ...string) schema {
		t.Helper()
		var s schema
		data, err := json.Marshal(raw)
		if err != nil || json.Unmarshal(data, &s) != nil || s.Additional == nil || *s.Additional {
			t.Fatalf("%s: expected a closed object schema: %s", tool.Name, data)
		}
		for _, field := range fields {
			if _, ok := s.Properties[field]; !ok {
				t.Fatalf("%s missing schema property %s", tool.Name, field)
			}
		}
		return s
	}
	in := parse(tool.InputSchema, "scope", "agent", "project")
	for field, bounds := range map[string][2]int{
		"limit": {1, 50}, "offset": {0, 0}, "before": {0, 12}, "after": {0, 12},
		"max_chars": {200, 8192}, "message_chars": {100, 4096}, "char_offset": {0, 0}, "message_id": {1, 0},
	} {
		if raw, ok := in.Properties[field]; ok {
			var prop struct {
				Type             string
				Minimum, Maximum *int
			}
			if json.Unmarshal(raw, &prop) != nil || prop.Type != "integer" || prop.Minimum == nil || *prop.Minimum != bounds[0] ||
				(prop.Maximum == nil) != (bounds[1] == 0) || prop.Maximum != nil && *prop.Maximum != bounds[1] {
				t.Fatalf("%s has invalid bounds for %s: %s", tool.Name, field, raw)
			}
		}
	}
	var duplicates struct{ Type string }
	if err := json.Unmarshal(in.Properties["include_duplicates"], &duplicates); err != nil || duplicates.Type != "boolean" || slices.Contains(in.Required, "include_duplicates") {
		t.Fatalf("expected optional include_duplicates boolean on %s", tool.Name)
	}
	_, metadata := in.Properties["metadata_only"]
	if metadata != (tool.Name == "history_list" || tool.Name == "history_search") || slices.Contains(in.Required, "metadata_only") {
		t.Fatalf("wrong metadata_only contract for %s", tool.Name)
	}
	_, prompts := in.Properties["prompts_only"]
	if prompts != (tool.Name == "history_search" || tool.Name == "history_show") || slices.Contains(in.Required, "prompts_only") {
		t.Fatalf("wrong prompts_only contract for %s", tool.Name)
	}
	switch tool.Name {
	case "history_inspect":
		parse(tool.InputSchema, "session", "section", "limit", "offset")
		var sections struct{ Enum []string }
		if err := json.Unmarshal(in.Properties["section"], &sections); err != nil || !slices.Equal(sections.Enum, inspectSections) {
			t.Fatalf("unexpected inspect section schema: %s", in.Properties["section"])
		}
		if !slices.Equal(in.Required, []string{"session"}) {
			t.Fatalf("inspect must require only session: %+v", in.Required)
		}
		parse(tool.OutputSchema, "scope", "session", "section", "info", "relations", "tools", "source", "resume")
	case "history_clients":
		parse(tool.InputSchema, "limit", "offset")
		parse(tool.OutputSchema, "scope", "clients", "total", "offset", "next_offset")
	}
}

func checkMCPClientPages(t *testing.T, cs *mcp.ClientSession, project string) {
	t.Helper()
	var first, last, filtered history.ClientPage
	callHistory(t, cs, "history_clients", toolArgs{"limit": 1}, &first)
	callHistory(t, cs, "history_clients", toolArgs{"limit": 1, "offset": first.NextOffset}, &last)
	if first.Scope != "project" || first.Total != 2 || first.NextOffset != 1 || last.Offset != 1 || last.NextOffset != 0 ||
		len(first.Clients) != 1 || len(last.Clients) != 1 || first.Clients[0].Agent == last.Clients[0].Agent {
		t.Fatalf("bad client pagination: %+v / %+v", first, last)
	}
	callHistory(t, cs, "history_clients", toolArgs{"agent": "codex", "project": project}, &filtered)
	if filtered.Total != 1 || len(filtered.Clients) != 1 || filtered.Clients[0].Agent != "codex" || filtered.Clients[0].Sessions != 1 || filtered.Clients[0].Messages != 3 {
		t.Fatalf("client counts included a hidden workspace: %+v", filtered)
	}
	for _, args := range []toolArgs{{"scope": "all"}, {"agent": "PRIVATE"}, {"offset": -1}, {"limit": 51}, {"project": ""}, {"agent": nil}, {"PRIVATE": true}} {
		callHistory(t, cs, "history_clients", args, nil)
	}
}

func checkMCPInvalidInspect(t *testing.T, cs *mcp.ClientSession, ref string) {
	t.Helper()
	for _, args := range []toolArgs{
		{}, {"session": "same"}, {"session": ref, "scope": "all"}, {"session": ref, "project": "PRIVATE"},
		{"session": ref, "section": "PRIVATE"}, {"session": ref, "section": ""}, {"session": ref, "section": nil},
		{"session": ref, "limit": 0}, {"session": ref, "offset": 0}, {"session": ref, "offset": nil},
		{"session": ref, "section": "relations", "limit": nil}, {"session": ref, "section": "relations", "limit": 51},
		{"session": ref, "section": "relations", "offset": -1}, {"session": ref, "section": "resume", "execute": true},
		{"session": ref, "section": "tools", "path": "PRIVATE"}, {"session": ref, "section": "source", "PRIVATE": true},
	} {
		callHistory(t, cs, "history_inspect", args, nil)
	}
	callHistory(t, cs, "history_context", toolArgs{"message_id": 1, "before": nil}, nil)
	callHistory(t, cs, "history_search", toolArgs{"query": "PRIVATE", "prompts_only": "PRIVATE"}, nil)
	callHistory(t, cs, "history_show", toolArgs{"session": ref, "prompts_only": nil}, nil)
}

func TestMCPHistoryInspection(t *testing.T) {
	home, dir := historyCLIFixture(t)
	t.Chdir(dir)
	cs := mcpClient(t, home, dir, "")
	for _, name := range []string{"history_list", "history_clients"} {
		out, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name})
		if err != nil || out.IsError || out.StructuredContent == nil {
			t.Fatalf("%s failed with omitted arguments: %+v %v", name, out, err)
		}
		out, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(`{"agent":"PRIVATE","agent":"codex"}`)})
		if err != nil || !out.IsError || out.StructuredContent != nil {
			t.Fatalf("%s accepted a duplicate filter: %+v %v", name, out, err)
		}
	}
	var results history.Results
	callHistory(t, cs, "history_search", toolArgs{"agent": "codex", "query": "导出格式", "prompts_only": true}, &results)
	if len(results.Sessions) != 1 {
		t.Fatalf("unexpected prompt results: %+v", results)
	}
	ref := results.Sessions[0].Ref
	for method, requests := range invalidHistoryBudgets(results.Sessions[0]) {
		for _, args := range requests {
			callHistory(t, cs, "history_"+method, args, nil)
		}
	}
	for _, section := range inspectSections {
		args := toolArgs{"session": ref}
		if section != "info" {
			args["section"] = section
		}
		if section == "relations" {
			args["limit"], args["offset"] = 1, 0
		}
		var raw map[string]json.RawMessage
		callHistory(t, cs, "history_inspect", args, &raw)
		if len(raw) != 4 || raw[section] == nil || string(raw["session"]) != `"`+ref+`"` || string(raw["section"]) != `"`+section+`"` || string(raw["scope"]) != `"project"` {
			t.Fatalf("%s returned unexpected fields: %v", section, raw)
		}
		got := string(raw[section])
		for _, denied := range []string{"syntheticCredential", "export.go", "messages", filepath.Base(filepath.Dir(home)), "source_path", "arguments"} {
			if strings.Contains(got, denied) {
				t.Fatalf("%s exposed %s: %s", section, denied, got)
			}
		}
		if strings.Contains(got, "codex resume sample-codex") != (section == "resume") {
			t.Fatalf("unexpected manual resume guidance: %s", got)
		}
	}
	var page history.Page
	callHistory(t, cs, "history_show", toolArgs{"session": ref, "prompts_only": true}, &page)
	if cli := readHistoryJSON[history.Page](t, "show", ref, "--prompts-only"); !reflect.DeepEqual(cli, page) || !page.PromptsOnly || page.Count != 1 || len(page.Messages) != 1 || page.Messages[0].MessageID != results.Sessions[0].MessageID {
		t.Fatalf("direct prompt page disagrees with search or CLI: %+v / %+v", page, cli)
	}
	// Removing just the synthetic file must leave index-only inspection usable.
	if err := os.Remove(filepath.Join(home, "codex", "sessions", "sample-codex.jsonl")); err != nil {
		t.Fatal(err)
	}
	var info, source, resume history.Inspection
	callHistory(t, cs, "history_inspect", toolArgs{"session": ref}, &info)
	callHistory(t, cs, "history_inspect", toolArgs{"session": ref, "section": "source"}, &source)
	callHistory(t, cs, "history_inspect", toolArgs{"session": ref, "section": "resume"}, &resume)
	if msg := callHistory(t, cs, "history_inspect", toolArgs{"session": ref, "section": "tools"}, nil); !strings.Contains(msg, "工具记录") {
		t.Fatalf("missing source reported as invalid arguments: %s", msg)
	}
	if info.Info == nil || info.Info.Count != 2 || source.Source == nil || source.Source.Status == "" || source.Source.ModifiedAt != 0 ||
		resume.Resume == nil || resume.Resume.Command != "" || resume.Resume.Link != "" {
		t.Fatalf("missing file affected metadata or allowed resume: %+v %+v %+v", info, source, resume)
	}
}

func TestMCPPreservesReaderTimeout(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddReceivingMiddleware(safeMCPReplies)
	addHistoryTool(server, "history_list", "test", func(context.Context, history.ListInput) (history.Results, error) {
		return history.Results{}, context.DeadlineExceeded
	})
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if msg := callHistory(t, cs, "history_list", toolArgs{}, nil); msg != context.DeadlineExceeded.Error() {
		t.Fatalf("timeout reported as invalid arguments: %s", msg)
	}
}
