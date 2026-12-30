package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

// Go through the collector and the granted history view so differences in
// path-derived identities, stamp suffixes and source aliases are visible.
func TestHistoryToolsClientSources(t *testing.T) {
	svc, base := openTest(t)
	cfg := svc.Config()
	roots := map[string]string{}
	cfg.Collector.Roots = roots
	const pi = `{"type":"session","id":"s","version":3,"cwd":%q}
{"type":"message","id":"u","message":{"role":"user","content":"question"}}
{"type":"message","id":"a","parentId":"u","message":{"role":"assistant","content":[{"type":"toolCall","name":"read","id":"call","arguments":{"path":"PRIVATE"}}]}}
{"type":"message","id":"r","parentId":"a","message":{"role":"toolResult","toolCallId":"call","isError":false,"content":"PRIVATE"}}
`
	const buddy = `{"type":"message","id":"u","role":"user","sessionId":"s","cwd":%q,"content":"question"}
{"type":"function_call","callId":"call","name":"read","arguments":"PRIVATE"}
{"type":"function_call_result","callId":"call","status":"completed","output":"PRIVATE"}
`
	const qoder = `{"type":"user","uuid":"u","cwd":%q,"message":{"role":"user","content":"question"}}
{"type":"assistant","uuid":"a","parentUuid":"u","message":{"role":"assistant","content":[{"type":"tool_use","id":"call","name":"Read","input":"PRIVATE"}]}}
{"type":"user","uuid":"r","parentUuid":"a","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call","is_error":false,"content":"PRIVATE"}]}}
`
	for host, body := range map[string]string{
		"grok": `{"params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}}}
{"params":{"update":{"sessionUpdate":"tool_call","toolCallId":"a","title":"Read","rawInput":"PRIVATE"}}}
{"params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","content":"PRIVATE"}}}
{"params":{"update":{"sessionUpdate":"turn_completed"}}}
`,
		"kiro": `{"id":"u","payload":{"type":"user","content":"question"}}
{"id":"a","payload":{"type":"tool_call","toolName":"read","toolCallId":"a","args":"PRIVATE"}}
{"id":"b","payload":{"type":"tool_result","toolCallId":"a","success":true,"content":"PRIVATE"}}
`,
		"pi": pi, "omp": pi, "openclaw": pi, "workbuddy": buddy, "codebuddy": buddy, "qoder": qoder, "qwen_work": qoder, "qwen_legacy": qoder,
		"finch": `{"kind":"header","id":"s","cwd":%q}
{"kind":"entry","id":"u","type":"message","message":{"role":"user","content":"question"}}
{"kind":"entry","id":"a","type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"call","name":"Read","arguments":"PRIVATE"}]}}
{"kind":"entry","id":"r","type":"message","message":{"role":"toolResult","toolCallId":"call","isError":false,"content":"PRIVATE"}}
`,
		"deepseek_harness": `{"type":"session","version":4,"id":"s","cwd":%q}
{"type":"user/message","seq":0,"data":{"id":"u","source":{"kind":"user"},"content":"question"}}
{"type":"assistant/message","seq":1,"data":{"message":{"content":[{"type":"tool-call","name":"read","id":"call","arguments":"PRIVATE"}]}}}
{"type":"tool/result","seq":2,"data":{"message":{"toolCallId":"call","isError":false,"content":"PRIVATE"}}}
`,
		"craft": `{"workingDirectory":%q}
{"type":"user","id":"u","content":"question"}
{"type":"tool","id":"call","toolName":"Read","toolStatus":"completed","toolResult":"PRIVATE"}
`,
		"factory": `{"type":"session_start","id":"s","cwd":%q}
{"type":"message","id":"u","message":{"role":"user","content":"question"}}
{"type":"message","id":"a","message":{"role":"assistant","content":[{"type":"tool_use","id":"call","name":"Read","input":"PRIVATE"}]}}
{"type":"message","id":"r","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call","is_error":false,"content":"PRIVATE"}]}}
`,
	} {
		root, rel := filepath.Join(base, host), "s.jsonl"
		switch host {
		case "grok":
			rel = "bucket/s/updates.jsonl"
		case "kiro":
			rel = "sessions/bucket/s/messages.jsonl"
		case "craft":
			rel = "work/sessions/s/session.jsonl"
		case "deepseek_harness":
			rel = "session.v4.jsonl"
		case "qwen_work", "qwen_legacy", "qoder":
			root = filepath.Join(root, "projects")
			rel = "bucket/" + host + ".jsonl"
		case "openclaw":
			rel = "main/sessions/s.jsonl"
		}
		roots[host] = root
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if host == "grok" {
			side := filepath.Join(filepath.Dir(path), "summary.json")
			if err := os.WriteFile(side, []byte(fmt.Sprintf(`{"info":{"cwd":%q}}`, base)), 0600); err != nil {
				t.Fatal(err)
			}
		} else if host == "kiro" {
			side := filepath.Join(filepath.Dir(path), "session.json")
			if err := os.WriteFile(side, []byte(fmt.Sprintf(`{"workspacePaths":[%q]}`, base)), 0600); err != nil {
				t.Fatal(err)
			}
		} else {
			body = fmt.Sprintf(body, base)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	for host := range roots {
		if err := svc.RescanSource(t.Context(), host); err != nil {
			t.Errorf("%s %v", host, err)
		}
	}
	page, err := svc.History(t.Context(), HistoryFilter{Project: base})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, thread := range page.Threads {
		seen[thread.Host] = true
		got, err := svc.HistoryTools(t.Context(), thread)
		if err != nil || got.Calls != 1 || got.Partial || len(got.Groups) != 1 || got.Groups[0].Succeeded != 1 {
			t.Errorf("%s %+v %v", thread.Host, got, err)
		}
		// The transcript did not change, but its session metadata moved the
		// workspace. A stale selection must not authorize the new project.
		if thread.Host == "kiro" || thread.Host == "grok" {
			rel, format := "sessions/bucket/s/session.json", `{"workspacePaths":[%q]}`
			if thread.Host == "grok" {
				rel, format = "bucket/s/summary.json", `{"info":{"cwd":%q}}`
			}
			if err := os.WriteFile(filepath.Join(roots[thread.Host], rel), []byte(fmt.Sprintf(format, filepath.Join(base, "other"))), 0600); err != nil {
				t.Fatal(err)
			}
			if got, err = svc.HistoryTools(t.Context(), thread); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
				t.Fatalf("stale metadata %s %+v %v", thread.Host, got, err)
			}
		}
	}
	for host := range roots {
		if !seen[host] || !HistoryToolsSupported(host+"@alt") {
			t.Errorf("missing %s", host)
		}
	}
	if page, err := svc.History(t.Context(), HistoryFilter{Query: "PRIVATE"}); err != nil || len(page.Threads) != 0 {
		t.Fatal("tool contents reached search", err)
	}
}
