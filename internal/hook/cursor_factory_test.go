package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestCursorSessionStartAndDeferredFirstToolDelivery(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Collector.Mode = "hook"
	cfg.Sync.AutoTrigger = false

	projDir := filepath.Join(t.TempDir(), "cursor-demo-app")
	_ = os.MkdirAll(projDir, 0o755)
	fakeCursorUserDir := filepath.Join(t.TempDir(), ".cursor")
	_ = os.MkdirAll(fakeCursorUserDir, 0o755)
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	notesPath, _ := store.ResolveProjectNotesPath(home, proj)
	_, _ = store.WriteBoundedMarkdown(notesPath, "# cursor-demo-app\n- Backend uses Go + SQLite WAL.", 40)
	f1, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "pitfall",
		Content:    "Cursor release build requires CGO_ENABLED=0 and ldflags -s -w",
		Tags:       "release,cgo,build",
	})
	f2, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Stripe webhook handler must inspect raw body bytes before JSON unmarshal",
		Tags:       "stripe,webhook",
	})
	_ = st.Close()

	// 1) sessionStart resolves project from workspace_roots[0] (ignoring fallback ~/.cursor/) and outputs additional_context.
	startPayload := map[string]any{
		"session_id":      "cur-sess-1",
		"conversation_id": "cur-sess-1",
		"workspace_roots": []string{projDir},
	}
	rawStart, _ := json.Marshal(startPayload)
	outStart, err := Execute(home, cfg, HostCursor, EventSessionStart, fakeCursorUserDir, strings.NewReader(string(rawStart)))
	if err != nil {
		t.Fatalf("cursor sessionStart err: %v", err)
	}
	var startResp map[string]string
	if err := json.Unmarshal(outStart, &startResp); err != nil {
		t.Fatalf("unmarshal sessionStart: %v (%s)", err, string(outStart))
	}
	if !strings.Contains(startResp["additional_context"], "SQLite WAL") || !strings.Contains(startResp["additional_context"], "[pro-memory sync digest: sha256=") {
		t.Fatalf("expected project notes + footer digest in additional_context, got: %s", string(outStart))
	}

	// 2) beforeSubmitPrompt stages f1, returns {"continue":true}, enqueues user prompt once, and does NOT mark f1 injected yet.
	promptPayload := map[string]any{
		"conversation_id": "cur-sess-1",
		"generation_id":   "gen-1",
		"workspace_roots": []string{projDir},
		"prompt":          "Check CGO_ENABLED release packaging flags",
	}
	rawPrompt, _ := json.Marshal(promptPayload)
	outPrompt, err := Execute(home, cfg, HostCursor, EventPrompt, fakeCursorUserDir, strings.NewReader(string(rawPrompt)))
	if err != nil {
		t.Fatalf("cursor beforeSubmitPrompt err: %v", err)
	}
	var promptResp map[string]any
	if err := json.Unmarshal(outPrompt, &promptResp); err != nil || promptResp["continue"] != true {
		t.Fatalf("expected {\"continue\":true}, got: %s", string(outPrompt))
	}
	if _, hasCtx := promptResp["additional_context"]; hasCtx {
		t.Fatalf("beforeSubmitPrompt must not emit additional_context, got: %s", string(outPrompt))
	}

	st, _ = store.Open(home, config.StateDBPath(home))
	if injected := st.GetInjectedFactIDs("cur-sess-1"); injected[f1.ID] {
		st.Close()
		t.Fatalf("fact %s must NOT be marked injected before tool delivery", f1.ID)
	}
	if pending, _ := st.PendingDeliveryCount(); pending != 1 {
		st.Close()
		t.Fatalf("expected 1 staged pending delivery, got %d", pending)
	}
	if queued, _ := st.PendingCaptureCount(); queued != 1 {
		st.Close()
		t.Fatalf("expected 1 captured user prompt in hook queue, got %d", queued)
	}
	st.Close()

	// 3) First postToolUse claims staged cards and marks f1 as injected.
	toolPayload := map[string]any{
		"conversation_id": "cur-sess-1",
		"generation_id":   "gen-1",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
	}
	rawTool, _ := json.Marshal(toolPayload)
	outTool1, err := Execute(home, cfg, HostCursor, EventToolResult, fakeCursorUserDir, strings.NewReader(string(rawTool)))
	if err != nil {
		t.Fatalf("cursor postToolUse 1 err: %v", err)
	}
	var toolResp1 map[string]string
	if err := json.Unmarshal(outTool1, &toolResp1); err != nil {
		t.Fatalf("unmarshal toolResp1: %v", err)
	}
	if !strings.Contains(toolResp1["additional_context"], "CGO_ENABLED=0") {
		t.Fatalf("expected staged fact in first postToolUse, got: %s", string(outTool1))
	}

	// Second tool result in the SAME turn returns {}.
	outTool2, err := Execute(home, cfg, HostCursor, EventToolResult, fakeCursorUserDir, strings.NewReader(string(rawTool)))
	if err != nil || strings.TrimSpace(string(outTool2)) != "{}" {
		t.Fatalf("expected {} on subsequent tool result in same turn, got: %s (err=%v)", string(outTool2), err)
	}

	st, _ = store.Open(home, config.StateDBPath(home))
	if injected := st.GetInjectedFactIDs("cur-sess-1"); !injected[f1.ID] {
		st.Close()
		t.Fatalf("expected fact %s to be marked injected after atomic claim", f1.ID)
	}
	st.Close()

	// 4) Next turn (gen-2): postToolUseFailure also claims staged cards cleanly.
	prompt2, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-sess-1",
		"generation_id":   "gen-2",
		"workspace_roots": []string{projDir},
		"prompt":          "Fix Stripe webhook verification raw body bug",
	})
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, fakeCursorUserDir, strings.NewReader(string(prompt2)))

	failTool, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-sess-1",
		"generation_id":   "gen-2",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
		"failure_type":    "error",
		"error_message":   "test failed",
	})
	outFailTool, err := Execute(home, cfg, HostCursor, EventToolResult, fakeCursorUserDir, strings.NewReader(string(failTool)))
	if err != nil {
		t.Fatalf("postToolUseFailure err: %v", err)
	}
	if !strings.Contains(string(outFailTool), f2.Content) {
		t.Fatalf("expected postToolUseFailure to deliver staged webhook fact, got: %s", string(outFailTool))
	}
}

func TestCursorParallelToolCallsDeliverExactlyOnce(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Sync.AutoTrigger = false
	projDir := t.TempDir()
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	f, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Database migrations must run inside BEGIN IMMEDIATE transaction",
		Tags:       "sqlite,migration",
	})
	_ = st.Close()

	promptIn, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-parallel-1",
		"generation_id":   "gen-par-1",
		"workspace_roots": []string{projDir},
		"prompt":          "How do database migrations work here?",
	})
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(promptIn)))

	const workers = 8
	toolIn, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-parallel-1",
		"generation_id":   "gen-par-1",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
	})

	var delivered int32
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			out, err := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(toolIn)))
			if err == nil && strings.Contains(string(out), f.Content) {
				atomic.AddInt32(&delivered, 1)
			}
		}()
	}
	close(startGate)
	wg.Wait()

	if got := atomic.LoadInt32(&delivered); got != 1 {
		t.Fatalf("expected exactly 1 delivery across %d parallel tool hooks, got %d", workers, got)
	}
}

func TestCursorPureQAParallelSessionsMissingIDsAndExpiry(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Sync.AutoTrigger = false
	projDir := t.TempDir()
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	f, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Production gRPC port is fixed at 50051 with mTLS enabled",
		Tags:       "grpc,port,mtls",
	})
	_ = st.Close()

	// 1) Pure Q&A turn (no tool call): beforeSubmitPrompt stages card -> stop clears it WITHOUT marking injected.
	p1, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-qa-sess",
		"generation_id":   "gen-qa-1",
		"workspace_roots": []string{projDir},
		"prompt":          "What port does production gRPC use?",
	})
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(p1)))

	stop1, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-qa-sess",
		"generation_id":   "gen-qa-1",
		"workspace_roots": []string{projDir},
		"status":          "completed",
	})
	_, _ = Execute(home, cfg, HostCursor, EventStop, projDir, strings.NewReader(string(stop1)))

	st, _ = store.Open(home, config.StateDBPath(home))
	if cnt, _ := st.PendingDeliveryCount(); cnt != 0 {
		st.Close()
		t.Fatalf("expected stop to clear undelivered pending card, got %d", cnt)
	}
	if injected := st.GetInjectedFactIDs("cur-qa-sess"); injected[f.ID] {
		st.Close()
		t.Fatalf("undelivered fact %s must NOT be marked injected after pure Q&A stop", f.ID)
	}
	st.Close()

	// 2) Next turn asks same topic again -> fact MUST still be eligible and delivered on first tool call.
	p2, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-qa-sess",
		"generation_id":   "gen-qa-2",
		"workspace_roots": []string{projDir},
		"prompt":          "Check production gRPC port and mTLS config",
	})
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(p2)))

	// Cross-session / cross-generation isolation: another session or wrong generation must NOT steal gen-qa-2's card.
	wrongSess, _ := json.Marshal(map[string]any{"conversation_id": "other-sess", "generation_id": "gen-qa-2", "workspace_roots": []string{projDir}})
	if out, _ := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(wrongSess))); strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("wrong session must not claim staged card, got: %s", string(out))
	}
	wrongGen, _ := json.Marshal(map[string]any{"conversation_id": "cur-qa-sess", "generation_id": "gen-qa-999", "workspace_roots": []string{projDir}})
	if out, _ := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(wrongGen))); strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("wrong generation must not claim staged card, got: %s", string(out))
	}

	// Correct session + generation claims it cleanly.
	rightTool, _ := json.Marshal(map[string]any{"conversation_id": "cur-qa-sess", "generation_id": "gen-qa-2", "workspace_roots": []string{projDir}})
	outRight, _ := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(rightTool)))
	if !strings.Contains(string(outRight), "50051") {
		t.Fatalf("expected re-selected fact to be delivered in gen-qa-2, got: %s", string(outRight))
	}

	// 3) Missing conversation_id or generation_id skips staging cleanly and returns {"continue":true}.
	missingGen, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-missing-gen",
		"workspace_roots": []string{projDir},
		"prompt":          "Check production gRPC port 50051",
	})
	outMiss, _ := Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(missingGen)))
	if strings.TrimSpace(string(outMiss)) != `{"continue":true}` {
		t.Fatalf("expected continue:true when generation_id missing, got: %s", string(outMiss))
	}
	st, _ = store.Open(home, config.StateDBPath(home))
	if cnt, _ := st.PendingDeliveryCount(); cnt != 0 {
		st.Close()
		t.Fatalf("expected 0 pending deliveries when generation_id missing, got %d", cnt)
	}

	// 4) Expired pending delivery (e.g. abnormal crash) cannot be claimed and is cleaned up.
	_ = st.StagePendingDelivery("crashed-sess", "gen-old", HostCursor, proj.Key, []string{f.ID}, "stale context", time.Second)
	time.Sleep(1100 * time.Millisecond)
	if txt, claimed, err := st.ClaimPendingDelivery(nil, "crashed-sess", "gen-old"); err != nil || claimed || txt != "" {
		st.Close()
		t.Fatalf("expected expired pending delivery to be unclaimable, got claimed=%v txt=%q err=%v", claimed, txt, err)
	}
	st.Close()
}

func TestFactoryDroidNativePerTurnInjectionAndStopTrigger(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Collector.Mode = "hook"
	cfg.Sync.AutoTrigger = true
	cfg.Sync.MinNewMessages = 1
	cfg.LLM.Provider = "ollama"
	cfg.LLM.Model = "qwen2.5:7b"

	projDir := t.TempDir()
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	notesPath, _ := store.ResolveProjectNotesPath(home, proj)
	_, _ = store.WriteBoundedMarkdown(notesPath, "# factory-demo\n- Service runs on port 9090.", 40)
	_, _ = st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Factory billing pipeline uses PostgreSQL advisory locks for nightly settlement",
		Tags:       "postgres,billing,settlement",
	})
	_ = st.Close()

	// 1) SessionStart returns hookSpecificOutput.additionalContext.
	startIn, _ := json.Marshal(map[string]any{"session_id": "fac-1", "cwd": projDir, "source": "startup"})
	outStart, err := Execute(home, cfg, HostFactory, EventSessionStart, projDir, strings.NewReader(string(startIn)))
	if err != nil {
		t.Fatalf("factory SessionStart err: %v", err)
	}
	if !strings.Contains(string(outStart), `"hookEventName":"SessionStart"`) || !strings.Contains(string(outStart), "port 9090") {
		t.Fatalf("unexpected factory SessionStart output: %s", string(outStart))
	}

	// 2) UserPromptSubmit recalls card directly in the same turn AND captures prompt once for hook collector.
	promptIn, _ := json.Marshal(map[string]any{
		"session_id": "fac-1",
		"cwd":        projDir,
		"prompt":     "How does nightly billing settlement handle concurrency locks?",
	})
	outPrompt, err := Execute(home, cfg, HostFactory, EventPrompt, projDir, strings.NewReader(string(promptIn)))
	if err != nil {
		t.Fatalf("factory UserPromptSubmit err: %v", err)
	}
	if !strings.Contains(string(outPrompt), `"hookEventName":"UserPromptSubmit"`) || !strings.Contains(string(outPrompt), "advisory locks") {
		t.Fatalf("expected immediate card recall in factory UserPromptSubmit, got: %s", string(outPrompt))
	}

	// 3) Stop (without prompt payload) triggers background idle consolidation without dropping captured prompt.
	origIdle := BackgroundIdleSpawner
	defer func() { BackgroundIdleSpawner = origIdle }()
	spawned := 0
	BackgroundIdleSpawner = func(string) error {
		spawned++
		return nil
	}

	stopIn, _ := json.Marshal(map[string]any{"session_id": "fac-1", "cwd": projDir, "stop_hook_active": false})
	outStop, err := Execute(home, cfg, HostFactory, EventStop, projDir, strings.NewReader(string(stopIn)))
	if err != nil || strings.TrimSpace(string(outStop)) != "{}" {
		t.Fatalf("unexpected factory Stop output: %s (err=%v)", string(outStop), err)
	}
	if spawned != 1 {
		t.Fatalf("expected factory Stop to spawn idle background sync once, got %d", spawned)
	}

	st, _ = store.Open(home, config.StateDBPath(home))
	if q, _ := st.PendingCaptureCount(); q != 1 {
		st.Close()
		t.Fatalf("expected exactly 1 captured prompt in queue from UserPromptSubmit, got %d", q)
	}
	st.Close()
}

func TestInstallerAllSixHostsIdempotencySpacesAndLegacyFactory(t *testing.T) {
	fakeHome := t.TempDir()
	binWithSpaces := `C:\Program Files\My Tools\pro-memory.exe`

	// Seed pre-existing third-party hooks across hosts, including:
	// - Claude sharing a matcher group with a third-party hook
	// - Cursor with an existing afterFileEdit hook
	// - Factory with ONLY a legacy ~/.factory/hooks/hooks.json file
	claudePath, _ := hostConfigPathForHome(fakeHome, HostClaude)
	_ = os.MkdirAll(filepath.Dir(claudePath), 0o700)
	_ = os.WriteFile(claudePath, []byte(`{
  "hooks": {
    "SessionStart": [
      {
        "matcher": "",
        "hooks": [
          {"type": "command", "command": "echo third-party-session-start"},
          {"type": "command", "command": "\"C:\\Old Path\\pro-memory.exe\" hook --host claude --event session-start"}
        ]
      }
    ]
  }
}`), 0o600)

	cursorPath, _ := hostConfigPathForHome(fakeHome, HostCursor)
	_ = os.MkdirAll(filepath.Dir(cursorPath), 0o700)
	_ = os.WriteFile(cursorPath, []byte(`{
  "version": 1,
  "hooks": {
    "afterFileEdit": [
      {"command": "./hooks/format.sh"}
    ]
  }
}`), 0o600)

	legacyFactory := legacyFactoryHooksPath(fakeHome)
	_ = os.MkdirAll(filepath.Dir(legacyFactory), 0o700)
	_ = os.WriteFile(legacyFactory, []byte(`{
  "PreToolUse": [
    {
      "matcher": "Execute",
      "hooks": [
        {"type": "command", "command": "echo keep-legacy-factory-hook"}
      ]
    }
  ]
}`), 0o600)

	// Install all 6 hosts TWICE to verify idempotency.
	for round := 0; round < 2; round++ {
		for _, h := range AllHosts() {
			if _, err := InstallAtHome(fakeHome, h, binWithSpaces, false); err != nil {
				t.Fatalf("round %d InstallAtHome(%s): %v", round+1, h, err)
			}
		}
	}

	// Verify StatusAllAtHome detects all 6 hosts as installed.
	statuses := StatusAllAtHome(fakeHome)
	if len(statuses) != 6 {
		t.Fatalf("expected 6 hosts in AllHosts(), got %d", len(statuses))
	}
	for _, st := range statuses {
		if !st.Installed {
			t.Fatalf("expected host %s installed=true, got %+v", st.Host, st)
		}
	}

	// Verify Claude has exactly 1 pro-memory SessionStart entry and preserved third-party hook in the same matcher group.
	rawClaude, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(rawClaude), "echo third-party-session-start") {
		t.Fatalf("claude third-party hook was lost:\n%s", string(rawClaude))
	}
	if cnt := strings.Count(string(rawClaude), "--event session-start"); cnt != 1 {
		t.Fatalf("expected exactly 1 claude session-start entry after double install, got %d:\n%s", cnt, string(rawClaude))
	}

	// Verify Cursor has version: 1, preserved afterFileEdit, and exactly 1 entry per pro-memory event.
	rawCursor, _ := os.ReadFile(cursorPath)
	if !strings.Contains(string(rawCursor), `"version": 1`) || !strings.Contains(string(rawCursor), "./hooks/format.sh") {
		t.Fatalf("cursor config missing version or third-party hook:\n%s", string(rawCursor))
	}
	if cnt := strings.Count(string(rawCursor), "--event tool-result"); cnt != 2 { // postToolUse + postToolUseFailure
		t.Fatalf("expected 2 cursor tool-result entries (postToolUse + postToolUseFailure), got %d:\n%s", cnt, string(rawCursor))
	}

	// Verify Factory migrated legacy ~/.factory/hooks/hooks.json third-party hook into ~/.factory/hooks.json.
	factoryPath, _ := hostConfigPathForHome(fakeHome, HostFactory)
	rawFactory, _ := os.ReadFile(factoryPath)
	if !strings.Contains(string(rawFactory), "echo keep-legacy-factory-hook") {
		t.Fatalf("factory legacy PreToolUse hook was not preserved in new hooks.json:\n%s", string(rawFactory))
	}
	if cnt := strings.Count(string(rawFactory), "--event prompt"); cnt != 1 {
		t.Fatalf("expected exactly 1 factory prompt entry after double install, got %d:\n%s", cnt, string(rawFactory))
	}

	// Uninstall all 6 hosts and verify pro-memory entries are removed while third-party hooks remain intact.
	for _, h := range AllHosts() {
		if _, err := UninstallAtHome(fakeHome, h, false); err != nil {
			t.Fatalf("UninstallAtHome(%s): %v", h, err)
		}
	}
	for _, st := range StatusAllAtHome(fakeHome) {
		if st.Installed {
			t.Fatalf("expected host %s installed=false after uninstall, got %+v", st.Host, st)
		}
	}
	rawClaudeAfter, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(rawClaudeAfter), "echo third-party-session-start") {
		t.Fatalf("claude third-party hook lost after uninstall:\n%s", string(rawClaudeAfter))
	}
	rawCursorAfter, _ := os.ReadFile(cursorPath)
	if !strings.Contains(string(rawCursorAfter), "./hooks/format.sh") {
		t.Fatalf("cursor third-party hook lost after uninstall:\n%s", string(rawCursorAfter))
	}
	rawFactoryAfter, _ := os.ReadFile(factoryPath)
	if !strings.Contains(string(rawFactoryAfter), "echo keep-legacy-factory-hook") {
		t.Fatalf("factory legacy third-party hook lost after uninstall:\n%s", string(rawFactoryAfter))
	}
}

func TestCursorSameGenerationMultiplePromptsMergePendingDeliveries(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Collector.Mode = "hook"
	cfg.Sync.AutoTrigger = false

	projDir := filepath.Join(t.TempDir(), "cursor-merge-app")
	_ = os.MkdirAll(projDir, 0o755)
	proj := project.Resolve(projDir)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	f1, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "pitfall",
		Content:    "Cursor release build requires CGO_ENABLED=0 and ldflags -s -w",
		Tags:       "release,cgo,build",
	})
	f2, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "planned",
		Content:    "Stripe webhook handler planned to move to raw body middleware",
		Tags:       "stripe,webhook",
	})
	_ = st.Close()

	// Submit two distinct prompts within the SAME generation_id before any postToolUse claims them.
	p1, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-merge-sess",
		"generation_id":   "gen-shared",
		"workspace_roots": []string{projDir},
		"prompt":          "Check CGO_ENABLED release packaging flags",
	})
	p2, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-merge-sess",
		"generation_id":   "gen-shared",
		"workspace_roots": []string{projDir},
		"prompt":          "Also inspect Stripe webhook raw body middleware",
	})
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(p1)))
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(p2)))

	// Claim on first eligible tool call -> must deliver BOTH f1 and f2 inside a single <pro-memory-context> block.
	toolIn, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-merge-sess",
		"generation_id":   "gen-shared",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
	})
	outTool, err := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(toolIn)))
	if err != nil {
		t.Fatalf("postToolUse err: %v", err)
	}
	var resp map[string]string
	if err := json.Unmarshal(outTool, &resp); err != nil {
		t.Fatalf("unmarshal tool output: %v (%s)", err, string(outTool))
	}
	ctxText := resp["additional_context"]
	if !strings.Contains(ctxText, "CGO_ENABLED=0") || !strings.Contains(ctxText, "Stripe webhook") {
		t.Fatalf("expected merged context containing both f1 and f2, got:\n%s", ctxText)
	}
	if strings.Count(ctxText, "<pro-memory-context>") != 1 || strings.Count(ctxText, "</pro-memory-context>") != 1 {
		t.Fatalf("expected single <pro-memory-context> wrapper after merge, got:\n%s", ctxText)
	}
	if !strings.Contains(ctxText, "entries tagged /planned") {
		t.Fatalf("expected /planned warning preserved in merged header, got:\n%s", ctxText)
	}

	st, _ = store.Open(home, config.StateDBPath(home))
	injected := st.GetInjectedFactIDs("cur-merge-sess")
	st.Close()
	if !injected[f1.ID] || !injected[f2.ID] {
		t.Fatalf("expected both %s and %s recorded as injected after atomic claim, got %+v", f1.ID, f2.ID, injected)
	}
}

func TestCursorPostToolUseConversationIDGenerationFallback(t *testing.T) {
	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "cursor-gen-fallback")
	_ = os.MkdirAll(projDir, 0o755)
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.Sync.AutoTrigger = false
	cfg.Injection.MinScore = 1.0

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	proj := project.Resolve(projDir)
	_ = st.UpsertProject(proj)
	f1, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Always build with CGO_ENABLED=0 for Windows release binaries",
		Tags:       "build,windows",
	})
	_ = st.Close()

	// beforeSubmitPrompt receives a per-turn UUID as generation_id.
	promptIn, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-conv-1",
		"generation_id":   "turn-uuid-abc",
		"workspace_roots": []string{projDir},
		"prompt":          "Check CGO_ENABLED Windows release build flags",
	})
	outPrompt, err := Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(promptIn)))
	if err != nil {
		t.Fatalf("beforeSubmitPrompt err: %v", err)
	}
	if strings.TrimSpace(string(outPrompt)) != `{"continue":true}` {
		t.Fatalf("expected continue:true, got %s", string(outPrompt))
	}

	// Another session must NOT claim cur-conv-1's staged card.
	otherTool, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-conv-2",
		"generation_id":   "cur-conv-2",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
	})
	if outOther, _ := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(otherTool))); strings.Contains(string(outOther), "CGO_ENABLED=0") {
		t.Fatalf("other session must not claim cur-conv-1 card: %s", string(outOther))
	}

	// Parallel postToolUse hooks receive generation_id == conversation_id (real Cursor behavior).
	toolPayload, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-conv-1",
		"generation_id":   "cur-conv-1",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
	})
	const workers = 4
	results := make([][]byte, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			out, _ := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(toolPayload)))
			results[idx] = out
		}(i)
	}
	wg.Wait()

	delivered := 0
	for _, out := range results {
		if strings.Contains(string(out), "CGO_ENABLED=0") {
			delivered++
		}
	}
	if delivered != 1 {
		t.Fatalf("expected exactly 1 atomic delivery across %d parallel tool calls, got %d", workers, delivered)
	}

	st, _ = store.Open(home, config.StateDBPath(home))
	injected := st.GetInjectedFactIDs("cur-conv-1")
	pending, _ := st.PendingDeliveryCount()
	st.Close()
	if !injected[f1.ID] {
		t.Fatalf("expected %s recorded in inject_state after fallback claim, got %+v", f1.ID, injected)
	}
	if pending != 0 {
		t.Fatalf("expected 0 pending deliveries left, got %d", pending)
	}
}

func TestCursorSkipsReadAndDeliversStaticHeaderFallbackOnce(t *testing.T) {
	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "cursor-read-static")
	_ = os.MkdirAll(projDir, 0o755)
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	cfg.Collector.Mode = "hook"
	cfg.Sync.AutoTrigger = false
	cfg.Injection.MinScore = 1.0

	proj := project.Resolve(projDir)
	_, _ = store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "## Global\n- Prefer systematic fixes.", 25)
	notesPath, _ := store.ResolveProjectNotesPath(home, proj)
	_, _ = store.WriteBoundedMarkdown(notesPath, "# cursor-read-static\n- Uses Go + SQLite WAL.", 40)

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	_ = st.UpsertProject(proj)
	f1, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Always build with CGO_ENABLED=0 for Windows release binaries",
		Tags:       "build,windows",
	})
	_ = st.Close()

	// Stage dynamic card via beforeSubmitPrompt.
	promptIn, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-read-sess",
		"generation_id":   "turn-1",
		"workspace_roots": []string{projDir},
		"prompt":          "Check CGO_ENABLED Windows release build flags",
	})
	_, _ = Execute(home, cfg, HostCursor, EventPrompt, projDir, strings.NewReader(string(promptIn)))

	// 1) Read / read_file postToolUse must NOT claim pending_deliveries or static header fallback.
	for _, readName := range []string{"Read", "read_file"} {
		readPayload, _ := json.Marshal(map[string]any{
			"conversation_id": "cur-read-sess",
			"generation_id":   "cur-read-sess",
			"workspace_roots": []string{projDir},
			"tool_name":       readName,
		})
		outRead, err := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(readPayload)))
		if err != nil || strings.TrimSpace(string(outRead)) != "{}" {
			t.Fatalf("expected {} for skipped Cursor tool %q, got: %s (err=%v)", readName, string(outRead), err)
		}
	}

	st, _ = store.Open(home, config.StateDBPath(home))
	if pending, _ := st.PendingDeliveryCount(); pending != 1 {
		st.Close()
		t.Fatalf("Read must not consume pending_deliveries, got %d", pending)
	}
	st.Close()

	// 2) Parallel eligible tool calls (Shell/Grep) deliver BOTH static header and staged card atomically ONCE.
	shellPayload, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-read-sess",
		"generation_id":   "cur-read-sess",
		"workspace_roots": []string{projDir},
		"tool_name":       "Shell",
	})
	const workers = 4
	results := make([][]byte, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			out, _ := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(shellPayload)))
			results[idx] = out
		}(i)
	}
	wg.Wait()

	staticCount, dynamicCount := 0, 0
	for _, out := range results {
		s := string(out)
		if strings.Contains(s, "Prefer systematic fixes.") && strings.Contains(s, "SQLite WAL") {
			staticCount++
		}
		if strings.Contains(s, f1.Content) {
			dynamicCount++
		}
	}
	if staticCount != 1 || dynamicCount != 1 {
		t.Fatalf("expected static header once and dynamic card once across %d workers, got static=%d dynamic=%d", workers, staticCount, dynamicCount)
	}

	// 3) Subsequent eligible tool call in same session returns {} (no duplicate static header).
	outLater, err := Execute(home, cfg, HostCursor, EventToolResult, projDir, strings.NewReader(string(shellPayload)))
	if err != nil || strings.TrimSpace(string(outLater)) != "{}" {
		t.Fatalf("expected {} on subsequent tool call after static header claimed, got: %s (err=%v)", string(outLater), err)
	}

	// 4) Even with prompt_recall=false, a brand-new session still delivers static header fallback once on first non-Read tool.
	cfgNoRecall := cfg
	cfgNoRecall.Injection.PromptRecall = false
	newSessTool, _ := json.Marshal(map[string]any{
		"conversation_id": "cur-static-only-sess",
		"generation_id":   "cur-static-only-sess",
		"workspace_roots": []string{projDir},
		"tool_name":       "Grep",
	})
	outStaticOnly, err := Execute(home, cfgNoRecall, HostCursor, EventToolResult, projDir, strings.NewReader(string(newSessTool)))
	if err != nil || !strings.Contains(string(outStaticOnly), "SQLite WAL") {
		t.Fatalf("expected static header fallback when prompt_recall=false, got: %s (err=%v)", string(outStaticOnly), err)
	}
	outStaticSecond, _ := Execute(home, cfgNoRecall, HostCursor, EventToolResult, projDir, strings.NewReader(string(newSessTool)))
	if strings.TrimSpace(string(outStaticSecond)) != "{}" {
		t.Fatalf("expected {} on second call when prompt_recall=false, got: %s", string(outStaticSecond))
	}
}
