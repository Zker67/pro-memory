package native

import (
	"encoding/base32"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func summarizeChat(t *testing.T, host, session, project, path, data, meta string) (ToolSummary, error) {
	t.Helper()
	input := ToolInput{Root: t.TempDir(), RelativePath: filepath.FromSlash(path), ReadSeeker: strings.NewReader(data)}
	if meta != "" {
		input.Metadata = strings.NewReader(meta)
	}
	out, err := SummarizeTools(t.Context(), host, session, project, []ToolInput{input})
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "PRIVATE") || err != nil && strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal("chat summary disclosed a controlled value")
	}
	return out, err
}

func TestChatToolsGrokBot(t *testing.T) {
	const key = "sand.client.slice.account.PRIVATE.transcript.replicas.thread"
	const data = `{"schemaVersion":1,"value":{"entries":[
		{"kind":"message","seq":5,"id":"u","role":"user","content":"PRIVATE"},
		{"kind":"tool-call","id":"a","name":"read_file","status":"running","summary":"PRIVATE"},
		{"kind":"tool-call","id":"a","name":"read_file","status":"completed"},
		{"kind":"tool-call","id":"b","name":"mcp__PRIVATE","status":"error"},
		{"kind":"tool-call","id":"bad1","name":"read","fromAgent":{}},
		{"kind":"tool-call","id":"bad2","name":"read","fromUser":{}},
		{"kind":"tool-call","id":"bad3","name":"read","toAgent":{}},
		{"kind":"tool-call","id":"bad4","name":"read","hidden":true},
		{"kind":"tool-call","id":"bad5","name":"read","isPartial":true},
		{"kind":"notice","id":"bad6","name":"bash","text":"PRIVATE"}
	]}}`
	session := grokReplicaKey(key)
	header := `"` + key + `"` + "\n"
	blob := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte(key))) + ".blob"
	const dir = "sand-client-persistence/"
	for path, body := range map[string]string{dir + blob: data, dir + "long.kblob": header + data} {
		got, err := summarizeChat(t, "grok_bot", session, store.HistoryUnassigned, path, body, "")
		if err != nil || !got.Partial || got.Calls != 2 || got.Unknown != 0 || len(got.Groups) != 2 ||
			got.Groups[0].Succeeded != 1 || got.Groups[1].Failed != 1 {
			t.Fatalf("replica summary: %+v, %v", got, err)
		}
	}
	for _, bad := range []struct{ id, project, file, body string }{
		{"other", store.HistoryUnassigned, dir + blob, data},
		{session, "/project", dir + blob, data},
		{session, store.HistoryUnassigned, "unsupported.json", data},
		{session, store.HistoryUnassigned, dir + "bad.kblob", `"sand.client.slice.account.PRIVATE.roster.last-roster"` + "\n" + data},
		{session, store.HistoryUnassigned, dir + blob, data + "{}"},
		{session, store.HistoryUnassigned, dir + blob, strings.Replace(data, "Version\":1", "Version\":2", 1)},
	} {
		if _, err := summarizeChat(t, "grok_bot", bad.id, bad.project, bad.file, bad.body, ""); err == nil {
			t.Fatal("unverified replica was accepted")
		}
	}
}

func TestChatToolsDoubao(t *testing.T) {
	const path = "task/agents/m_test/system/trajectory.jsonl"
	const session = "task/m_test"
	const data = `{"role":"assistant","content":"PRIVATE","tool_calls":[{"id":"a","function":{"name":"bash","arguments":{"cmd":"PRIVATE"}}},{"id":"b","name":"read_file"},{"id":"c","function":{"name":"PRIVATE"}},{"id":"x","hidden":true,"name":"ls"}]}
{"role":"tool","tool_call_id":"b","content":"PRIVATE error"}
{"role":"tool","tool_call_id":"a","is_error":false,"content":"PRIVATE failed"}
{"role":"tool","tool_call_id":"c","status":"failed","content":"PRIVATE"}
{"role":"assistant","parentToolUseId":"x","tool_calls":[{"id":"d","name":"ls"}]}
{"role":"assistant","isStreaming":true,"tool_calls":[{"id":"e","name":"ls"}]}
{"role":"assistant","hidden":true,"tool_calls":[{"id":"f","name":"ls"}]}
{"role":"user","tool_calls":[{"id":"g","name":"ls"}]}
`
	for _, tc := range []struct{ id, file, meta string }{
		{session, path, ""},
		{"task/legacy", "task/agents/legacy/system/trajectory.jsonl", "- Role: main\n## [2026-10-11T12:34:56Z] request\nPRIVATE\n- Role: assistant\n"},
	} {
		got, err := summarizeChat(t, "doubao", tc.id, store.HistoryUnassigned, tc.file, data, tc.meta)
		if err != nil || got.Partial || got.Calls != 3 || got.Unknown != 1 || len(got.Groups) != 3 ||
			got.Groups[0].Succeeded != 1 || got.Groups[0].Label != commandGroup || got.Groups[2].Failed != 1 {
			t.Fatalf("trajectory summary: %+v, %v", got, err)
		}
	}
	for _, bad := range []struct{ id, project, file, body, meta string }{
		{"other", store.HistoryUnassigned, path, data, ""},
		{session, "/project", path, data, ""},
		{session, store.HistoryUnassigned, "../" + path, data, ""},
		{session, store.HistoryUnassigned, path, data, "- Role: assistant\n"},
		{"task/o_test", store.HistoryUnassigned, "task/agents/o_test/system/trajectory.jsonl", data, ""},
		{session, store.HistoryUnassigned, path, strings.TrimSuffix(data, "\n"), ""},
	} {
		if got, err := summarizeChat(t, "doubao", bad.id, bad.project, bad.file, bad.body, bad.meta); err == nil || got.Calls != 0 {
			t.Fatal("unverified trajectory was accepted")
		}
	}
}
