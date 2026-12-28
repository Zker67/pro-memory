package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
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
	home := t.TempDir()
	t.Setenv("PRO_MEMORY_HOOK_TRACE", "1")
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 2000
	cfg.Collector.Mode = "wake"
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
