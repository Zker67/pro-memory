package hook

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestHookSessionStartPromptDedupAndAntiReread(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	projDir := t.TempDir()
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
	if !strings.Contains(outStr, "mode=repo") || !strings.Contains(outStr, "DO NOT manually re-read") {
		t.Fatalf("expected repo mode + anti-reread declaration in SessionStart output: %s", outStr)
	}

	// 2) First PreInvocation recalls deep fact (not already in notes.md)
	promptIn := `{"conversationId":"conv-1","cwd":` + mustJSON(projDir) + `,"lastUserInput":"How do we package Go releases?"}`
	out1, err := Execute(home, cfg, HostAntigravity, EventPrompt, projDir, strings.NewReader(promptIn))
	if err != nil {
		t.Fatalf("prompt 1 err: %v", err)
	}
	if !strings.Contains(string(out1), "CGO_ENABLED=0") {
		t.Fatalf("expected deep memory recall on first PreInvocation, got: %s", string(out1))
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

func TestStopHookShortCircuitsWithoutModelAndDebouncesWithModel(t *testing.T) {
	origSpawner := BackgroundSpawner
	spawnCount := 0
	BackgroundSpawner = func(binPath string) error {
		spawnCount++
		return nil
	}
	defer func() { BackgroundSpawner = origSpawner }()

	home := t.TempDir()
	projDir := t.TempDir()
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.LLM.APIKeyEnv = "NON_EXISTENT_TEST_KEY_FOR_HOOK"
	cfg.Sync.AutoTrigger = true
	cfg.Sync.MinNewMessages = 2
	cfg.Sync.CooldownSeconds = 300

	// 1) Without API key / model ready, Stop hook must silently skip spawning even with queued messages
	stopIn1 := `{"session_id":"s1","cwd":` + mustJSON(projDir) + `,"prompt":"Architecture decision one for hook queue testing"}`
	stopIn2 := `{"session_id":"s1","cwd":` + mustJSON(projDir) + `,"prompt":"Architecture decision two for hook queue testing"}`
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn1))
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn2))
	if spawnCount != 0 {
		t.Fatalf("expected 0 background spawns when LLM is not configured, got %d", spawnCount)
	}

	// 2) Configure local credentials.json -> next Stop meets threshold & spawns exactly once
	if err := config.SaveAPIKey(home, "dummy-local-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn1))
	if spawnCount != 1 {
		t.Fatalf("expected 1 background spawn once LLM is ready and threshold met, got %d", spawnCount)
	}

	// 3) Immediate subsequent Stop must be debounced by CooldownSeconds
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn2))
	if spawnCount != 1 {
		t.Fatalf("expected cooldown debounce to keep spawnCount=1, got %d", spawnCount)
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
