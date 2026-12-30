package native

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCraftWorkspaceAndVisibility(t *testing.T) {
	root := t.TempDir()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home unavailable")
	}
	for _, tc := range []struct {
		header, want string
		hidden       bool
	}{
		{`{"workspaceRootPath":"~/.craft-agent/workspaces/team"}`, filepath.Join(home, ".craft-agent", "workspaces", "team"), false},
		{`{"workingDirectory":"~/app","workspaceRootPath":"~/other"}`, filepath.Join(home, "app"), false},
		{`{"workingDirectory":"{{SESSION_PATH}}/repo"}`, filepath.Join(root, "team", "sessions", "demo", "repo"), false},
		{`{"workspaceRootPath":"~/../outside"}`, "", false},
		{`{"taskDraft":true}`, "", true},
		{`{"hidden":true}`, "", true},
	} {
		path := extraFixture(t, root, "team/sessions/demo/session.jsonl", tc.header+"\n"+`{"type":"user","id":"q","content":"visible"}`)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		var records []Record
		_, err = parseExtension(t.Context(), "craft", path, root, Cursor{}, info.Size(), func(r Record) error { records = append(records, r); return nil })
		if err != nil || tc.hidden && len(records) != 0 || !tc.hidden && (len(records) != 1 || records[0].CWD != tc.want) {
			t.Fatal("wrong workspace or hidden session included")
		}
	}
}

func TestDoubaoLocalTask(t *testing.T) {
	root := t.TempDir()
	system := "task/agents/agent1/system/"
	extraFixture(t, root, system+"assignment.md", "- Role: main\n## [2026-10-11T12:34:56Z] 需求\n开场\n## [2026-10-11T12:34:59Z] 需求\n继续\n")
	data := `{"role":"assistant","content":"第一答"}
{"role":"tool","content":"hidden"}
{"role":"user","content":"继续"}
{"role":"assistant","content":"第二答"}
`
	path := extraFixture(t, root, system+"trajectory.jsonl", data)
	var got []Record
	_, err := parseExtension(t.Context(), "doubao", path, root, Cursor{}, int64(len(data)), func(r Record) error { got = append(got, r); return nil })
	if err != nil || len(got) != 4 || got[0].Text != "开场" || got[0].Subagent || got[2].Text != "继续" || got[2].Timestamp-got[0].Timestamp != 3 || got[3].Text != "第二答" {
		t.Fatalf("incorrect assignment/trajectory join: %+v, %v", got, err)
	}
	checkDesktopHistory(t, "doubao", root, 1, 4)
}

func TestDesktopVisibleTurns(t *testing.T) {
	for _, tc := range []struct{ host, file, data string }{
		{"craft", "team/sessions/abc/session.jsonl",
			"{\"workingDirectory\":\"/workspace\",\"sdkSessionId\":\"mirror\"}\n" +
				"{\"type\":\"user\",\"content\":\"first\",\"id\":\"question\"}\n" +
				"{\"type\":\"user\",\"content\":\"hidden\",\"hidden\":true}\n" +
				"{\"type\":\"assistant\",\"content\":\"nested\",\"parentToolUseId\":\"id\"}\n" +
				"{\"type\":\"plan\",\"content\":\"second\",\"timestamp\":1710000000000}"},
		{"doubao", "s/agents/m_test/system/trajectory.jsonl",
			"{\"role\":\"tool\",\"content\":\"hidden\"}\n" +
				"{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"second\"},{\"type\":\"reasoning\",\"text\":\"hidden\"}]}\n" +
				"{\"role\":\"user\",\"content\":\"follow up\"}\n"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, tc.file)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.host == "doubao" {
				data := "assignment\n## [2026-02-07T11:00:00Z] 需求\nfirst\n## [2026-02-07T11:00:02Z] 需求\nfollow up\n"
				if err := os.WriteFile(filepath.Join(filepath.Dir(path), "assignment.md"), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out []Record
			_, err := parseExtension(context.Background(), tc.host, path, root, Cursor{}, int64(len(tc.data)), func(r Record) error { out = append(out, r); return nil })
			if err != nil || len(out) < 2 || out[0].Text != "first" || out[1].Text != "second" || out[1].Parent != out[0].ID || out[1].Timestamp == 0 {
				t.Fatalf("unexpected visible records %+v %v", out, err)
			}
			if tc.host == "craft" && (len(out) != 2 || out[1].OwnerSession != "claude/mirror") {
				t.Fatal("must not extract SDK mirror")
			}
			if tc.host == "doubao" && (len(out) != 3 || out[0].Subagent || out[2].Text != "follow up" || out[2].Timestamp-out[0].Timestamp != 2) {
				t.Fatal("misaligned followup")
			}
		})
	}
}
