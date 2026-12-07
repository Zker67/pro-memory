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
	if _, err := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "pitfall",
		Content:    "Run go test with CGO_ENABLED=0 when packaging releases",
		Tags:       "go,build,release",
	}); err != nil {
		t.Fatalf("add fact: %v", err)
	}
	if _, err := st.ExportProjectToRepo(proj, 40); err != nil {
		t.Fatalf("export repo mode: %v", err)
	}
	_ = st.Close()

	// 1) Antigravity SessionStart injects repo notes + anti-reread declaration
	startIn := `{"conversationId":"conv-1","cwd":` + mustJSON(projDir) + `}`
	out, err := Execute(home, cfg, HostAntigravity, EventSessionStart, projDir, strings.NewReader(startIn))
	if err != nil {
		t.Fatalf("session-start err: %v", err)
	}
	outStr := string(out)
	if !strings.Contains(outStr, "injectSteps") || !strings.Contains(outStr, "CGO_ENABLED=0") {
		t.Fatalf("unexpected antigravity SessionStart output: %s", outStr)
	}
	if !strings.Contains(outStr, "mode=repo") || !strings.Contains(outStr, "DO NOT manually re-read") {
		t.Fatalf("expected repo mode + anti-reread declaration in SessionStart output: %s", outStr)
	}

	// 2) First PreInvocation recalls relevant fact
	promptIn := `{"conversationId":"conv-1","cwd":` + mustJSON(projDir) + `,"lastUserInput":"How do we package Go releases?"}`
	out1, err := Execute(home, cfg, HostAntigravity, EventPrompt, projDir, strings.NewReader(promptIn))
	if err != nil {
		t.Fatalf("prompt 1 err: %v", err)
	}
	if !strings.Contains(string(out1), "CGO_ENABLED=0") {
		t.Fatalf("expected memory recall on first PreInvocation, got: %s", string(out1))
	}

	// 3) Second PreInvocation with identical lastUserInput (tool loop) must skip duplicate injection
	out2, err := Execute(home, cfg, HostAntigravity, EventPrompt, projDir, strings.NewReader(promptIn))
	if err != nil {
		t.Fatalf("prompt 2 err: %v", err)
	}
	if strings.TrimSpace(string(out2)) != "{}" {
		t.Fatalf("expected empty {} on duplicate prompt in same session, got: %s", string(out2))
	}

	// 4) Claude UserPromptSubmit returns hookSpecificOutput
	claudeIn := `{"session_id":"claude-1","cwd":` + mustJSON(projDir) + `,"prompt":"package Go releases"}`
	outClaude, err := Execute(home, cfg, HostClaude, EventPrompt, projDir, strings.NewReader(claudeIn))
	if err != nil {
		t.Fatalf("claude prompt err: %v", err)
	}
	if !strings.Contains(string(outClaude), "hookSpecificOutput") || !strings.Contains(string(outClaude), "UserPromptSubmit") {
		t.Fatalf("unexpected claude output: %s", string(outClaude))
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
