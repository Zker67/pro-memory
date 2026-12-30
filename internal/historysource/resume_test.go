package historysource

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryResumeSafety(t *testing.T) {
	for _, host := range []string{"codex", "claude", "hermes", "kimi", "mimo", "cursor", "alma", "factory"} {
		for _, id := range []string{"", "-x", "--version", "a\nb", "a b", "a' | cmd", "a$(calc)", "a&b", "a^x", "../bad", "token?next=other", "a%b", "a:b", strings.Repeat("a", 201)} {
			if cmd, link := resumeAction(host, id, "root", "x.jsonl"); cmd != "" || link != "" {
				t.Fatalf("unsupported %q %q", host, id)
			}
		}
	}
	for _, tc := range []struct{ host, file, want string }{
		{"claude", "x.jsonl", "claude --resume abc-1"},
		{"factory", "x.jsonl", "droid --resume abc-1"},
		{"cursor", "x.jsonl", "cursor-agent --resume abc-1"},
		{"cursor", "state.vscdb", ""},
		{"cursor_ide", "state.vscdb", ""},
		{"kilo", "api_conversation_history.json", ""},
		{"opencode", "opencode-next.db", "opencode2 --session abc-1"},
		{"mimo", "mimocode.db", "mimo --session abc-1"},
		{"hermes", "state.db", "hermes --profile default --resume abc-1"},
		{"gemini", "x.json", ""},
		{"deepseek_harness", "x.json", ""},
	} {
		cmd, _ := resumeAction(tc.host, "abc-1", "base", tc.file)
		if cmd != tc.want {
			t.Fatal(tc.host, cmd)
		}
	}
	dir := filepath.Join("profiles", "test-profile")
	hash := sha256.Sum256([]byte(dir))
	sid := hex.EncodeToString(hash[:8]) + ":hello-1"
	if cmd, _ := resumeAction("hermes", sid, "base", filepath.Join(dir, "state.db")); cmd != "hermes --profile test-profile --resume hello-1" {
		t.Fatal(cmd)
	}
	if cmd, _ := resumeAction("hermes", sid, "base", filepath.Join("profiles", "z", "state.db")); cmd != "" {
		t.Fatal(cmd)
	}
}

func TestHistoryResumeProfileIsolation(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	codex := filepath.Join(home, ".codex")
	const uuid = "01000000-0000-7000-8000-000000000001"
	rel := filepath.Join("sessions", "one.jsonl")
	for _, tc := range []struct{ grant, host, root, rel, session, command, link, reason string }{
		{"codex", "codex", codex, rel, uuid, "codex resume " + uuid, "codex://threads/" + uuid, ""},
		{"codex", "codex", filepath.Join(codex, "sessions"), "one.jsonl", uuid, "codex resume " + uuid, "codex://threads/" + uuid, ""},
		{"codex", "codex", codex, filepath.Join("exports", "one.jsonl"), uuid, "codex resume " + uuid, "", ""},
		{"codex", "codex", filepath.Join(home, "second"), rel, uuid, "codex resume " + uuid, "", "切换"},
		{"codex@secondary", "codex", codex, rel, uuid, "codex resume " + uuid, "", "切换"},
		{"claude@secondary", "claude", filepath.Join(home, ".claude", "projects"), "one.jsonl", "abc", "claude --resume abc", "", "切换"},
		{"antigravity", "antigravity", filepath.Join(home, ".gemini"), "one.jsonl", "abc#0123456789abcdef01234567", "", "", "无法唯一定位"},
		{"antigravity", "antigravity", filepath.Join(home, "antigravity-cli"), "one.jsonl", "abc", "agy --conversation=abc", "", "切换"},
		{"alma", "alma", SuggestedRoots("alma")[0], "threads.json", "unsafe?redirect=1", "", "", "无法确认"},
	} {
		a := HistoryActions{root: tc.root, SourceStatus: "原始文件可用"}
		a.describeResume(nil, tc.rel, nil, tc.grant, tc.host, tc.session)
		if a.ResumeCommand != tc.command || a.ResumeLink != tc.link || BackupLink(a) != "" || !strings.Contains(a.SourceStatus, tc.reason) || RequiresProfileSwitch(a) != (tc.reason == "切换") {
			t.Fatalf("%s: %+v", tc.grant, a)
		}
	}
	dir := filepath.Join("profiles", "other")
	sum := sha256.Sum256([]byte(dir))
	session := hex.EncodeToString(sum[:8]) + ":thread"
	a := HistoryActions{root: SuggestedRoots("opencode")[0]}
	a.describeResume(nil, filepath.Join(dir, "opencode.db"), nil, "opencode", "opencode", session)
	if a.ResumeCommand != "opencode --session thread" || !RequiresProfileSwitch(a) || !strings.Contains(a.SourceStatus, "切换") {
		t.Fatal("a profile-specific database must not be resumed by a default client")
	}
}
