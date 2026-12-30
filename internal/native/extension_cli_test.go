package native

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func cliFixture(t *testing.T, root, path, body string) string {
	t.Helper()
	file := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func cliRead(t *testing.T, host, root, path string, start Cursor) ([]Record, Cursor) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []Record
	c, err := parseCLISource(t.Context(), host, path, root, start, info.Size(), func(rec Record) error { out = append(out, rec); return nil })
	if err != nil {
		t.Fatal(err)
	}
	return out, c
}

func TestCLIKimiWire(t *testing.T) {
	root := t.TempDir()
	wire := "sessions/wd_project/session_s/agents/main/wire.jsonl"
	cliFixture(t, root, "session_index.jsonl", `{"sessionId":"session_s","workDir":"/project"}
`)
	body := `{"type":"turn.prompt","input":"from parent"}
{"type":"forked"}
{"type":"turn.prompt","input":"background notice","origin":{"kind":"injection"}}
{"type":"context.append_message","message":{"role":"user","content":"background notice"}}
{"type":"turn.prompt","time":1735000000123,"origin":{"kind":"user"},"input":[{"type":"text","text":"question"}]}
{"type":"context.append_message","message":{"role":"user","content":"question"}}
{"type":"context.append_loop_event","event":{"type":"content.part","part":{"type":"think","text":"secret"}}}
{"type":"context.append_loop_event","time":1735000001222,"event":{"type":"content.part","part":{"type":"text","text":"first "}}}
{"type":"context.append_loop_event","event":{"type":"tool.call","args":{"body":"secret"}}}
{"type":"context.append_loop_event","event":{"type":"content.part","part":{"type":"text","text":"reply"}}}
{"type":"turn.steer","time":1735000002123,"input":"question"}
{"type":"agent.message.appended","message":{"message":{"role":"user","content":"question"}}}
{"type":"agent.message.appended","time":1735000003123,"message":{"message":{"role":"assistant","content":[{"type":"thinking","text":"secret"},{"type":"text","text":"second"}]}}}
`
	path := cliFixture(t, root, wire, body)
	rows, _ := cliRead(t, "kimi", root, path, Cursor{})
	if len(rows) != 4 || rows[0].Text != "question" || rows[1].Text != "first reply" || rows[2].Text != "question" || rows[3].Text != "second" || rows[1].Timestamp != 1735000001 || rows[0].CWD != "/project" || rows[0].ID == rows[2].ID {
		t.Fatalf("unexpected wire rows: %+v", rows)
	}
	narrow, _ := cliRead(t, "kimi", filepath.Join(root, "sessions"), path, Cursor{})
	if len(narrow) != 4 || narrow[0].CWD != "" {
		t.Fatal("read metadata above selected root")
	}
	sub := cliFixture(t, root, "sessions/old/ses_1/agents/reviewer/wire.jsonl", `{"type":"context.append_message","message":{"role":"user","content":"migrated"}}
`)
	old, _ := cliRead(t, "kimi", root, sub, Cursor{})
	if len(old) != 1 || !old[0].Subagent || old[0].Session != "ses_1/reviewer" {
		t.Fatalf("legacy/child: %+v", old)
	}
}

func TestCLIGrokReplay(t *testing.T) {
	root := t.TempDir()
	cliFixture(t, root, "session/summary.json", `{"info":{"cwd":"/client"}}`)
	body := `{"timestamp":1735000000,"params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}}}
{"timestamp":1735000001,"params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hidden"}}}}
{"timestamp":1735000002,"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello "}}}}
`
	path := cliFixture(t, root, "session/updates.jsonl", body)
	first, _ := cliRead(t, "grok", root, path, Cursor{})
	cliFixture(t, root, "session/updates.jsonl", body+`{"timestamp":1735000002,"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"world"}}}}
{"timestamp":1735000003,"params":{"update":{"sessionUpdate":"turn_completed"}}}
{"timestamp":1735000004,"params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}}}
`)
	full, _ := cliRead(t, "grok", root, path, Cursor{})
	if len(first) != 2 || len(full) != 3 || first[1].ID != full[1].ID || full[1].Text != "hello world" || full[0].ID == full[2].ID || full[2].CWD != "/client" || full[1].Timestamp != 1735000002 {
		t.Fatalf("unexpected stream rows: %+v", full)
	}
	if matchCLISource("grok", "chat_history.jsonl") || matchCLISource("grok", "prompt_history.jsonl") {
		t.Fatal("accepted a compressed conversation mirror")
	}
}

func TestCLIQoderActiveTree(t *testing.T) {
	root := t.TempDir()
	body := `{"type":"user","uuid":"u","cwd":"/project","message":{"content":"hello"}}
{"type":"assistant","uuid":"old","parentUuid":"u","message":{"content":"withdrawn"}}
{"type":"attachment","uuid":"a","parentUuid":"u"}
{"type":"assistant","uuid":"b","parentUuid":"a","message":{"id":"response","content":[{"type":"thinking","text":"hidden"},{"type":"text","text":"first"}]}}
{"type":"assistant","uuid":"c","parentUuid":"a","message":{"id":"response","content":[{"type":"text","text":"second"}]}}
{"type":"active-leaf","leafUuid":"c"}
`
	path := cliFixture(t, root, "project/abc.jsonl", body)
	rows, _ := cliRead(t, "qoder", root, path, Cursor{})
	if len(rows) != 2 || rows[1].Parent != "u" || rows[1].ID != "b" || rows[1].CWD != "/project" || rows[1].Text != "first\nsecond" {
		t.Fatalf("wrong active branch: %+v", rows)
	}
	cliFixture(t, root, "project/abc.jsonl", body+`{"type":"active-leaf","leafUuid":null}
`)
	rows, _ = cliRead(t, "qoder", root, path, Cursor{})
	if len(rows) != 0 {
		t.Fatal("rewind to empty was ignored")
	}
	_, err := parseCLISource(t.Context(), "qoder", path, root, Cursor{}, int64(len(body)-2), func(r Record) error { return errors.New("unexpected premature emit") })
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("partial snapshot: %v", err)
	}
	task := cliFixture(t, root, "project/transcript/task-1.session.execution.jsonl", `{"type":"user","message":{"content":"Target file this round: MEMORY.md"}}
{"type":"assistant","message":{"content":"automated reply"}}
`)
	rows, _ = cliRead(t, "qoder", root, task, Cursor{})
	if len(rows) != 0 {
		t.Fatal("internal run leaked")
	}
}

func TestCLIKiroAndCodeBuddyResume(t *testing.T) {
	for _, tc := range []struct{ host, user, assistant string }{
		{"kiro", `{"kind":"Prompt","data":{"meta":{"timestamp":1735000001},"content":[{"kind":"text","data":"question"}]}}`, `{"kind":"AssistantMessage","data":{"meta":{"timestamp":1735000002},"content":[{"kind":"thinking","data":"hidden"},{"kind":"text","data":"reply"}]}}`},
		{"codebuddy", `{"type":"message","role":"user","cwd":"/project","timestamp":1735000001,"content":[{"type":"input_text","text":"question"}]}`, `{"type":"message","role":"assistant","timestamp":1735000002,"content":[{"type":"output_text","text":"reply"}]}`},
	} {
		t.Run(tc.host, func(t *testing.T) {
			root := t.TempDir()
			cliFixture(t, root, "id.json", `{"cwd":"/project"}`)
			first := tc.user + "\n"
			path := cliFixture(t, root, "id.jsonl", first+tc.assistant[:10])
			user, start := cliRead(t, tc.host, root, path, Cursor{})
			if len(user) != 1 || start.Offset != int64(len(first)) || strings.Contains(start.State, "question") {
				t.Fatalf("invalid cursor: %+v", start)
			}
			cliFixture(t, root, "id.jsonl", first+tc.assistant+"\n")
			assistant, _ := cliRead(t, tc.host, root, path, start)
			both, _ := cliRead(t, tc.host, root, path, Cursor{})
			if len(assistant) != 1 || assistant[0].Text != "reply" || assistant[0].Timestamp != 1735000002 || assistant[0].CWD != "/project" || !reflect.DeepEqual(both, append(user, assistant...)) {
				t.Fatalf("resume mismatch: %+v", assistant)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := parseCLISource(ctx, tc.host, path, root, Cursor{}, 1, nil); !errors.Is(err, context.Canceled) {
				t.Fatal("cancel not observed")
			}
			if _, err := parseCLISource(t.Context(), tc.host, path, t.TempDir(), Cursor{}, 1, nil); err == nil {
				t.Fatal("accepted path outside grant")
			}
		})
	}
}

// Explicit read-only local verification. Never print, persist, or send content.
func TestRealCLIText(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_CLI_TEXT") != "1" {
		t.Skip("requires explicit local read-only access")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home unavailable")
	}
	for _, tc := range []struct{ host, folder string }{{"kimi", ".kimi-code"}, {"grok", ".grok/sessions"}, {"kiro", ".kiro/sessions/cli"}, {"qoder", ".qoder/projects"}, {"codebuddy", ".codebuddy/projects"}} {
		t.Run(tc.host, func(t *testing.T) {
			root := filepath.Join(home, tc.folder)
			dir := root
			if tc.host == "kimi" {
				dir = filepath.Join(root, "sessions")
			}
			if !realPath(dir) {
				t.Skip("session directory unavailable")
			}
			var files, users, answers, assigned int
			ids := map[string]bool{}
			err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if !entry.Type().IsRegular() || !matchCLISource(tc.host, path) {
					return nil
				}
				info, e := entry.Info()
				if e != nil {
					return e
				}
				files++
				var before []string
				for round := 0; round < 2; round++ {
					var now []string
					_, e := parseCLISource(t.Context(), tc.host, path, root, Cursor{}, info.Size(), func(r Record) error {
						if r.Session == "" || r.ID == "" || r.Text == "" || (r.Role != "user" && r.Role != "assistant") {
							return errors.New("invalid turn")
						}
						uid := key(r.Session, r.Role, r.ID)
						now = append(now, key(uid, r.Text))
						if round == 0 {
							if ids[uid] {
								return errors.New("repeated identity")
							}
							ids[uid] = true
							if r.Role == "user" {
								users++
							} else {
								answers++
							}
							if r.CWD != "" {
								assigned++
							}
						}
						return nil
					})
					if e != nil {
						return e
					}
					if round == 1 && !reflect.DeepEqual(before, now) {
						return errors.New("replay differed")
					}
					before = now
				}
				return nil
			})
			if err != nil {
				t.Fatal("source failed read-only replay")
			}
			t.Logf("files=%d user=%d assistant=%d with_project=%d", files, users, answers, assigned)
		})
	}
}
