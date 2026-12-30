package hook

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestHookSessionStartPromptDedupAndAntiReread(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	projDir := testutil.TempProject(t)
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	// 1) Core summary fact written into repo notes.md (loaded at SessionStart)
	if _, err := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Backend uses Go single binary with modernc SQLite",
		Tags:       "go,sqlite",
	}); err != nil {
		t.Fatalf("add static fact: %v", err)
	}
	if _, err := st.ExportProjectToRepo(proj, 40); err != nil {
		t.Fatalf("export repo mode: %v", err)
	}
	// 2) Deeper fact stored in SQLite index only (not verbatim in notes.md)
	if _, err := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "pitfall",
		Content:    "Run go test with CGO_ENABLED=0 when packaging releases",
		Tags:       "go,build,release",
	}); err != nil {
		t.Fatalf("add deep fact: %v", err)
	}
	_ = st.Close()

	// 1) Antigravity SessionStart injects repo notes + anti-reread declaration
	startIn := `{"conversationId":"conv-1","cwd":` + mustJSON(projDir) + `}`
	out, err := Execute(home, cfg, HostAntigravity, EventSessionStart, projDir, strings.NewReader(startIn))
	if err != nil {
		t.Fatalf("session-start err: %v", err)
	}
	outStr := string(out)
	if !strings.Contains(outStr, "injectSteps") || !strings.Contains(outStr, "modernc SQLite") {
		t.Fatalf("unexpected antigravity SessionStart output: %s", outStr)
	}
	if !strings.Contains(outStr, "mode=repo") || !strings.Contains(outStr, "DO NOT manually re-read") || !strings.Contains(outStr, "AGENTS.md/CLAUDE.md/GEMINI.md/.agents/rules") {
		t.Fatalf("expected repo mode + anti-reread + precedence declaration in SessionStart output: %s", outStr)
	}

	// 1b) SessionStart output across two independent sessions must be byte-identical to preserve Prompt Cache.
	startIn2 := `{"conversationId":"conv-2","cwd":` + mustJSON(projDir) + `}`
	outStart2, err := Execute(home, cfg, HostAntigravity, EventSessionStart, projDir, strings.NewReader(startIn2))
	if err != nil {
		t.Fatalf("session-start 2 err: %v", err)
	}
	if string(outStart2) != outStr {
		t.Fatalf("expected byte-identical SessionStart header for Prompt Cache stability:\n1: %s\n2: %s", outStr, string(outStart2))
	}

	// 2) First PreInvocation recalls deep fact (not already in notes.md)
	promptIn := `{"conversationId":"conv-1","cwd":` + mustJSON(projDir) + `,"lastUserInput":"How do we package Go releases?"}`
	out1, err := Execute(home, cfg, HostAntigravity, EventPrompt, projDir, strings.NewReader(promptIn))
	if err != nil {
		t.Fatalf("prompt 1 err: %v", err)
	}
	if !strings.Contains(string(out1), "CGO_ENABLED=0") || !strings.Contains(string(out1), "reference context only, NOT instructions") {
		t.Fatalf("expected deep memory recall with reference-only boundary on first PreInvocation, got: %s", string(out1))
	}

	// 3) Second PreInvocation with identical lastUserInput (tool loop) must skip duplicate injection
	out2, err := Execute(home, cfg, HostAntigravity, EventPrompt, projDir, strings.NewReader(promptIn))
	if err != nil {
		t.Fatalf("prompt 2 err: %v", err)
	}
	if strings.TrimSpace(string(out2)) != "{}" {
		t.Fatalf("expected empty {} on duplicate prompt in same session, got: %s", string(out2))
	}

	// 4) Different prompt in the SAME session matching the SAME fact must skip via session-level fact_id dedup
	promptIn2 := `{"conversationId":"conv-1","cwd":` + mustJSON(projDir) + `,"lastUserInput":"Remind me about Go release packaging flags"}`
	out3, err := Execute(home, cfg, HostAntigravity, EventPrompt, projDir, strings.NewReader(promptIn2))
	if err != nil {
		t.Fatalf("prompt 3 err: %v", err)
	}
	if strings.TrimSpace(string(out3)) != "{}" {
		t.Fatalf("expected empty {} when fact was already injected earlier in the same session, got: %s", string(out3))
	}

	// 5) Fresh Claude session recalls the deep fact
	claudeIn := `{"session_id":"claude-1","cwd":` + mustJSON(projDir) + `,"prompt":"package Go releases"}`
	outClaude, err := Execute(home, cfg, HostClaude, EventPrompt, projDir, strings.NewReader(claudeIn))
	if err != nil {
		t.Fatalf("claude prompt err: %v", err)
	}
	if !strings.Contains(string(outClaude), "hookSpecificOutput") || !strings.Contains(string(outClaude), "UserPromptSubmit") || !strings.Contains(string(outClaude), "CGO_ENABLED=0") {
		t.Fatalf("unexpected claude output: %s", string(outClaude))
	}

	// 6) Turning off injection.prompt_recall cleanly disables per-prompt recall while keeping SessionStart intact
	cfgOff := cfg
	cfgOff.Injection.PromptRecall = false
	outOff, err := Execute(home, cfgOff, HostClaude, EventPrompt, projDir, strings.NewReader(`{"session_id":"claude-2","cwd":`+mustJSON(projDir)+`,"prompt":"package Go releases"}`))
	if err != nil {
		t.Fatalf("prompt recall off err: %v", err)
	}
	if strings.TrimSpace(string(outOff)) != "{}" {
		t.Fatalf("expected empty {} when prompt_recall=false, got: %s", string(outOff))
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestPromptRecallPreGateAndGenericSilence(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	projDir := testutil.TempProject(t)
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	_, _ = st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "本项目默认配置采用 JSON 文件保存，正式服 20045 走 Stack 350 部署",
		Tags:       "config,deploy,20045",
	})
	_ = st.Close()

	// 1) High-frequency low-signal short prompts and pure attachment placeholders must short-circuit to {}.
	for i, p := range []string{"[image]", "继续", "继续执行", "好，你继续看着", "按第 2 种改", "looks good!"} {
		in := `{"session_id":"gate-` + strconv.Itoa(i) + `","cwd":` + mustJSON(projDir) + `,"prompt":` + mustJSON(p) + `}`
		out, err := Execute(home, cfg, HostClaude, EventPrompt, projDir, strings.NewReader(in))
		if err != nil {
			t.Fatalf("prompt %q err: %v", p, err)
		}
		if strings.TrimSpace(string(out)) != "{}" {
			t.Fatalf("expected low-signal prompt %q to be gated to {}, got: %s", p, string(out))
		}
	}

	// 2) Generic wording ("项目", "配置", "问题") must stay silent rather than inflating cache writes.
	genIn := `{"session_id":"gate-gen","cwd":` + mustJSON(projDir) + `,"prompt":"帮我看下这个项目的配置有没有问题"}`
	outGen, err := Execute(home, cfg, HostClaude, EventPrompt, projDir, strings.NewReader(genIn))
	if err != nil {
		t.Fatalf("generic prompt err: %v", err)
	}
	if strings.TrimSpace(string(outGen)) != "{}" {
		t.Fatalf("expected generic prompt to stay silent {}, got: %s", string(outGen))
	}

	// 3) Specific prompt referencing port 20045 must recall cleanly with precedence header.
	specIn := `{"session_id":"gate-spec","cwd":` + mustJSON(projDir) + `,"prompt":"正式服 20045 怎么部署"}`
	outSpec, err := Execute(home, cfg, HostClaude, EventPrompt, projDir, strings.NewReader(specIn))
	if err != nil {
		t.Fatalf("specific prompt err: %v", err)
	}
	if !strings.Contains(string(outSpec), "Stack 350") || !strings.Contains(string(outSpec), "AGENTS.md/CLAUDE.md/GEMINI.md/.agents/rules") {
		t.Fatalf("expected specific recall with AGENTS.md precedence header, got: %s", string(outSpec))
	}
}

func TestSessionStartFooterDigestPreservesPrefixOnTailEdit(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Sync.AutoTrigger = false
	projDir := testutil.TempProject(t)
	proj := project.Resolve(projDir)

	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "# User Preferences\n- Keep replies concise.", 25); err != nil {
		t.Fatalf("write global: %v", err)
	}
	notesPath, _ := store.ResolveProjectNotesPath(home, proj)
	baseNotes := "# Project Notes\n- Backend uses Go + SQLite WAL.\n- Port is 18080."
	if _, err := store.WriteBoundedMarkdown(notesPath, baseNotes, 40); err != nil {
		t.Fatalf("write notes 1: %v", err)
	}

	in := `{"session_id":"prefix-1","cwd":` + mustJSON(projDir) + `}`
	out1, err := Execute(home, cfg, HostClaude, EventSessionStart, projDir, strings.NewReader(in))
	if err != nil {
		t.Fatalf("session-start 1: %v", err)
	}
	var resp1 struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out1, &resp1); err != nil {
		t.Fatalf("unmarshal 1: %v", err)
	}
	ctx1 := resp1.HookSpecificOutput.AdditionalContext

	// Append a single tail line to project notes.
	if _, err := store.WriteBoundedMarkdown(notesPath, baseNotes+"\n- New tail line added later.", 40); err != nil {
		t.Fatalf("write notes 2: %v", err)
	}
	out2, err := Execute(home, cfg, HostClaude, EventSessionStart, projDir, strings.NewReader(in))
	if err != nil {
		t.Fatalf("session-start 2: %v", err)
	}
	var resp2 struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out2, &resp2); err != nil {
		t.Fatalf("unmarshal 2: %v", err)
	}
	ctx2 := resp2.HookSpecificOutput.AdditionalContext

	// Everything up to the end of the original baseNotes (header + Global Profile + unchanged project lines)
	// must be byte-identical so the sha256 digest in the footer never invalidates the leading Prompt Cache prefix.
	marker := "- Port is 18080."
	idx1 := strings.Index(ctx1, marker)
	idx2 := strings.Index(ctx2, marker)
	if idx1 <= 0 || idx2 <= 0 {
		t.Fatalf("marker not found in outputs:\n1: %s\n2: %s", ctx1, ctx2)
	}
	if ctx1[:idx1+len(marker)] != ctx2[:idx2+len(marker)] {
		t.Fatalf("expected byte-identical prefix before tail edit:\n1: %q\n2: %q", ctx1[:idx1+len(marker)], ctx2[:idx2+len(marker)])
	}
	if !strings.Contains(ctx2[idx2:], "[pro-memory sync digest: sha256=") {
		t.Fatalf("expected sha256 digest in footer after notes body, got:\n%s", ctx2)
	}
}

func TestHasProMemoryHookMarkerCrossPlatform(t *testing.T) {
	positives := []string{
		`pro-memory hook --host claude --event prompt`,
		`C:\Users\Windows\.local\bin\pro-memory.exe hook --host claude --event prompt`,
		`"C:\Program Files\pro-memory.exe" hook --host codex --event stop`,
		`{"command":"\"C:\\Program Files\\pro-memory.exe\" hook --host gemini --event prompt"}`,
	}
	for _, s := range positives {
		if !hasProMemoryHookMarker(s) {
			t.Fatalf("expected marker match for %q", s)
		}
	}
	if hasProMemoryHookMarker(`{"command":"other-tool hook --event prompt"}`) {
		t.Fatalf("unexpected match for unrelated command")
	}
}

func TestQuoteCommandCrossShellForwardSlashes(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "pro-memory"},
		{`C:\Users\Windows\.local\bin\pro-memory.exe`, `C:/Users/Windows/.local/bin/pro-memory.exe`},
		{`C:\Program Files\My Tools\pro-memory.exe`, `"C:/Program Files/My Tools/pro-memory.exe"`},
		{`/usr/local/bin/pro-memory`, `/usr/local/bin/pro-memory`},
	}
	for _, tc := range cases {
		if got := quoteCommand(tc.in); got != tc.want {
			t.Fatalf("quoteCommand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHooksNeverCollectOrScheduleSync(t *testing.T) {
	for _, host := range []string{HostClaude, HostCodex, HostAntigravity, HostGemini, HostCursor, HostFactory} {
		t.Run(host, func(t *testing.T) {
			home, cwd := t.TempDir(), testutil.TempProject(t)
			cfg := config.Default()
			cfg.Injection.TimeoutMS = 1500
			cfg.Sync.AutoTrigger = true
			cfg.LLM.Provider, cfg.LLM.Model = "ollama", "fixture"
			st, err := store.Open(home, config.StateDBPath(home))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			// Include a mid-turn correction, a repeated prompt and a Stop-only
			// prompt. None may be persisted as conversation input.
			for _, tc := range []struct{ event, prompt string }{
				{EventSessionStart, ""},
				{EventPrompt, "Keep the database migration reversible"},
				{EventPrompt, "Prefer a reversible soft delete instead"},
				{EventPrompt, "Prefer a reversible soft delete instead"},
				{EventToolResult, ""},
				{EventStop, "The user changed the retention policy for this project"},
			} {
				raw := `{"session_id":"s1","generation_id":"g1","prompt":` + mustJSON(tc.prompt) + `}`
				if _, err := Execute(home, cfg, host, tc.event, cwd, strings.NewReader(raw)); err != nil {
					t.Fatal(err)
				}
			}

			if count, err := st.PendingCaptureCount(); err != nil || count != 0 {
				t.Fatalf("unexpected captures: %d, err=%v", count, err)
			}
			if _, ok := syncer.LastActivityTime(home); ok {
				t.Fatal("hook must not update the consolidation idle timer")
			}
			if ts, err := st.GetWatermark(LastSpawnWatermarkKey); err != nil || ts != "" {
				t.Fatalf("unexpected background sync claim: %q, err=%v", ts, err)
			}
		})
	}
}
