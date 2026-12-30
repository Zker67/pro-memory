package native

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolSummaryJournals(t *testing.T) {
	const pi = `{"type":"session","id":"s","cwd":"/a","version":3}
{"type":"message","id":"q","message":{"role":"user","content":"Question"}}
{"type":"message","id":"call","parentId":"q","message":{"role":"assistant","content":[{"type":"toolCall","id":"a","name":"run_terminal_cmd","arguments":"PRIVATE"}]}}
{"type":"message","id":"result","parentId":"call","message":{"role":"toolResult","toolCallId":"a","isError":true,"content":"PRIVATE"}}
`
	const abandoned = `{"type":"message","id":"old","parentId":"q","message":{"role":"assistant","content":[{"type":"toolCall","id":"z","name":"read"}]}}
`
	const buddy = `{"type":"message","role":"user","sessionId":"s","cwd":"/a","content":"Question"}
{"type":"function_call","callId":"a","name":"exec","arguments":"PRIVATE"}
{"type":"function_call_result","callId":"a","status":"failed","output":{"text":"PRIVATE"}}
{"type":"function_call","callId":"b","name":"Read","isSidechain":true}
{"type":"function_call","callId":"c","name":"Read","sessionId":"other"}
`
	const harness = `{"type":"session","version":4,"id":"s","cwd":"/a"}
{"type":"assistant/message","seq":0,"data":{"message":{"content":[{"type":"tool-call","name":"exec_command","id":"a","arguments":"PRIVATE"}]}}}
{"type":"tool/result","seq":1,"data":{"message":{"toolCallId":"a","isError":true,"content":"PRIVATE"}}}
`
	for _, test := range []struct{ host, path, session, text string }{
		{"pi", "s.jsonl", "s", pi},
		{"omp", "s.jsonl", "s", `{"type":"title"}` + "\n" + pi},
		{"openclaw", "s.jsonl", "s", strings.Replace(pi, `{"type":"message","id":"call"`, abandoned+`{"type":"message","id":"call"`, 1)},
		{"finch", "s.jsonl", "s", `{"kind":"header","id":"s","cwd":"/a","parentSessionId":"parent"}
{"kind":"entry","id":"copy","type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"copied","name":"Read"}]}}
{"kind":"entry","id":"cut","parentId":"copy","type":"custom","customType":"finch.session_fork_committed","data":{"entryId":"copy"}}
[{"kind":"entry","id":"call","parentId":"cut","type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"a","name":"bash"}]}},{"kind":"entry","id":"result","parentId":"call","type":"message","message":{"role":"toolResult","toolCallId":"a","isError":true,"content":"PRIVATE"}}]
{"kind":"entry","id":"old","parentId":"cut","type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"other","name":"Read"}]}}
{"kind":"value","op":"set","namespace":"pi.branch.tip","key":"main","value":"result"}
`},
		{"workbuddy", "s.jsonl", "s", buddy},
		{"codebuddy", "s.jsonl", "s", buddy},
		{"factory", "s.jsonl", "s", `{"type":"session_start","session":{"id":"s","cwd":"/a","parent":"old","forkedAtMessageId":"cut"}}
{"type":"message","id":"cut","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","id":"copied"}]}}
{"type":"message","message":{"role":"assistant","content":[{"type":"tool_use","name":"Execute","id":"a","input":"PRIVATE"}]}}
{"type":"message","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"PRIVATE"}]}}
{"type":"message","cwd":"/foreign","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","id":"other"}]}}
`},
		{"deepseek_harness", "session.v4.jsonl", "s", harness},
		{"deepseek_harness", "session.v3.jsonl", "s", strings.NewReplacer(`"version":4`, `"version":3`, `{"toolCallId":"a","isError":true,"content":"PRIVATE"}`, `{"content":[{"type":"tool-result","toolCallId":"a","isError":true}]}`).Replace(harness)},
		{"craft", "ws/sessions/s/session.jsonl", "ws/sessions/s", `{"workingDirectory":"/a","branchFromMessageId":"copied"}
{"type":"tool","toolName":"Read","id":"copied"}
{"type":"tool","toolName":"bash","toolUseId":"a","toolStatus":"error","toolResult":"PRIVATE"}`},
		{"qoder", "s.jsonl", "s", `{"type":"user","uuid":"u","cwd":"/a","message":{"content":"question"}}
{"type":"assistant","uuid":"one","parentUuid":"u","message":{"id":"r","content":[{"type":"tool_use","id":"a","name":"Bash","input":"PRIVATE"}]}}
{"type":"user","uuid":"result","parentUuid":"one","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true}]}}
{"type":"assistant","uuid":"two","parentUuid":"u","message":{"id":"r","content":"answer"}}
{"type":"assistant","uuid":"abandoned","parentUuid":"u","message":{"id":"other","content":[{"type":"tool_use","id":"other","name":"Read"}]}}
{"type":"active-leaf","leafUuid":"two"}
`},
	} {
		t.Run(test.host, func(t *testing.T) {
			if !ToolSummarySupported(test.host) {
				t.Fatal("not supported")
			}
			read := func(session, project string) (ToolSummary, error) {
				return SummarizeTools(t.Context(), test.host, session, project, []ToolInput{{ReadSeeker: strings.NewReader(test.text), RelativePath: test.path}})
			}
			got, err := read(test.session, "/a")
			if err != nil || got.Partial || got.Calls != 1 || got.Unknown != 0 || len(got.Groups) != 1 || got.Groups[0].Label != commandGroup || got.Groups[0].Failed != 1 {
				t.Fatalf("got %+v %v", got, err)
			}
			encoded, _ := json.Marshal(got)
			if strings.Contains(string(encoded), "PRIVATE") {
				t.Fatal("untrusted content returned")
			}
			for _, scope := range [][2]string{{"foreign", "/a"}, {test.session, "/elsewhere"}} {
				if got, err = read(scope[0], scope[1]); err == nil || got.Calls != 0 {
					t.Fatalf("wrong scope %+v", got)
				}
			}
		})
	}
}

func TestToolSummaryStatusAndScopes(t *testing.T) {
	const buddy = `{"type":"function_call","cwd":"/a","sessionId":"s","callId":"a","name":"read_file_v2"}
{"type":"function_call_result","callId":"a","status":"in_progress","isError":false}
{"type":"function_call","callId":"b","name":"semantic_search"}
{"type":"function_call_result","callId":"b","status":"completed"}
{"type":"function_call","callId":"c","name":"apply_diff"}
{"type":"function_call_result","callId":"c","output":"PRIVATE"}
{"type":"function_call","callId":"d","name":"read","cwd":"/b"}
{"type":"function_call","callId":"e","name":"read"}
`
	got, err := SummarizeTools(t.Context(), "workbuddy", "s", "/a", toolInputs(buddy, buddy))
	if err != nil || got.Calls != 3 || got.Unknown != 2 || len(got.Groups) != 3 || got.Groups[1].Succeeded != 1 || got.Groups[0].Label != "读取文件" || got.Groups[1].Label != "搜索代码" || got.Groups[2].Label != "编辑文件" {
		t.Fatalf("status %+v %v", got, err)
	}
	for _, tc := range []struct{ host, path, text string }{
		{"factory", "s.jsonl", `{"type":"session_start","id":"s","cwd":"/a","callingSessionId":"other"}`},
		{"deepseek_harness", "session.v4.jsonl", `{"type":"session","id":"s","cwd":"/a","version":4,"isSeeded":true}`},
		{"finch", "s.jsonl", `{"kind":"header","id":"s","cwd":"/a","parentSessionId":"other"}`},
		{"pi", "s.jsonl", `{"type":"session","id":"s","cwd":"/a","version":999}`},
		{"codebuddy", "parent/subagents/agent-s.jsonl", buddy},
	} {
		got, err = SummarizeTools(t.Context(), tc.host, "s", "/a", []ToolInput{{ReadSeeker: strings.NewReader(tc.text), RelativePath: tc.path}})
		if err == nil || got.Calls != 0 {
			t.Errorf("unverified %s %+v", tc.host, got)
		}
	}
}
