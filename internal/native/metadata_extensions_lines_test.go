package native

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionMetadataHeadersAndSidecars(t *testing.T) {
	for _, tc := range []struct {
		host, name, body, side, data string
		want                         SessionMetadata
	}{
		{"kimi", "sessions/wd_example/session_k/agents/main/wire.jsonl", `{"type":"turn.prompt","input":"Hello"}`,
			"sessions/wd_example/session_k/state.json", `{"title":"Renamed","customTitle":"Old","isCustomTitle":true}`,
			SessionMetadata{Session: "session_k", Title: "Renamed"}},
		{"kiro", "kiro/s.jsonl", `{"kind":"Prompt","data":{"content":[{"kind":"text","data":"Hello"}]}}`,
			"kiro/s.json", `{"title":"Fix CI","session_state":{"rts_model_state":{"model_info":{"model_id":"model-k"}}}}`,
			SessionMetadata{Session: "s", Title: "Fix CI", Model: "model-k"}},
		{"grok", "session/updates.jsonl", `{"params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Hello"}}}}`,
			"session/summary.json", `{"generated_title":"Triage","current_model_id":"g","head_branch":"main"}`,
			SessionMetadata{Session: "session", Title: "Triage", Model: "g", GitBranch: "main"}},
		{"kilocode", "tasks/test/api_conversation_history.json", `[{"role":"user","content":"<task>Question</task>"}]`,
			"tasks/test/history_item.json", `{"task":"Review","tokensIn":7,"tokensOut":2,"cacheWrites":3}`,
			SessionMetadata{Session: kiloSessionID("test"), Title: "Review", Tokens: 12}},
		{"craft", "team/sessions/demo/session.jsonl", `{"name":"Review","model":"pi/test","triggeredBy":{},"tokenUsage":{"totalTokens":10}}
{"type":"user","id":"q","content":"Hello"}`, "", "",
			SessionMetadata{Session: "team/sessions/demo", Title: "Review", Model: "test", Tokens: 10, Source: "automation"}},
		{"omp", "test.jsonl", `{"type":"title","title":"Plan"}
{"type":"session","version":3,"id":"s"}
{"type":"message","id":"a","message":{"role":"assistant","content":"Answer","model":"model-a"}}
{"type":"message","id":"b","message":{"role":"assistant","content":"Hidden","runtimeContextCarrier":true,"model":"hidden"}}`, "", "",
			SessionMetadata{Session: "s", Title: "Plan", Model: "model-a"}},
		{"pi", "test.jsonl", `{"type":"session","version":3,"id":"s"}
{"type":"session_info","name":"Design"}
{"type":"model_change","modelId":"model-p"}
{"type":"message","id":"a","message":{"role":"user","content":"Hello"}}`, "", "",
			SessionMetadata{Session: "s", Title: "Design", Model: "model-p"}},
	} {
		t.Run(tc.host, func(t *testing.T) {
			root := t.TempDir()
			if tc.side != "" {
				extraFixture(t, root, tc.side, tc.data)
			}
			body := tc.body + "\n"
			path := extraFixture(t, root, tc.name, body)
			parse := parseCLISource
			switch tc.host {
			case "kilocode":
				parse = parseAgentSource
			case "craft":
				parse = parseDesktopSource
			case "omp", "pi":
				parse = parseLineSource
			}
			live, old := metadataSet{}, metadataSet{}
			var id string
			next, err := parse(live.context(t.Context()), tc.host, path, root, Cursor{}, int64(len(body)), func(r Record) error {
				id = r.Session
				return nil
			})
			if err != nil || id != tc.want.Session || live[id] != tc.want || len(live) != 1 || strings.Contains(next.State, tc.want.Title) {
				t.Fatalf("id=%q metadata=%+v err=%v", id, live, err)
			}
			if err := backfillExtensionMetadata(old.context(t.Context()), tc.host, root, path); err != nil || old[id] != tc.want || len(old) != 1 {
				t.Fatalf("header-only recovery: %+v, %v", old, err)
			}
			if tc.host == "kimi" {
				narrow := metadataSet{}
				if err := backfillExtensionMetadata(narrow.context(t.Context()), tc.host, filepath.Dir(path), path); err != nil || len(narrow) != 0 {
					t.Fatalf("Kimi accessed ungranted parent state: %+v, %v", narrow, err)
				}
			}
		})
	}
}

func TestExtensionMetadataManualTitlePrecedence(t *testing.T) {
	root := t.TempDir()
	const first = `{"type":"custom-title","customTitle":"User title"}
{"type":"message","role":"user","content":"Hello"}
`
	const rest = `{"type":"ai-title","aiTitle":"Generated"}
{"type":"topic","topic":"Second choice"}
{"type":"message","role":"assistant","content":"Answer","providerData":{"requestModelName":"test"}}
`
	path := extraFixture(t, root, "projects/test/s.jsonl", first+rest)
	m := metadataSet{}
	ctx := m.context(t.Context())
	skip := func(Record) error { return nil }
	start, err := parseCLISource(ctx, "codebuddy", path, root, Cursor{}, int64(len(first)), skip)
	if err != nil || strings.Contains(start.State, "User title") || m["s"].Title != "User title" {
		t.Fatalf("manual title: %+v, %v", m, err)
	}
	_, err = parseCLISource(ctx, "codebuddy", path, root, start, int64(len(first+rest)), skip)
	if err != nil || m["s"].Title != "User title" || m["s"].Model != "test" {
		t.Fatalf("manual title lost on resume: %+v, %v", m, err)
	}
}

func TestExtensionMetadataActiveBranchOnly(t *testing.T) {
	root := t.TempDir()
	body := `{"type":"user","uuid":"q","message":{"content":"Question"}}
{"type":"assistant","uuid":"a","parentUuid":"q","gitBranch":"main","message":{"model":"chosen","content":"Answer"}}
{"type":"assistant","uuid":"old","parentUuid":"q","gitBranch":"other","message":{"model":"abandoned","content":"Old answer"}}
{"type":"active-leaf","leafUuid":"a"}
{"type":"runtime-config","model":"fallback"}
{"type":"custom-title","customTitle":"User title"}
{"type":"ai-title","aiTitle":"Generated"}
`
	path := extraFixture(t, root, "projects/test/s.jsonl", body)
	m := metadataSet{}
	_, err := parseCLISource(m.context(t.Context()), "qoder", path, root, Cursor{}, int64(len(body)), func(Record) error { return nil })
	if err != nil || m["s"] != (SessionMetadata{Session: "s", Title: "User title", Model: "chosen", GitBranch: "main"}) {
		t.Fatalf("Qoder: %+v, %v", m, err)
	}
	body = `{"type":"session","id":"s"}
{"type":"message","id":"q","message":{"role":"user","content":"Question"}}
{"type":"model_change","id":"unused","parentId":"q","modelId":"abandoned"}
{"type":"session_info","id":"old","parentId":"unused","name":"Wrong branch"}
{"type":"message","id":"a","parentId":"q","message":{"role":"assistant","content":"Answer","model":"chosen"}}
`
	path = extraFixture(t, root, "agent/sessions/s.jsonl", body)
	extraFixture(t, root, "agent/sessions/sessions.json", `{"k":{"sessionId":"s","label":"Active session","model":"fallback","totalTokens":41}}`)
	m = metadataSet{}
	_, err = parseAgentSource(m.context(t.Context()), "openclaw", path, root, Cursor{}, int64(len(body)), func(Record) error { return nil })
	if err != nil || m["s"] != (SessionMetadata{Session: "s", Title: "Active session", Model: "chosen", Tokens: 41}) {
		t.Fatalf("OpenClaw: %+v, %v", m, err)
	}
}
