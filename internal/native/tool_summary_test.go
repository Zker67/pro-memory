package native

import (
	"context"
	"encoding/json"
	"errors"

	"strings"
	"testing"
)

func toolInputs(values ...string) []ToolInput {
	var out []ToolInput
	for _, v := range values {
		out = append(out, ToolInput{ReadSeeker: strings.NewReader(v)})
	}
	return out
}

func TestToolSummaryCodexBoundaries(t *testing.T) {
	const text = `{"type":"session_meta","payload":{"id":"s","cwd":"/a"}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"x","arguments":"PRIVATE"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"x","output":"Chunk ID: 9\nWall time: 0.1 seconds\nProcess exited with code 0\nOutput:\nExit code: 3\nPRIVATE"}}
{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"y","input":"PRIVATE"}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"y","output":"{\"metadata\":{\"exit_code\":1}}"}}
{"type":"response_item","payload":{"type":"function_call","name":"PRIVATE","call_id":"z"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"z","output":"Exit code: 1\nOutput:\nPRIVATE"}}
{"type":"turn_context","payload":{"cwd":"/b"}}
{"type":"response_item","payload":{"type":"function_call","name":"Read","call_id":"foreign"}}
{"type":"session_meta","payload":{"id":"other","cwd":"/a"}}
{"type":"response_item","payload":{"type":"function_call","name":"Read","call_id":"foreign2"}}
`
	got, err := SummarizeTools(t.Context(), "codex", "s", "/a", toolInputs(text, text))
	if err != nil || got.Calls != 3 || got.Unknown != 1 || len(got.Groups) != 3 || got.Groups[0].Succeeded != 1 || got.Groups[1].Failed != 1 {
		t.Fatalf("counts %+v %v", got, err)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "PRIVATE") {
		t.Fatal("untrusted content in summary")
	}
	for _, header := range []string{`{"id":"m","cwd":"/a"}`, `{"id":"s","cwd":"/b"}`, `{"id":"s","cwd":"/a","source":{"internal":"test"}}`, `{"id":"s","cwd":"/a","source":"subagent"}`} {
		input := `{"type":"session_meta","payload":` + header + "}\n" + `{"type":"response_item","payload":{"type":"function_call","name":"Read","call_id":"foreign"}}`
		if got, err := SummarizeTools(t.Context(), "codex", "s", "/a", toolInputs(input)); err == nil || got.Calls != 0 {
			t.Fatalf("accepted wrong context %+v", got)
		}
	}
}

func TestToolSummaryClaude(t *testing.T) {
	const text = `{"type":"assistant","sessionId":"s","cwd":"/a","message":{"content":[{"type":"tool_use","id":"a","name":"Read"},{"type":"tool_use","id":"b","name":"Read"},{"type":"tool_use","id":"c","name":"Grep"}]}}
{"type":"user","sessionId":"s","cwd":"/a","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true},{"type":"tool_result","tool_use_id":"b","is_error":false},{"type":"tool_use","id":"ignored","name":"Read"}]}}
{"type":"user","sessionId":"s","cwd":"/b","message":{"content":[{"type":"tool_result","tool_use_id":"c","is_error":true}]}}
{"type":"assistant","sessionId":"other","cwd":"/a","message":{"content":[{"type":"tool_use","id":"d","name":"Grep"}]}}
{"type":"assistant","sessionId":"s","cwd":"/a","isSidechain":true,"message":{"content":[{"type":"tool_use","id":"d","name":"Grep"}]}}
`
	got, err := SummarizeTools(t.Context(), "claude", "s", "/a", toolInputs(text+strings.Repeat("x", 3<<20)))
	if err != nil || !got.Partial || got.Calls != 3 || got.Unknown != 1 || len(got.Groups) != 2 || got.Groups[0].Succeeded != 1 || got.Groups[0].Failed != 1 || got.Groups[1].Failed != 0 {
		t.Fatalf("counts %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := SummarizeTools(ctx, "claude", "s", "/a", toolInputs(text)); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}

func TestToolExitCode(t *testing.T) {
	for text, want := range map[string]int{"Exit code: 0\nOutput:\nExit code: 1": 0, "Error: Exit code 2\n": 2, "exit status -1": -1} {
		if code, ok := toolExitCode(text); !ok || code != want {
			t.Errorf("unexpected %d %v", code, ok)
		}
	}
	for _, text := range []string{"Output:\nExit code: 1", "the job printed exit code 1", "Exit code 1 later"} {
		if _, ok := toolExitCode(text); ok {
			t.Errorf("quoted failure accepted %q", text)
		}
	}
}

func TestToolSummaryCategories(t *testing.T) {
	for name, want := range map[string]string{
		"Read_File_v2": "读取文件", "codebase-search": "搜索代码", "edit_file_v2_write": "编辑文件",
		"run_in_terminal": "执行命令", "google_web_search": "网页搜索", "fetch_webpage": "访问网页",
		"new_task": "子代理", "TodoWrite": "任务计划", "mcp__secret__read": "MCP 工具",
		"mcp_chrome-devtools_take_screenshot": "MCP 工具", "private-plugin": "其他工具",
	} {
		if got := toolGroup(name); got != want {
			t.Errorf("%q: %q", name, got)
		}
	}
}
