package native

import (
	"strings"
	"testing"
)

func TestToolSummaryEditorScope(t *testing.T) {
	const cli = `{"role":"user","message":{"content":"question"}}
{"role":"assistant","message":{"content":[{"type":"tool_use","name":"Read"},{"type":"tool_use","name":"Read"}]}}
{"role":"assistant","isMeta":true,"message":{"content":[{"type":"tool_use","name":"Read"}]}}
{"role":"assistant","cwd":"/b","message":{"content":[{"type":"tool_use","name":"Read"}]}}
{"role":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}
`
	source := ToolInput{Root: t.TempDir(), RelativePath: "agent-transcripts/s/s.jsonl", Stamp: "1|cursor-turn-v1:" + key("/a")}
	read := func(host, session, project, body string) (ToolSummary, error) {
		source.ReadSeeker = strings.NewReader(body)
		return SummarizeTools(t.Context(), host, session, project, []ToolInput{source})
	}
	got, err := read("cursor", "s", "/a", cli)
	if err != nil || got.Calls != 2 || got.Unknown != 2 {
		t.Fatal(got, err)
	}
	if got, err = read("cursor", "other", "/a", cli); err == nil || got.Calls != 0 {
		t.Fatal(got, err)
	}
	source.RelativePath = "agent-transcripts/s/subagents/s.jsonl"
	if got, err = read("cursor", "s", "/a", cli); err == nil || got.Calls != 0 {
		t.Fatal(got, err)
	}
	source.RelativePath = "brain/s/.system_generated/logs/transcript.jsonl"
	source.Stamp = ""
	const ag = `{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","workspacePaths":["/a"]}
{"type":"USER_INPUT","step_index":1,"content":"user"}
{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":2,"tool_calls":[{"name":"run_command"},{"name":"search_web"}]}
{"type":"RUN_COMMAND","status":"COMPLETED"}
{"type":"ERROR_MESSAGE","content":"PRIVATE"}
{"type":"PLANNER_RESPONSE","source":"MODEL","step_index":2,"tool_calls":[{"name":"run_command"},{"name":"search_web"}]}
`
	got, err = read("antigravity", "s", "/a", ag)
	if err != nil || got.Calls != 2 || len(got.Groups) != 2 || got.Groups[0].Succeeded != 1 || got.Groups[1].Failed != 1 {
		t.Fatal(got, err)
	}
	if got, err = read("antigravity", "s", "/b", ag); err == nil || got.Calls != 0 {
		t.Fatal(got, err)
	}
}
