package hook

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

func TestHookSessionStartPromptDedupAndAntiReread(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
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

func TestStopHookShortCircuitsWithoutModelAndSpawnsIdleWorker(t *testing.T) {
	origIdleSpawner := BackgroundIdleSpawner
	origCatchupSpawner := BackgroundSpawner
	idleSpawnCount := 0
	catchupSpawnCount := 0
	BackgroundIdleSpawner = func(binPath string) error {
		idleSpawnCount++
		return nil
	}
	BackgroundSpawner = func(binPath string) error {
		catchupSpawnCount++
		return nil
	}
	defer func() {
		BackgroundIdleSpawner = origIdleSpawner
		BackgroundSpawner = origCatchupSpawner
	}()

	home := t.TempDir()
	projDir := t.TempDir()
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.LLM.APIKeyEnv = "NON_EXISTENT_TEST_KEY_FOR_HOOK"
	cfg.Sync.AutoTrigger = true
	cfg.Sync.MinNewMessages = 2
	cfg.Sync.CooldownSeconds = 300

	// 1) Without API key / model ready, Stop hook must silently skip spawning and avoid touching activity.ts
	stopIn1 := `{"session_id":"s1","cwd":` + mustJSON(projDir) + `,"prompt":"Architecture decision one for hook queue testing"}`
	stopIn2 := `{"session_id":"s1","cwd":` + mustJSON(projDir) + `,"prompt":"Architecture decision two for hook queue testing"}`
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn1))
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn2))
	if idleSpawnCount != 0 || catchupSpawnCount != 0 {
		t.Fatalf("expected 0 background spawns when LLM is not configured, got idle=%d catchup=%d", idleSpawnCount, catchupSpawnCount)
	}
	if _, ok := syncer.LastActivityTime(home); ok {
		t.Fatalf("expected no activity marker when LLM is not configured")
	}

	// 2) Configure local credentials.json -> next Stop refreshes activity.ts, spawns idle worker once,
	// and does NOT burn last_sync_at before actual consolidation runs.
	if err := config.SaveAPIKey(home, "dummy-local-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn1))
	if idleSpawnCount != 1 {
		t.Fatalf("expected 1 idle background spawn once LLM is ready and threshold met, got %d", idleSpawnCount)
	}
	if _, ok := syncer.LastActivityTime(home); !ok {
		t.Fatalf("expected activity marker to be refreshed on Stop")
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if lastSync, _ := st.GetWatermark(LastSyncWatermarkKey); lastSync != "" {
		_ = st.Close()
		t.Fatalf("expected Stop hook NOT to burn last_sync_at cooldown before LLM runs, got %q", lastSync)
	}
	_ = st.Close()

	// 3) Immediate subsequent Stop must be guarded against duplicate spawns
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn2))
	if idleSpawnCount != 1 {
		t.Fatalf("expected anti-race spawn guard to keep idleSpawnCount=1, got %d", idleSpawnCount)
	}

	// 4) Holding sync.lock prevents new spawns while still refreshing activity marker
	oldTime := time.Now().Add(-10 * time.Minute)
	if err := syncer.TouchActivityAt(home, oldTime); err != nil {
		t.Fatalf("set old activity: %v", err)
	}
	lock, err := syncer.AcquireLock(home)
	if err != nil {
		t.Fatalf("acquire lock: %v", err)
	}
	defer lock.Release()
	_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(stopIn2))
	if idleSpawnCount != 1 {
		t.Fatalf("expected locked sync to skip spawning, got %d", idleSpawnCount)
	}
	if updated, ok := syncer.LastActivityTime(home); !ok || !updated.After(oldTime) {
		t.Fatalf("expected Stop to refresh activity marker even while sync.lock is held")
	}
}

func TestSessionStartCatchesUpMatureBacklogOnly(t *testing.T) {
	origCatchupSpawner := BackgroundSpawner
	catchupCount := 0
	BackgroundSpawner = func(binPath string) error {
		catchupCount++
		return nil
	}
	defer func() { BackgroundSpawner = origCatchupSpawner }()

	home := t.TempDir()
	projDir := t.TempDir()
	proj := project.Resolve(projDir)
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.LLM.APIKeyEnv = "NON_EXISTENT_TEST_KEY_FOR_HOOK"
	cfg.Sync.AutoTrigger = true
	cfg.Sync.IdleGraceSeconds = 120
	cfg.Sync.MinNewMessages = 1
	cfg.Sync.CooldownSeconds = 300
	if err := config.SaveAPIKey(home, "dummy-local-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	// Seed a static project note so SessionStart output is also verified intact
	if _, err := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: proj.Key,
		Category:   "decision",
		Content:    "Use idle debounce for background consolidation",
	}); err != nil {
		t.Fatalf("add fact: %v", err)
	}
	if _, _, err := st.WriteProjectNotes(proj, "- Use idle debounce for background consolidation", 40); err != nil {
		t.Fatalf("write notes: %v", err)
	}

	// 1) Fresh capture (< 120s old) must NOT trigger SessionStart catch-up
	if err := st.EnqueueCapture(store.QueuedEvent{
		Host:        HostClaude,
		SessionID:   "fresh-s",
		ProjectKey:  proj.Key,
		ProjectName: proj.Name,
		ProjectRoot: proj.Root,
		Role:        "user",
		Text:        "Fresh turn still inside idle grace window",
		CreatedAt:   time.Now().Unix() - 10,
	}); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}
	_ = st.Close()

	startIn := `{"session_id":"next-1","cwd":` + mustJSON(projDir) + `}`
	out1, err := Execute(home, cfg, HostClaude, EventSessionStart, projDir, strings.NewReader(startIn))
	if err != nil {
		t.Fatalf("session-start 1: %v", err)
	}
	if !strings.Contains(string(out1), "idle debounce") {
		t.Fatalf("expected static header intact, got: %s", string(out1))
	}
	if catchupCount != 0 {
		t.Fatalf("expected 0 catch-up spawns for fresh capture, got %d", catchupCount)
	}

	// 2) Mature capture (> 120s old) triggers immediate catch-up spawn while returning static header
	st, err = store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if err := st.EnqueueCapture(store.QueuedEvent{
		Host:        HostClaude,
		SessionID:   "old-s",
		ProjectKey:  proj.Key,
		ProjectName: proj.Name,
		ProjectRoot: proj.Root,
		Role:        "user",
		Text:        "Decisive architecture decision left over before abrupt exit",
		CreatedAt:   time.Now().Unix() - 300,
	}); err != nil {
		t.Fatalf("enqueue mature: %v", err)
	}
	_ = st.Close()

	out2, err := Execute(home, cfg, HostClaude, EventSessionStart, projDir, strings.NewReader(startIn))
	if err != nil {
		t.Fatalf("session-start 2: %v", err)
	}
	if !strings.Contains(string(out2), "idle debounce") {
		t.Fatalf("expected static header intact on catch-up, got: %s", string(out2))
	}
	if catchupCount != 1 {
		t.Fatalf("expected 1 catch-up spawn for mature backlog, got %d", catchupCount)
	}

	// 3) If last_sync_at is within CooldownSeconds, catch-up skips spawning
	st, err = store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("reopen store 3: %v", err)
	}
	_ = st.SetWatermark(LastSpawnWatermarkKey, strconv.FormatInt(time.Now().Unix()-60, 10))
	_ = st.SetWatermark(LastSyncWatermarkKey, strconv.FormatInt(time.Now().Unix()-30, 10))
	_ = st.Close()

	_, _ = Execute(home, cfg, HostClaude, EventSessionStart, projDir, strings.NewReader(startIn))
	if catchupCount != 1 {
		t.Fatalf("expected cooldown to skip catch-up spawn, got %d", catchupCount)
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
	projDir := t.TempDir()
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
	projDir := t.TempDir()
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

func TestMidTurnMultiplePromptsCapturedAtSubmitAndDeduplicatedOnStop(t *testing.T) {
	home := t.TempDir()
	projDir := t.TempDir()
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.Injection.TimeoutMS = 1500
	cfg.Sync.AutoTrigger = false

	// User submits an initial prompt, then injects two short mid-turn interjections before AI finishes.
	p1 := `{"session_id":"mid-1","cwd":` + mustJSON(projDir) + `,"prompt":"帮我改造一下用户表的清理逻辑"}`
	p2 := `{"session_id":"mid-1","cwd":` + mustJSON(projDir) + `,"prompt":"别删表"}`
	p3 := `{"session_id":"mid-1","cwd":` + mustJSON(projDir) + `,"prompt":"改用软删除"}`
	// Filler chatter must NOT pollute capture_queue.
	pChatter := `{"session_id":"mid-1","cwd":` + mustJSON(projDir) + `,"prompt":"好的"}`

	for _, raw := range []string{p1, p2, p3, pChatter} {
		if _, err := Execute(home, cfg, HostClaude, EventPrompt, projDir, strings.NewReader(raw)); err != nil {
			t.Fatalf("prompt err: %v", err)
		}
	}

	// Stop carrying the last prompt must deduplicate against EventPrompt rather than enqueuing a duplicate.
	if _, err := Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(p3)); err != nil {
		t.Fatalf("stop err: %v", err)
	}

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if cnt, _ := st.PendingCaptureCount(); cnt != 3 {
		t.Fatalf("expected 3 captured user prompts (chatter skipped, stop deduped), got %d", cnt)
	}
}

func TestCatchupResumesStagedJobsWithoutNewCaptures(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.Sync.MinNewMessages = 10
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jobs := []store.SyncJob{{Source: "hook", Messages: []byte("staged")}}
	if err := st.StageSyncJobs(jobs, nil, 0); err != nil {
		t.Fatal(err)
	}
	original := BackgroundSpawner
	defer func() { BackgroundSpawner = original }()
	starts := 0
	BackgroundSpawner = func(string) error {
		starts++
		return nil
	}
	if err := st.FailSyncJob(jobs[0].ID, -1); err != nil {
		t.Fatal(err)
	}
	maybeSpawnCatchupSync(home, cfg, nil)
	if starts != 0 {
		t.Fatal("paused work triggered a worker")
	}
	if err := st.ResumeSyncJobs("hook"); err != nil {
		t.Fatal(err)
	}
	maybeSpawnCatchupSync(home, cfg, nil)
	if starts != 1 {
		t.Fatal("staged jobs did not trigger catch-up")
	}
}

func TestRunBoundedCatchupWaitsForInFlightSpawn(t *testing.T) {
	origCatchupSpawner := BackgroundSpawner
	var spawnCompleted atomic.Bool
	BackgroundSpawner = func(binPath string) error {
		// Simulate Windows CreateProcessW crossing the check budget.
		time.Sleep(120 * time.Millisecond)
		spawnCompleted.Store(true)
		return nil
	}
	defer func() { BackgroundSpawner = origCatchupSpawner }()

	home := t.TempDir()
	projDir := t.TempDir()
	proj := project.Resolve(projDir)
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.LLM.APIKeyEnv = "NON_EXISTENT_TEST_KEY_FOR_HOOK"
	cfg.Sync.AutoTrigger = true
	cfg.Sync.IdleGraceSeconds = 120
	cfg.Sync.MinNewMessages = 1
	cfg.Sync.CooldownSeconds = 300
	if err := config.SaveAPIKey(home, "dummy-local-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.EnqueueCapture(store.QueuedEvent{
		Host:        HostClaude,
		SessionID:   "stale-s",
		ProjectKey:  proj.Key,
		ProjectName: proj.Name,
		ProjectRoot: proj.Root,
		Role:        "user",
		Text:        "Mature backlog entry waiting for catch-up sync",
		CreatedAt:   time.Now().Unix() - 300,
	}); err != nil {
		t.Fatalf("enqueue mature: %v", err)
	}
	_ = st.Close()

	// Budget (40ms) is shorter than the simulated CreateProcessW (120ms): runBoundedCatchup must wait for
	// the in-flight spawn to finish instead of returning early and letting ExitProcess freeze the child.
	runBoundedCatchup(home, cfg, 40*time.Millisecond)
	if !spawnCompleted.Load() {
		t.Fatalf("expected runBoundedCatchup to wait for in-flight BackgroundSpawner to finish")
	}
}

func TestParallelStopHooksSpawnAtMostOneWorker(t *testing.T) {
	origIdleSpawner := BackgroundIdleSpawner
	var idleSpawns atomic.Int32
	BackgroundIdleSpawner = func(binPath string) error {
		idleSpawns.Add(1)
		return nil
	}
	defer func() { BackgroundIdleSpawner = origIdleSpawner }()

	home := t.TempDir()
	projDir := t.TempDir()
	cfg := config.Default()
	cfg.Collector.Mode = "hook"
	cfg.LLM.APIKeyEnv = "NON_EXISTENT_TEST_KEY_FOR_HOOK"
	cfg.Sync.AutoTrigger = true
	cfg.Sync.MinNewMessages = 1
	if err := config.SaveAPIKey(home, "dummy-local-key"); err != nil {
		t.Fatalf("save key: %v", err)
	}

	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	proj := project.Resolve(projDir)
	if err := st.EnqueueCapture(store.QueuedEvent{
		Host:        HostClaude,
		SessionID:   "stop-race",
		ProjectKey:  proj.Key,
		ProjectName: proj.Name,
		ProjectRoot: proj.Root,
		Role:        "user",
		Text:        "Substantive decision ready for stop sync",
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	_ = st.Close()

	const parallel = 6
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			in := `{"session_id":"stop-race-` + strconv.Itoa(idx) + `","cwd":` + mustJSON(projDir) + `}`
			<-startCh
			_, _ = Execute(home, cfg, HostClaude, EventStop, projDir, strings.NewReader(in))
		}(i)
	}
	close(startCh)
	wg.Wait()

	if idleSpawns.Load() != 1 {
		t.Fatalf("expected strictly 1 idle worker across %d parallel Stop hooks, got %d", parallel, idleSpawns.Load())
	}
}
