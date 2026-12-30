package hook

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestCodexHomeOverride(t *testing.T) {
	custom, isolated := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", custom)
	path, err := Install(HostCodex, "pro-memory", true)
	if err != nil || path != filepath.Join(custom, "hooks.json") {
		t.Fatalf("dry run path: %s %v", path, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry run wrote hooks")
	}
	if got := Status(HostCodex); got.ConfigPath != path || got.Exists {
		t.Fatalf("status and installer disagree: %+v", got)
	}
	if p, err := InstallAtHome(isolated, HostCodex, "pro-memory", true); err != nil || p != filepath.Join(isolated, ".codex", "hooks.json") {
		t.Fatalf("explicit home was redirected: %s %v", p, err)
	}
}

func TestCodexWindowsCommand(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{`C:\tools\pro-memory.exe`, "C:/tools/pro-memory.exe"},
		{`C:\用户\工具\pro-memory.exe`, "C:/用户/工具/pro-memory.exe"},
		{`C:\Program Files\tools\pro-memory.exe`, "& 'C:/Program Files/tools/pro-memory.exe'"},
		{`C:\Dev & QA\O'Brien\pro-memory.exe`, "& 'C:/Dev & QA/O''Brien/pro-memory.exe'"},
		{`C:\$test\pro-memory.exe`, "& 'C:/$test/pro-memory.exe'"},
	} {
		if got := codexWindowsBin(quoteCommand(tc.path)); got != tc.want {
			t.Fatalf("quoted command %q, want %q", got, tc.want)
		}
		if runtime.GOOS == "windows" {
			_, root, err := planInstall(t.TempDir(), HostCodex, tc.path)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range codexEvents {
				found := event.handlers(root)
				if len(found) != 1 || found[0].command != tc.want+event.args() {
					t.Fatalf("wrong %s command: %+v", event.name, found)
				}
			}
		}
	}
}

func TestCodexTrustStatus(t *testing.T) {
	home := t.TempDir()
	path, err := InstallAtHome(home, HostCodex, "pro-memory", false)
	if err != nil {
		t.Fatal(err)
	}
	// Golden values returned by Codex 0.177.3 hooks/list for the three
	// installer commands with a bare "pro-memory" executable.
	trust := fmt.Sprintf(`[hooks.state.'%[1]s:session_start:0:0']
enabled = true
trusted_hash = "sha256:11a895a2db2856518e8e379b9805c54291231efa921e3f30d7f4b92b7eb3088d"
[hooks.state.'%[1]s:user_prompt_submit:0:0']
trusted_hash = "sha256:b54fb559cc8283c9d96fa11f42407012f88efdc7d8d32ea947494391635d950a"
[hooks.state.'%[1]s:stop:0:0']
trusted_hash = "sha256:fad606a45fa0df14f14eae83d4a0a07c2477af88d54af78f919861ddc412f4fd"
`, path)
	if st := StatusAtHome(home, HostCodex); !st.Installed || !strings.Contains(st.Detail, "/hooks") {
		t.Fatalf("missing config must prompt for review: %+v", st)
	}
	cfgPath := filepath.Join(filepath.Dir(path), "config.toml")
	for _, tc := range []struct{ name, toml, want string }{
		{"default feature", trust, ""},
		{"unrelated config with local date and quoted key", "created=2026-12-29\n[profiles.'one.two']\nargs=['quiet']\n" + trust, ""},
		{"wrong feature type", "[features]\nhooks='not-a-boolean'\n" + trust, "cannot parse"},
		{"duplicate trust flag", "[features]\nhooks=false\nhooks=true\n" + trust, "cannot parse"},
		{"explicitly enabled", "[features]\nhooks=true\n" + trust, ""},
		{"disabled feature", "[features]\nhooks = false # intentional\n" + trust, "features.hooks=false"},
		{"disabled handler", strings.Replace(trust, "enabled = true", "enabled = false", 1), "SessionStart disabled"},
		{"modified", strings.Replace(trust, "b54f", "aaaa", 1), "UserPromptSubmit modified"},
		{"moved group", strings.Replace(trust, ":stop:0:0", ":stop:1:0", 1), "Stop untrusted"},
		{"untrusted", "[features]\nhooks=true\n", "SessionStart untrusted"},
		{"malformed config", "key = super-secret", "cannot parse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(cfgPath, []byte(tc.toml), 0o600); err != nil {
				t.Fatal(err)
			}
			st := StatusAtHome(home, HostCodex)
			if !st.Installed || !strings.Contains(st.Detail, tc.want) || (tc.want == "" && st.Detail != "") || strings.Contains(st.Detail, "super-secret") {
				t.Fatalf("status: %+v", st)
			}
			if tc.want != "" && !strings.Contains(st.Detail, "/hooks") {
				t.Fatalf("missing actionable guidance: %s", st.Detail)
			}
		})
	}
	if err := os.WriteFile(cfgPath, []byte(trust), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(string(raw), `"timeout": 4`, `"timeout": 3`, 1)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := StatusAtHome(home, HostCodex); !strings.Contains(st.Detail, "UserPromptSubmit modified") || strings.Contains(st.Detail, "SessionStart") {
		t.Fatalf("timeout-only change: %+v", st)
	}
	if _, err := InstallAtHome(home, HostCodex, `C:\Some Path\pro-memory.exe`, false); err != nil {
		t.Fatal(err)
	}
	if st := StatusAtHome(home, HostCodex); !st.Installed || strings.Count(st.Detail, "modified") != 3 {
		t.Fatalf("path change: %+v", st)
	}
	if after, err := os.ReadFile(cfgPath); err != nil || string(after) != trust {
		t.Fatal("installer must never grant or change trust")
	}
}

func TestCodexInstallPreservesGroupsAndRequiresNestedHooks(t *testing.T) {
	home := t.TempDir()
	path, err := hostConfigPathForHome(home, HostCodex)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	before := `{"description":"custom","SessionStart":[
		{"hooks":[{"type":"command","command":"echo first"},{"type":"command","command":"pro-memory hook --host codex --event session-start"}]},
		{"hooks":[{"type":"command","command":"echo last"}]}
	]}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := StatusAtHome(home, HostCodex); st.Installed || !strings.Contains(st.Detail, "top-level hooks") {
		t.Fatalf("flat events must not pass: %+v", st)
	}
	pv, err := PreviewInstallAtHome(home, HostCodex, "pro-memory")
	if err != nil || !pv.Changed || pv.Before != before {
		t.Fatalf("preview: %+v %v", pv, err)
	}
	if _, err = InstallAtHome(home, HostCodex, "pro-memory", true); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != before {
		t.Fatal("dry run wrote config")
	}
	if _, err = InstallAtHome(home, HostCodex, "pro-memory", false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != pv.After {
		t.Fatalf("preview mismatch: %s %v", raw, err)
	}
	root, err := loadJSONObject(path)
	if err != nil || root["description"] != "custom" || root["SessionStart"] != nil {
		t.Fatalf("unexpected root: %s %v", raw, err)
	}
	if got := codexEvents[0].handlers(root); len(got) != 1 || got[0].suffix != ":session_start:0:1" {
		t.Fatalf("registry slot changed: %+v", got)
	}
	for _, want := range []string{"echo first", "echo last", "--event prompt", "--event session-start", "--event stop"} {
		if strings.Count(string(raw), want) != 1 {
			t.Fatalf("expected %q once in %s", want, raw)
		}
	}
	pv, err = PreviewInstallAtHome(home, HostCodex, "pro-memory")
	if err != nil || pv.Changed {
		t.Fatalf("not idempotent: %+v %v", pv, err)
	}
	baks, _ := filepath.Glob(path + ".pro-memory-*.bak")
	if len(baks) != 1 {
		t.Fatalf("missing original backup: %v", baks)
	}
	if orig, err := os.ReadFile(baks[0]); err != nil || string(orig) != before {
		t.Fatal("backup mismatch")
	}
	invalid := strings.Replace(string(raw), "codex --event prompt", "claude --event prompt", 1)
	if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := StatusAtHome(home, HostCodex); st.Installed || !strings.Contains(st.Detail, "UserPromptSubmit") {
		t.Fatalf("wrong host must not count: %+v", st)
	}
}

// Field sets observed from both codex exec and codex-acp. Values are fixtures.
func TestCodexHookRoundTrip(t *testing.T) {
	home, cwd := t.TempDir(), testutil.TempProject(t)
	cfg := config.Default()
	cfg.Sync.AutoTrigger = false
	cfg.Injection.TimeoutMS = 1500
	cfg.Limits.ProjectIndexMaxLines = 0
	t.Setenv("PRO_MEMORY_HOOK_TRACE", "1")
	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "- Static test profile", 25); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: project.Resolve(cwd).Key, Content: "LANTERN calibration settings use a level fixture", Category: "decision"}); err != nil {
		t.Fatal(err)
	}
	common := `{"session_id":"session-123","transcript_path":"fixture.jsonl","model":"mock","permission_mode":"default","cwd":` + mustJSON(cwd)
	start := common + `,"hook_event_name":"SessionStart","source":"startup"}`
	prompt := common + `,"hook_event_name":"UserPromptSubmit","turn_id":"t1","prompt":"Check LANTERN calibration settings"}`
	stop := common + `,"hook_event_name":"Stop","turn_id":"t1","stop_hook_active":false,"last_assistant_message":"All done"}`
	for _, tc := range []struct{ event, raw, name, context string }{
		{EventSessionStart, start, "SessionStart", "Static test profile"},
		{EventPrompt, prompt, "UserPromptSubmit", "level fixture"},
		{EventPrompt, prompt, "", ""},
		{EventStop, stop, "", ""},
		{EventSessionStart, `{"session_id":`, "", ""},
		{EventSessionStart, `null`, "", ""},
		{EventPrompt, `{"session_id":"partial","prompt":"private text","cwd":false}`, "", ""},
	} {
		out, err := Execute(home, cfg, HostCodex, tc.event, home, strings.NewReader(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		if tc.name == "" {
			if string(out) != "{}" {
				t.Fatalf("%s: expected fail-open, got %s", tc.event, out)
			}
			continue
		}
		var response struct {
			HookSpecificOutput struct{ HookEventName, AdditionalContext string }
		}
		if err := json.Unmarshal(out, &response); err != nil {
			t.Fatal(err)
		}
		got := response.HookSpecificOutput
		if got.HookEventName != tc.name || !strings.Contains(got.AdditionalContext, tc.context) {
			t.Fatalf("%s: %s", tc.event, out)
		}
	}
	activity, err := st.HookActivitySince(context.Background(), time.Now().Add(-time.Minute))
	if err != nil || !activity.SessionIDs["session-123"] || len(activity.SessionIDs) != 1 || activity.Captures[HostCodex] != 0 {
		t.Fatalf("expected one recall session without conversation capture: %+v %v", activity, err)
	}
	trace, err := os.ReadFile(filepath.Join(home, "hook-trace.log"))
	if err != nil || !strings.Contains(string(trace), `"hook_event_name":"Stop"`) || strings.Contains(string(trace), "private text") || strings.Contains(string(trace), "level fixture") {
		t.Fatalf("unexpected trace: %s %v", trace, err)
	}
}
