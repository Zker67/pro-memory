package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestPromptTimingAndContinuation(t *testing.T) {
	for _, p := range []string{"好的，你继续做吧", "接着往下做", "请继续执行", "keep going"} {
		if !shouldSkipPromptRecall(p) {
			t.Errorf("not gated: %q", p)
		}
	}
	for _, p := range []string{"继续检查 trusted_hash", "请继续执行上次的发布计划", "keep going with the DNS fix"} {
		if shouldSkipPromptRecall(p) {
			t.Errorf("lost substantive prompt: %q", p)
		}
	}
	home := testutil.TempProject(t)
	t.Setenv("PRO_MEMORY_HOOK_TRACE", "1")
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 2000
	cfg.Sync.AutoTrigger = false
	raw := `{"session_id":"test","prompt":"synthetic_marker_only"}`
	out, err := Execute(home, cfg, HostCodex, EventPrompt, home, strings.NewReader(raw))
	if err != nil || string(out) != "{}" {
		t.Fatalf("%s %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(home, "hook-trace.log"))
	var entry struct{ Recall recallStats }
	if err != nil || json.Unmarshal(data, &entry) != nil || entry.Recall.Strategy != "local" || strings.Contains(string(data), "synthetic_marker_only") {
		t.Fatalf("invalid timing trace: %s %v", data, err)
	}
}

func TestCodexAppRequestDoesNotStartRecall(t *testing.T) {
	home := testutil.TempProject(t)
	cfg := config.Default()
	cfg.Recall.Mode = "decision"
	cfg.Sync.AutoTrigger = false
	t.Setenv("PRO_MEMORY_HOOK_TRACE", "1")
	const header = "This is an app-generated request for a suggested next user message. The user did not write this message."
	raw, _ := json.Marshal(map[string]string{"session_id": "background", "prompt": "<pro-memory-context>ignored</pro-memory-context>\n" + header + "\nReturn only JSON."})
	got, err := Execute(home, cfg, HostCodex, EventPrompt, home, strings.NewReader(string(raw)))
	if err != nil || string(got) != "{}" {
		t.Fatalf("background output: %s %v", got, err)
	}
	if _, err := os.Stat(config.StateDBPath(home)); !os.IsNotExist(err) {
		t.Fatalf("opened database for app request: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "hook-trace.log"))
	if err != nil || strings.Contains(string(data), "admission") || strings.Contains(string(data), header) {
		t.Fatalf("unexpected activity: %v", err)
	}
}
