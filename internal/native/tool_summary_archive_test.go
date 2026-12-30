package native

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func archiveSummary(t *testing.T, host, session, project, root, rel, body string) (ToolSummary, error) {
	t.Helper()
	in := ToolInput{Root: root, RelativePath: filepath.FromSlash(rel), ReadSeeker: strings.NewReader(body)}
	got, err := SummarizeTools(t.Context(), host, session, project, []ToolInput{in})
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "sensitive") || err != nil && strings.Contains(err.Error(), "sensitive") {
		t.Fatal("content escaped tool summary")
	}
	return got, err
}

func TestToolSummaryKimiArchive(t *testing.T) {
	root := t.TempDir()
	const rel = "sessions/wd_demo/session_s/agents/main/wire.jsonl"
	cliFixture(t, root, "session_index.jsonl", `{"sessionId":"session_s","workDir":"/work"}`+"\n")
	const body = `{"type":"context.append_loop_event","event":{"type":"tool.call","toolCallId":"a","name":"read_file"}}
{"type":"forked"}
{"type":"context.append_message","message":{"role":"assistant","toolCalls":[{"id":"old","name":"edit"}]}}
{"type":"forked"}
{"type":"turn.prompt","input":"sensitive"}
{"type":"context.append_loop_event","event":{"type":"tool.call","toolCallId":"a","name":"Shell","args":{"command":"sensitive"}}}
{"type":"context.append_loop_event","event":{"type":"tool.result","toolCallId":"a","result":{"isError":false,"output":"sensitive"}}}
{"type":"agent.message.appended","message":{"message":{"role":"assistant","toolCalls":[{"id":"a","name":"Shell"},{"id":"b","function":{"name":"read_file","arguments":"sensitive"}}]}}}
{"type":"agent.message.appended","message":{"message":{"role":"tool","toolCallId":"b","isError":true,"content":"sensitive"}}}
{"type":"context.append_message","message":{"role":"assistant","toolCalls":[{"id":"c","name":"sensitive"}]}}
{"type":"context.append_message","message":{"role":"tool","toolCallId":"c","content":"sensitive error output"}}
{"type":"context.append_message","message":{"role":"user","toolCalls":[{"id":"fake","name":"read_file"}]}}
{"type":"context.append_loop_event","cwd":"/other","event":{"type":"tool.call","toolCallId":"other","name":"read_file"}}
{"type":"context.append_message","message":{"role":"assistant","hidden":true,"toolCalls":[{"id":"hidden","name":"read_file"}]}}
{"type":"agent.message.appended","message":{"hidden":true,"message":{"role":"assistant","toolCalls":[{"id":"nested","name":"read_file"}]}}}
{"type":"context.append_message","message":{"role":"assistant","toolCalls":[{"id":"cross","name":"read_file","cwd":"/other"}]}}
`
	path := cliFixture(t, root, rel, body)
	rows, _ := cliRead(t, "kimi", root, path, Cursor{})
	if len(rows) != 1 || rows[0].Session != "session_s" || rows[0].CWD != "/work" {
		t.Fatal("fixture not visible")
	}
	got, err := archiveSummary(t, "kimi", rows[0].Session, rows[0].CWD, root, rel, body)
	if err != nil || got.Partial || got.Calls != 3 || got.Unknown != 1 || len(got.Groups) != 3 || got.Groups[0] != (ToolGroup{Label: commandGroup, Calls: 1, Succeeded: 1}) || got.Groups[1] != (ToolGroup{Label: "读取文件", Calls: 1, Failed: 1}) || got.Groups[2].Label != "其他工具" {
		t.Fatal(got, err)
	}
	for _, tc := range []struct{ root, rel, session, project, body string }{
		{root, rel, "session_other", "/work", body},
		{root, rel, "session_s", "/other", body},
		{root, strings.Replace(rel, "main", "child", 1), "session_s", "/work", body},
		{filepath.Join(root, "sessions"), strings.TrimPrefix(rel, "sessions/"), "session_s", "/work", body},
		{root, rel, "session_s", "/work", body + `{"type":"forked"}`},
		{root, rel, "session_s", "/work", body + "invalid\n"},
		{root, rel, "session_s", "/work", body + `{"type":"forked"}` + "\n"},
	} {
		if got, err := archiveSummary(t, "kimi", tc.session, tc.project, tc.root, tc.rel, tc.body); err == nil || got.Calls != 0 {
			t.Fatal("unverified Kimi wire", got, err)
		}
	}
}

func TestToolSummaryKiloArchive(t *testing.T) {
	root := agentTestRoot(t)
	const rel = "tasks/abc/api_conversation_history.json"
	const body = `[
{"role":"user","content":"<task>sensitive</task><environment_details># Current Workspace Directory (/work) Files</environment_details>"},
{"role":"assistant","isSummary":true,"content":[{"type":"tool_use","id":"summary","name":"read_file"}]},
{"role":"assistant","isTruncationMarker":true,"content":[{"type":"tool_use","id":"cut","name":"read_file"}]},
{"role":"assistant","truncationParent":"removed","content":[{"type":"tool_use","id":"old","name":"read_file"}]},
{"role":"assistant","content":[{"type":"tool_use","name":"execute_command","id":"cmd","input":{"command":"sensitive"}},{"type":"tool_use","name":"read_file","id":"read"}]},
{"role":"user","content":[{"type":"tool_result","tool_use_id":"cmd","is_error":true,"content":"sensitive"},{"type":"tool_result","tool_use_id":"read","is_error":false}]},
{"role":"assistant","content":[{"type":"tool_use","name":"attempt_completion","id":"final","input":{"result":"sensitive"}}]}
]`
	path := extraFixture(t, root, rel, body)
	rows, _, err := readAgent(t, "kilocode", root, path, Cursor{})
	if err != nil || len(rows) != 2 || rows[0].CWD != "/work" {
		t.Fatal("fixture not visible", err)
	}
	session := rows[0].Session
	summarize := func(session, project, data string) (ToolSummary, error) {
		return archiveSummary(t, "kilocode", session, project, root, rel, data)
	}
	got, err := summarize(session, "/work", body)
	if err != nil || got.Calls != 2 || got.Unknown != 0 || got.Partial || len(got.Groups) != 2 || got.Groups[0].Failed != 1 || got.Groups[1].Succeeded != 1 {
		t.Fatal(got, err)
	}
	for _, tc := range []struct{ session, project, body string }{
		{"abc", "/work", body}, {session, "/other", body}, {session, "/work", strings.TrimSuffix(body, "]")}, {session, "/work", body + "[]"},
	} {
		if got, err := summarize(tc.session, tc.project, tc.body); err == nil || got.Calls != 0 {
			t.Fatal("unverified Kilo task", got, err)
		}
	}
	extraFixture(t, root, "tasks/abc/history_item.json", `{"workspace":"/other"}`)
	if _, err := summarize(session, "/work", body); err == nil {
		t.Fatal("ignored workspace metadata")
	}
	if got, err := summarize(session, "/other", body); err != nil || got.Calls != 2 {
		t.Fatal("missing workspace metadata", got, err)
	}
	const legacy = `[{"role":"assistant","content":"<execute_command><command>sensitive</command></execute_command>"},
{"role":"assistant","content":[{"type":"tool_use","name":"read_file"},{"type":"tool_use","id":"bad","cwd":"/work","name":"read_file"}]}]`
	if got, err := summarize(session, "/other", legacy); err != nil || got.Calls != 0 || !got.Partial {
		t.Fatal("guessed unverified call", got, err)
	}
	if _, err := summarize(session, "/other", "[]"); err == nil {
		t.Fatal("accepted an empty task")
	}
	extraFixture(t, root, "tasks/abc/history_item.json", `{"workspace":"/other","parentTaskId":"parent"}`)
	if _, err := summarize(session, "/other", body); err == nil {
		t.Fatal("child task claimed parent scope")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (&toolTally{}).archiveTools(ctx, "kilocode", session, "/work", ToolInput{}); err != context.Canceled {
		t.Fatal(err)
	}
}
