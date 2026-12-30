package native

import (
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Cover both generations of Qwen Work and the IDE's linear Quest log.
// The row metadata can reflect a migration, but the persisted session is
// identified by the same transcript stem in both locations.
func TestCLIProjectLayouts(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ host, base string }{
		{"qoder", ".qoder"}, {"qwen_work", ".qwenworkcn"}, {"qwen_work", ".qoderworkcn"},
	} {
		t.Run(tc.base, func(t *testing.T) {
			bucket := filepath.Join(tc.base, "projects", "old-qoderworkcn-project")
			task := filepath.Join(bucket, "transcript", "task-1.session.execution.jsonl")
			rows, _, err := readExportFixture(t, tc.host, root, task, `{"type":"user","sessionId":"renamed","uuid":"u","message":{"content":"question"}}
{"type":"assistant","uuid":"a","message":{"content":[{"type":"text","text":"hidden","hidden":true},{"type":"text","text":"answer"}]}}
{"type":"relocated","relocatedCwd":"/moved"}
{"type":"worktree-state","worktreeSession":{"worktreePath":"/branch"}}
`, Cursor{})
			if err != nil || len(rows) != 2 || rows[0].Session != "task-1.session.execution" || rows[0].CWD != "/branch" || rows[1].Text != "answer" || rows[1].Parent != "u" {
				t.Fatalf("unlinked Quest: %+v %v", rows, err)
			}
			path := filepath.Join(bucket, "shared.jsonl")
			rows, _, err = readExportFixture(t, tc.host, root, path, `{"type":"user","sessionId":"renamed","uuid":"u","message":{"content":"question"}}
{"type":"assistant","uuid":"old","parentUuid":"u","message":{"content":"discarded"}}
{"type":"assistant","uuid":"active","parentUuid":"u","message":{"content":"answer"}}
{"type":"active-leaf","leafUuid":"active"}
`, Cursor{})
			if err != nil || len(rows) != 2 || rows[0].Session != "shared" || rows[1].Session != "shared" || rows[1].Text != "answer" {
				t.Fatalf("active branch: %+v %v", rows, err)
			}
			for _, name := range []string{"session/state/log.jsonl", "session/memory/memory.jsonl", "session/subagents/workflows/wf_123/journal.jsonl", "session/subagents/other.jsonl", "session/state.json", "session.meta.json", "agent-dead.jsonl"} {
				if matchExtension(tc.host, filepath.Join(bucket, name)) {
					t.Fatalf("accepted unrelated sidecar %s", name)
				}
			}
		})
	}
}

func TestCLIProjectSubagents(t *testing.T) {
	const first = `{"type":"user","uuid":"u","parentUuid":"dispatch","sessionId":"parent","isSidechain":true,"message":{"content":"task"}}
`
	const next = `{"type":"assistant","uuid":"a","parentUuid":"u","sessionId":"parent","isSidechain":true,"message":{"content":"result"}}
`
	for _, host := range []string{"workbuddy", "codebuddy", "qoder", "qwen_work"} {
		t.Run(host, func(t *testing.T) {
			root := t.TempDir()
			for _, tail := range []string{"agent-a.jsonl", "workflows/wf_1/agent-a.jsonl"} {
				path := filepath.Join("projects", "demo", "parent", "subagents", tail)
				all, _, err := readExportFixture(t, host, root, path, first+next, Cursor{})
				if err != nil || len(all) != 2 || all[0].Session != "parent/agent-a" || all[1].Session != all[0].Session || !all[0].Subagent || !all[1].Subagent || all[1].Text != "result" {
					t.Fatalf("child: %+v %v", all, err)
				}
				if host == "codebuddy" || host == "workbuddy" {
					a, start, err := readExportFixture(t, host, root, path, first, Cursor{})
					if err != nil || start.Offset != int64(len(first)) {
						t.Fatalf("lost checkpoint: %+v %v", start, err)
					}
					b, _, err := readExportFixture(t, host, root, path, first+next, start)
					if err != nil || !reflect.DeepEqual(all, append(a, b...)) {
						t.Fatalf("resumed child: %+v %v", b, err)
					}
				}
			}
			main, _, err := readExportFixture(t, host, root, "projects/demo/parent.jsonl", first+next, Cursor{})
			if err != nil || len(main) != 0 {
				t.Fatalf("parent repeated child: %+v %v", main, err)
			}
		})
	}
}

func TestCLIKimiGrokLayout(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"sessions/wd_a/session_a/agents/main/context.jsonl", "sessions/wd_a/other/agents/main/wire.jsonl", "sessions/wd_a/session_a/agents/sidecar/sub/wire.jsonl", "session_index.jsonl"} {
		if matchCLISource("kimi", filepath.Join(root, bad)) {
			t.Fatalf("accepted %s", bad)
		}
	}
	for _, bad := range []string{"sessions/group/id/chat_history.jsonl", "sessions/group/prompt_history.jsonl", "sessions/group/id/subagents/child/updates.jsonl", "sessions/group/id/events.jsonl"} {
		if matchCLISource("grok", filepath.Join(root, bad)) {
			t.Fatalf("accepted %s", bad)
		}
	}
	const task = `{"type":"turn.prompt","origin":{"kind":"system_trigger","name":"subagent"},"input":"task"}
`
	path := cliFixture(t, root, "sessions/wd_a/ses_ab/agents/child/wire.jsonl", task)
	got, _ := cliRead(t, "kimi", root, path, Cursor{})
	if len(got) != 1 || !got[0].Subagent || got[0].Session != "ses_ab/child" {
		t.Fatalf("migrated child: %+v", got)
	}
	path = cliFixture(t, root, "sessions/wd_a/ses_ab/agents/main/wire.jsonl", task)
	if got, _ := cliRead(t, "kimi", root, path, Cursor{}); len(got) != 0 {
		t.Fatal("internal task appeared in main session")
	}

	const body = `{"timestamp":1735000000,"params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}}}
`
	cwd := filepath.Join(root, "some project")
	bucket := filepath.Join("sessions", strings.ReplaceAll(url.PathEscape(cwd), ":", "%3A"))
	path = cliFixture(t, root, filepath.Join(bucket, "chat", "updates.jsonl"), body)
	got, _ = cliRead(t, "grok", root, path, Cursor{})
	if len(got) != 1 || got[0].CWD != cwd {
		t.Fatalf("encoded bucket: %+v", got)
	}
	override := filepath.Join(root, "override")
	cliFixture(t, root, filepath.Join(bucket, ".cwd"), override+"\n")
	got, _ = cliRead(t, "grok", root, path, Cursor{})
	if len(got) != 1 || got[0].CWD != override {
		t.Fatalf("explicit cwd: %+v", got)
	}
	got, _ = cliRead(t, "grok", filepath.Dir(path), path, Cursor{})
	if len(got) != 1 || got[0].CWD != "" {
		t.Fatal("read workspace above selected chat")
	}
}
