package collector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
)

func TestMergeConsecutiveUserPreservesShortInterjections(t *testing.T) {
	p1 := project.Identity{Key: "demo-11111111", Name: "demo", Root: "/tmp/demo"}
	raw := []Message{
		{Source: WakeSourceName, CursorID: 1, SessionKey: "s1", AgentID: "claude", Project: p1, Role: "assistant", Text: "Checking migration script..."},
		{Source: WakeSourceName, CursorID: 2, SessionKey: "s1", AgentID: "claude", Project: p1, Role: "user", Text: "别删表"},
		{Source: WakeSourceName, CursorID: 3, SessionKey: "s1", AgentID: "claude", Project: p1, Role: "user", Text: "改用软删除"},
		{Source: WakeSourceName, CursorID: 4, SessionKey: "s1", AgentID: "claude", Project: p1, Role: "assistant", Text: "Understood, switched to soft delete."},
	}

	got := NormalizeMessages(raw, true)
	if len(got) != 3 {
		t.Fatalf("expected 3 messages (mid asst, merged short user burst, final asst), got %d: %+v", len(got), got)
	}
	if got[1].Role != "user" || got[1].Text != "别删表\n改用软删除" {
		t.Fatalf("expected merged short interjections to survive min-length filter, got %+v", got[1])
	}
	if got[1].CursorID != 3 {
		t.Fatalf("expected merged user cursor to advance to 3, got %d", got[1].CursorID)
	}
}

func TestIsolatedShortFragmentStillDroppedAndAssistantCollapses(t *testing.T) {
	p1 := project.Identity{Key: "demo-11111111", Name: "demo", Root: "/tmp/demo"}
	raw := []Message{
		{SessionKey: "s1", Project: p1, Role: "assistant", Text: "Intermediate tool narration step 1"},
		{SessionKey: "s1", Project: p1, Role: "user", Text: "嗯？"},
		{SessionKey: "s1", Project: p1, Role: "assistant", Text: "Final verified conclusion after tools"},
	}

	got := NormalizeMessages(raw, true)
	if len(got) != 1 || got[0].Text != "Final verified conclusion after tools" {
		t.Fatalf("expected isolated 2-rune fragment dropped and consecutive assistants collapsed, got %+v", got)
	}
}

func TestDeduplicateCrossSourceSkipsWakeCoveredHookQueueUsers(t *testing.T) {
	p1 := project.Identity{Key: "demo-11111111", Name: "demo", Root: "/tmp/demo"}
	msgs := []Message{
		{Source: WakeSourceName, SessionKey: "s1", Project: p1, Role: "user", Text: "别删表\n改用软删除"},
		{Source: WakeSourceName, SessionKey: "s1", Project: p1, Role: "assistant", Text: "已改成软删除实现"},
		{Source: HookQueueSourceName, SessionKey: "s1", Project: p1, Role: "user", Text: "别删表"},
		{Source: HookQueueSourceName, SessionKey: "s1", Project: p1, Role: "user", Text: "改用软删除"},
		{Source: HookQueueSourceName, SessionKey: "s1", Project: p1, Role: "user", Text: "这条只在 hook-queue 存在的新要求"},
	}

	got := DeduplicateCrossSource(msgs)
	if len(got) != 3 {
		t.Fatalf("expected 3 messages after cross-source dedup, got %d: %+v", len(got), got)
	}
	if got[2].Text != "这条只在 hook-queue 存在的新要求" {
		t.Fatalf("expected unique hook-queue message preserved, got %+v", got[2])
	}
}

func TestExtractModifiedFilesFromTranscriptAcrossAgents(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	oldTS := now.Add(-3 * time.Hour).Format(time.RFC3339)
	curTS := now.Format(time.RFC3339)

	transcript := filepath.Join(dir, "session.jsonl")
	lines := []string{
		// Old edit before minTS -> must be ignored
		`{"created_at":"` + oldTS + `","type":"PLANNER_RESPONSE","tool_calls":[{"name":"edit_file","arguments":{"Path":"C:\\Vibe_Coding\\Zker67\\old-repo\\stale.go"}}]}`,
		// Read-only tool -> must be ignored
		`{"created_at":"` + curTS + `","type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"C:\\Vibe_Coding\\Zker67\\ref-only\\doc.md"}}]}`,
		// Antigravity edit_file -> must be captured
		`{"created_at":"` + curTS + `","type":"PLANNER_RESPONSE","tool_calls":[{"name":"edit_file","arguments":{"Path":"C:\\Vibe_Coding\\Zker67\\pro-memory\\internal\\hook\\runtime.go"}}]}`,
		// Claude Code Write -> must be captured
		`{"timestamp":"` + curTS + `","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"file_path":"C:\\Vibe_Coding\\Zker67\\pro-memory\\internal\\collector\\modified.go"}}]}}`,
		// Codex exec calling tools.apply_patch with Windows \\next-search\\readme.md (tests \\ vs \n unescaping)
		`{"timestamp":"` + curTS + `","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"text(await tools.apply_patch(\"*** Begin Patch\\n*** Update File: C:\\\\Vibe_Coding\\\\Zker67\\\\next-search\\\\readme.md\\n*** End Patch\"))"}}`,
		// Relative path inside Codex apply_patch resolved against sessionProjectPath
		`{"timestamp":"` + curTS + `","type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Begin Patch\n*** Add File: cmd/app/main.go\n*** End Patch"}}`,
	}
	if err := os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	sessRoot := filepath.Join(dir, "workspace-a")
	got := ExtractModifiedFilesFromTranscript(transcript, sessRoot, now.Unix()-30)
	if len(got) != 4 {
		t.Fatalf("expected 4 modified files (excluding old edit & read_file), got %d: %+v", len(got), got)
	}
	joined := strings.ToLower(filepath.ToSlash(strings.Join(got, "|")))
	for _, want := range []string{
		"pro-memory/internal/hook/runtime.go",
		"pro-memory/internal/collector/modified.go",
		"next-search/readme.md",
		"workspace-a/cmd/app/main.go",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected modified file containing %q in %v", want, got)
		}
	}
	if strings.Contains(joined, "stale.go") || strings.Contains(joined, "ref-only") {
		t.Fatalf("unexpected stale or read-only path in modified files: %v", got)
	}
}
