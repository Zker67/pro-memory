package hook

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestExecuteSkipsDisabledHostAndAllowsOthers(t *testing.T) {
	home := t.TempDir()
	work := testutil.TempProject(t)

	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "# Global Profile\n- prefers concise Chinese replies\n", 20); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Sync.AutoTrigger = false
	if err := cfg.SetHostDisabled(HostClaude, true); err != nil {
		t.Fatal(err)
	}

	// Disabled Claude: SessionStart returns {}, Prompt returns {} and does not enqueue capture.
	out, err := Execute(home, cfg, HostClaude, EventSessionStart, work, strings.NewReader(`{"session_id":"s-claude","cwd":"`+strings.ReplaceAll(work, `\`, `\\`)+`"}`))
	if err != nil {
		t.Fatalf("claude SessionStart: %v", err)
	}
	if strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("expected empty output for disabled claude, got: %s", out)
	}

	out, err = Execute(home, cfg, HostClaude, EventPrompt, work, strings.NewReader(`{"session_id":"s-claude","prompt":"Please remember this important architecture decision for deployment"}`))
	if err != nil {
		t.Fatalf("claude Prompt: %v", err)
	}
	if strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("expected empty prompt output for disabled claude, got: %s", out)
	}

	// Enabled Codex: SessionStart still injects the global profile.
	out, err = Execute(home, cfg, HostCodex, EventSessionStart, work, strings.NewReader(`{"session_id":"s-codex","cwd":"`+strings.ReplaceAll(work, `\`, `\\`)+`"}`))
	if err != nil {
		t.Fatalf("codex SessionStart: %v", err)
	}
	if !strings.Contains(string(out), "prefers concise Chinese replies") {
		t.Fatalf("expected enabled codex to receive profile, got: %s", out)
	}

	// Verify nothing was captured for Claude.
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, err := st.PendingCaptureCount(); err != nil || n != 0 {
		t.Fatalf("expected 0 captures for disabled claude, got %d (err=%v)", n, err)
	}
}

func TestExecuteServiceDisabledFailOpen(t *testing.T) {
	home := t.TempDir()
	work := testutil.TempProject(t)
	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "# Global Profile\n- should not inject when service disabled\n", 20); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Service.Enabled = false

	// Regular host returns {}
	out, err := Execute(home, cfg, HostCodex, EventSessionStart, work, strings.NewReader(`{"session_id":"s1","cwd":"`+strings.ReplaceAll(work, `\`, `\\`)+`"}`))
	if err != nil || strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("expected {} when service disabled, got %q err=%v", out, err)
	}

	// Cursor prompt still returns {"continue":true} so user submission is never blocked.
	out, err = Execute(home, cfg, HostCursor, EventPrompt, work, strings.NewReader(`{"conversation_id":"c1","prompt":"hello world"}`))
	if err != nil || strings.TrimSpace(string(out)) != `{"continue":true}` {
		t.Fatalf("expected cursor continue:true when service disabled, got %q err=%v", out, err)
	}
}
