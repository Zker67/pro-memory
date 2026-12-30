package native

import (
	"encoding/base32"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readExportFixture(t *testing.T, host, root, rel, body string, start Cursor) ([]Record, Cursor, error) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	var got []Record
	next, err := parseExtension(t.Context(), host, path, root, start, int64(len(body)), func(rec Record) error { got = append(got, rec); return nil })
	return got, next, err
}

func TestExportSnapshots(t *testing.T) {
	for _, tt := range []struct{ host, path, body string }{
		{"qwen_work", "sessions/conversation.json", `{"sessionId":"s","messages":[{"id":"u","role":"user","parts":[{"text":"问题"},{"type":"image","content":"hidden"}]},{"role":"tool","content":"private"},{"id":"a","role":"qwen","content":[{"type":"reasoning","text":"private"},{"type":"text","text":"答案"}],"thinking":"hidden"}]}`},
		{"grok_bot", "exports/chat.json", `{"conversationId":"s","responses":[{"responseId":"u","sender":"human","message":"问题"},{"response":{"responseId":"a","sender":"grok","message":"答案","reasoning":"private"}}]}`},
		{"opencode", "session/s.json", `{"id":"s","messages":[{"id":"u","role":"user","content":"问题"},{"id":"a","role":"assistant","content":"答案"},{"id":"h","role":"assistant","hidden":true,"content":"private"}]}`},
		{"qwen_work", "projects/demo/s.jsonl", `{"type":"user","uuid":"u","sessionId":"s","message":{"content":"问题"}}
{"type":"assistant","uuid":"a","parentUuid":"u","message":{"content":"答案"}}
`},
	} {
		t.Run(tt.host+"/"+tt.path, func(t *testing.T) {
			root := t.TempDir()
			for range 2 {
				got, _, err := readExportFixture(t, tt.host, root, tt.path, tt.body, Cursor{})
				if err != nil || len(got) != 2 || got[0].Session != "s" || got[0].ID != "u" || got[0].Role != "user" || got[0].Text != "问题" ||
					got[1].Role != "assistant" || got[1].Text != "答案" || got[1].ID != "a" {
					t.Fatalf("snapshot = %+v, %v", got, err)
				}
			}
		})
	}
}

func TestExportIncrementalAndHandoff(t *testing.T) {
	for _, host := range []string{"trae_cn", "qwen_work"} {
		root := t.TempDir()
		line := `{"id":"1","role":"user","cwd":"/app","content":"test prompt"}
`
		body := line + `{"id":"2","role":"assistant","timestamp":1730000000100,"content":"ok"}`
		got, next, err := readExportFixture(t, host, root, "session.jsonl", body, Cursor{})
		if err != nil || len(got) != 1 || next.Offset != int64(len(line)) || strings.Contains(next.State, "test prompt") {
			t.Fatalf("incomplete line: %v, %+v, %v", got, next, err)
		}
		got, _, err = readExportFixture(t, host, root, "session.jsonl", body+"\n", next)
		if err != nil || len(got) != 1 || got[0].CWD != "/app" || got[0].Timestamp != 1730000000 || got[0].ID != "2" {
			t.Fatalf("resumed = %v, %v", got, err)
		}
	}
	root := t.TempDir()
	body := `# 标题
**用户：** 问题
## Trae CN
~~~txt
User: ignored as role
~~~
答案`
	got, _, err := readExportFixture(t, "trae_cn", root, "chat.md", body, Cursor{})
	if err != nil || len(got) != 2 || got[0].Text != "问题" || got[1].Text != `~~~txt
User: ignored as role
~~~
答案` || got[0].CWD != "" || got[0].Timestamp != 0 {
		t.Fatalf("markdown = %+v, %v", got, err)
	}
	if got, _, err := readExportFixture(t, "trae_cn", root, "other.md", "no transcript", Cursor{}); err == nil || len(got) != 0 {
		t.Fatal("ordinary markdown became a turn")
	}
}

func TestExportGrokRollingCache(t *testing.T) {
	root := t.TempDir()
	data := `{"schemaVersion":1,"value":{"entries":[{"kind":"message","role":"user","id":"u","content":"visible","timestampMs":1740000000123},{"kind":"tool-call","role":"assistant","content":"hidden"},{"kind":"message","role":"user","fromAgent":{},"content":"hidden"},{"kind":"send-message","id":"a","message":{"type":"text","content":"answer"}},{"kind":"send-message","id":"b","message":{"type":"secret-request","content":"private"}}]}}`
	k := "sand.client.slice.account.privatename.transcript.replicas.chat-id"
	encoded := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte(k)))
	var id string
	for _, file := range []string{encoded + ".blob", "long.kblob"} {
		body := data
		if strings.HasSuffix(file, ".kblob") {
			body = fmt.Sprintf("%q\n%s", k, data)
		}
		got, _, err := readExportFixture(t, "grok_bot", root, filepath.Join("sand-client-persistence", file), body, Cursor{})
		if err != nil || len(got) != 2 || got[0].ID != "u" || got[0].Text != "visible" || got[0].Timestamp != 1740000000 || got[1].Text != "answer" || strings.Contains(got[0].Session, "privatename") {
			t.Fatalf("cache = %+v, %v", got, err)
		}
		if id != "" && id != got[0].Session {
			t.Fatal("storage frame changed cache identity")
		}
		id = got[0].Session
	}
	if got, _, err := readExportFixture(t, "grok_bot", root, "sand-client-persistence/other.kblob", `"sand.client.slice.account.a.roster.last-roster"
`+data, Cursor{}); err != nil || len(got) != 0 {
		t.Fatal("unrelated cache payload became a turn")
	}
}

func TestExportSourceBoundary(t *testing.T) {
	for _, path := range []string{"settings.json", "credentials.json", "oauth_creds.json", "mcp.json", "secret.json", "config.json", "accounts.json", "auth.json", "auth-token.json", "session-index.json"} {
		if matchExportSource("qwen_work", filepath.Join("projects", path)) {
			t.Fatalf("unexpected candidate: %s", path)
		}
	}
	if matchExportSource("trae_cn", "database.db") || matchExportSource("grok_bot", "sand-client-persistence/metadata.blob") {
		t.Fatal("private store matched")
	}
	root := t.TempDir()
	for _, body := range []string{`{"id":"../private"}`, `{"id":"s",`} {
		if got, _, err := readExportFixture(t, "opencode", root, "session/s.json", body, Cursor{}); err == nil || len(got) != 0 {
			t.Fatalf("invalid header accepted: %+v", got)
		}
	}
	if got, _, err := readExportFixture(t, "opencode", filepath.Join(root, "session"), "s.json", `{"id":"s"}`, Cursor{}); err == nil || len(got) != 0 {
		t.Fatal("read message outside session grant")
	}
}

func TestExportVisibility(t *testing.T) {
	root := t.TempDir()
	data := `{"conversationId":"s","responses":[
		{"hidden":true,"response":{"sender":"grok","message":"private"}},
		{"sender":"grok","channel":"analysis","message":"private"},
		{"role":"user","type":"tool_result","content":"private"},
		{"role":"assistant","parts":[{"type":"text","synthetic":true,"text":"private"},{"type":"text","text":"visible"}]}
	]}`
	got, _, err := readExportFixture(t, "grok_bot", root, "exports/chat.json", data, Cursor{})
	if err != nil || len(got) != 1 || got[0].Text != "visible" {
		t.Fatalf("filtered transcript = %+v, %v", got, err)
	}
	if got, _, err := readExportFixture(t, "opencode", root, "session/s.json", `{"hidden":true,"messages":[{"role":"user","content":"private"}]}`, Cursor{}); err != nil || len(got) != 0 {
		t.Fatal("read hidden session")
	}
}
