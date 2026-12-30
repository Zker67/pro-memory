package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestMergeRelevantFactsDeduplicatesAndIncludesOlderFacts(t *testing.T) {
	existingGlobal := []store.Fact{{ID: "mem_g1", Scope: store.ScopeGlobal, Content: "Prefer concise replies"}}
	existingProj := []store.Fact{{ID: "mem_p1", Scope: store.ScopeProject, Content: "Recent decision"}}
	related := []store.Fact{
		{ID: "mem_p1", Scope: store.ScopeProject, Content: "Recent decision"},
		{ID: "mem_p_old", Scope: store.ScopeProject, Content: "Older port 8080 decision beyond top-60 window"},
		{ID: "mem_g_old", Scope: store.ScopeGlobal, Content: "Older global preference"},
	}

	gotG, gotP := mergeRelevantFacts(existingGlobal, existingProj, related)
	if len(gotG) != 2 || gotG[1].ID != "mem_g_old" {
		t.Fatalf("expected 2 deduplicated global facts including mem_g_old, got %+v", gotG)
	}
	if len(gotP) != 2 || gotP[1].ID != "mem_p_old" {
		t.Fatalf("expected 2 deduplicated project facts including mem_p_old, got %+v", gotP)
	}
}

func TestBuildSystemPromptContainsSignalDisciplineGuardrails(t *testing.T) {
	prompt := buildSystemPrompt(25, 40)
	if !strings.Contains(prompt, "Signal discipline") || !strings.Contains(prompt, "trivially read from the repo") {
		t.Fatalf("expected environment-unobservable discipline guardrail in prompt")
	}
	if !strings.Contains(prompt, "pasted external web articles") {
		t.Fatalf("expected external web article exclusion guardrail in prompt")
	}
	if !strings.Contains(prompt, `category "planned"`) || normalizeCategory("planned") != "planned" {
		t.Fatalf("expected planned category guardrail and normalization")
	}
	if !strings.Contains(prompt, "AGENTS.md / CLAUDE.md / GEMINI.md / .agents/rules/") {
		t.Fatalf("expected repository rule deduplication guardrail in prompt")
	}
	if !strings.Contains(prompt, "Prompt Cache") {
		t.Fatalf("expected Prompt Cache stability guardrail in prompt")
	}
}

func TestBuildSystemPromptRejectsProgressSnapshotsAndRestrainsPlanned(t *testing.T) {
	prompt := buildSystemPrompt(25, 40)
	for _, want := range []string{
		"High-yield categories first",
		`("preference")`, `("workflow")`, `("pitfall")`, `("decision")`,
		"NEVER store short-lived progress snapshots",
		"not yet committed/pushed", "packaged version 0.x.y", "unit tests all green", "review scored NN",
		`"planned" is exceptional, NOT a default bucket`,
		`at most 1 "planned" fact per batch`,
		"never exceed 200 characters",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected distillation prompt to contain %q", want)
		}
	}
}

func TestHubConsolidationRoutingAllowListAndReferenceProtection(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	hubDir := testutil.TempProject(t)
	hubID := project.Resolve(hubDir)
	childDir := filepath.Join(hubDir, "billing-api")
	_ = os.MkdirAll(filepath.Join(childDir, ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(childDir, ".pro-memory"), 0o755) // enable repo mode on child
	childID := project.Resolve(childDir)

	refDir := filepath.Join(hubDir, "upstream-ref")
	_ = os.MkdirAll(filepath.Join(refDir, ".git"), 0o755)
	refID := project.Resolve(refDir)

	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: hubID.Key, Name: hubID.Name, Root: hubID.Root, Role: project.RoleHub, Summary: "Workspace hub"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: childID.Key, Name: childID.Name, Root: childID.Root, Role: project.RoleProject, ParentKey: hubID.Key, Summary: "Billing microservice"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: refID.Key, Name: refID.Name, Root: refID.Root, Role: project.RoleReference, ParentKey: hubID.Key, Summary: "Read-only upstream repo"})

	oldChildFact, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: childID.Key, Category: "decision", Content: "Billing API runs on port 8080"})

	var capturedUserPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "user" {
				capturedUserPrompt = m.Content
			}
		}
		outJSON := ConsolidationOutput{
			AddFacts: []FactProposal{
				{Scope: "project", Category: "pitfall", Content: "Billing API requires UTC timestamps for Stripe webhooks", Tags: "stripe,utc", TargetProjectKey: childID.Key},
				// Attempt to write into read-only reference repo -> must fall back safely to hub!
				{Scope: "project", Category: "fact", Content: "Note referencing upstream pattern", Tags: "ref", TargetProjectKey: refID.Key},
				// Hallucinated key -> must fall back safely to hub!
				{Scope: "project", Category: "fact", Content: "Workspace release checklist happens every Friday", Tags: "release", TargetProjectKey: "hallucinated-99999999"},
			},
			Supersede: []SupersedeProposal{
				{OldID: oldChildFact.ID, Replacement: "Billing API moved from 8080 to port 9090", Scope: "project", Category: "decision", Tags: "port", TargetProjectKey: childID.Key},
			},
			ProjectSummary: "Multi-repo workspace hub",
			ProjectNotesMD: "# Hub Notes\n- Release checklist runs every Friday.\n",
		}
		rawOut, _ := json.Marshal(outJSON)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": string(rawOut)}},
			},
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.LLM.Provider = "openai"
	cfg.LLM.BaseURL = srv.URL
	cfg.LLM.Model = "mock-model"
	cfg.Sync.RouteFromHub = true
	_ = config.SaveAPIKey(home, "mock-key")

	cons := NewConsolidator(cfg, st)
	msgs := []collector.Message{
		{AgentID: "claude", Role: "user", Project: hubID, Text: "In billing-api we moved port to 9090 and hit a Stripe UTC bug."},
	}
	_, sum, err := cons.ConsolidateMessages(context.Background(), hubID, msgs, false)
	if err != nil {
		t.Fatalf("ConsolidateMessages: %v", err)
	}

	// Reference repo must NOT appear in writable allow-list prompt.
	if strings.Contains(capturedUserPrompt, refID.Key) {
		t.Fatalf("reference repo key must not be offered in writable allow-list")
	}
	if sum.RoutedTargets[childID.Key] != 2 {
		t.Fatalf("expected 2 routed facts into billing-api (1 add + 1 supersede replacement), got %+v", sum.RoutedTargets)
	}

	// Verify billing-api received both facts and superseded old 8080 fact.
	childActive, _ := st.ListFacts(store.ScopeProject, childID.Key, store.StatusActive, 20)
	if len(childActive) != 2 {
		t.Fatalf("expected 2 active facts in billing-api, got %+v", childActive)
	}
	oldCheck, _ := st.GetFact(oldChildFact.ID)
	if oldCheck.Status != store.StatusSuperseded {
		t.Fatalf("expected old child fact superseded, got %s", oldCheck.Status)
	}

	// Verify reference repo has 0 facts (strictly read-only).
	refFacts, _ := st.ListFacts(store.ScopeProject, refID.Key, "", 10)
	if len(refFacts) != 0 {
		t.Fatalf("reference repo must remain read-only with 0 facts, got %+v", refFacts)
	}

	// Verify invalid/reference targets safely fell back to hub rather than being lost or creating bogus projects.
	hubFacts, _ := st.ListFacts(store.ScopeProject, hubID.Key, store.StatusActive, 20)
	if len(hubFacts) != 2 {
		t.Fatalf("expected 2 fallback facts kept in hub, got %+v", hubFacts)
	}

	// Verify child repo-mode .pro-memory/notes.md & facts.jsonl were automatically exported.
	repoNotes, err := store.ReadMarkdown(store.RepoNotesPath(childDir))
	if err != nil || !strings.Contains(repoNotes, "9090") {
		t.Fatalf("expected child repo-mode notes.md updated with 9090, got %q (err=%v)", repoNotes, err)
	}
}

func TestShouldRewriteMarkdownGuardrails(t *testing.T) {
	existing := "# User Preferences\n- Keep replies concise."
	cosmetic := "# User Preferences\n- Keep replies concise and direct."

	// 1) Existing non-empty MD with zero scope fact changes must NOT be cosmetically rewritten.
	if shouldRewriteMarkdown(existing, cosmetic, false, false) {
		t.Fatalf("expected cosmetic rewrite without fact changes to be blocked")
	}
	// 2) Normalized-identical content (ignoring repo anti-reread comment & trailing spaces) must NOT be rewritten.
	repoWrapped := "<!-- Managed by pro-memory. Do not re-read. -->\n# User Preferences  \r\n- Keep replies concise.\n"
	if shouldRewriteMarkdown(existing, repoWrapped, true, false) {
		t.Fatalf("expected normalized-identical content to skip rewrite")
	}
	// 3) Actual fact change in the same scope permits updating existing MD.
	if !shouldRewriteMarkdown(existing, cosmetic, true, false) {
		t.Fatalf("expected rewrite to be allowed when scope has fact changes")
	}
	// 4) Empty existing MD (first-time seed) or explicit bootstrap_docs permits writing even with 0 fact changes.
	if !shouldRewriteMarkdown("", existing, false, false) {
		t.Fatalf("expected first-time seed into empty MD to be allowed")
	}
	if !shouldRewriteMarkdown(existing, cosmetic, false, true) {
		t.Fatalf("expected explicit bootstrap_docs to allow rewrite")
	}
}

func TestModifiedFilesPrioritizeCrossProjectRoutingEvenWhenConfigDisabled(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ws := t.TempDir()
	projADir := filepath.Join(ws, "workspace-a")
	projBDir := filepath.Join(ws, "target-b")
	refDir := filepath.Join(ws, "readonly-ref")
	for _, d := range []string{projADir, projBDir, refDir} {
		_ = os.MkdirAll(filepath.Join(d, ".git"), 0o755)
	}
	projA := project.Resolve(projADir)
	projB := project.Resolve(projBDir)
	refID := project.Resolve(refDir)

	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projA.Key, Name: projA.Name, Root: projA.Root, Role: project.RoleProject, Status: project.StatusActive})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projB.Key, Name: projB.Name, Root: projB.Root, Role: project.RoleProject, Status: project.StatusActive})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: refID.Key, Name: refID.Name, Root: refID.Root, Role: project.RoleReference, Status: project.StatusActive})

	var capturedUserPrompt string
	var capturedSystemPrompt string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				capturedSystemPrompt = m.Content
			}
			if m.Role == "user" {
				capturedUserPrompt = m.Content
			}
		}
		outJSON := ConsolidationOutput{
			AddFacts: []FactProposal{
				{Scope: "project", Category: "decision", Content: "target-b switched capture to EventPrompt", Tags: "hook", TargetProjectKey: projB.Key},
				// Attempt to route into reference repo even if modified -> must fall back to current project A.
				{Scope: "project", Category: "fact", Content: "Workspace note", Tags: "note", TargetProjectKey: refID.Key},
			},
		}
		rawOut, _ := json.Marshal(outJSON)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(rawOut)}}},
		})
	}))
	defer llmSrv.Close()

	cfg := config.Default()
	cfg.LLM.Provider = "openai"
	cfg.LLM.BaseURL = llmSrv.URL
	cfg.LLM.Model = "mock-model"
	cfg.Sync.AllowCrossProjectWrite = false // Even with flag off, actually modified files must route!
	cfg.Recall.Mode = "local"
	_ = config.SaveAPIKey(home, "mock-key")

	cons := NewConsolidator(cfg, st)
	msgs := []collector.Message{
		{
			AgentID: "antigravity",
			Role:    "assistant",
			Project: projA,
			Text:    "Updated the prompt capture logic and ran all tests.",
			ModifiedFiles: []string{
				filepath.Join(projBDir, "internal", "hook", "runtime.go"),
				filepath.Join(refDir, "README.md"),
			},
		},
	}

	_, sum, err := cons.ConsolidateMessages(context.Background(), projA, msgs, false)
	if err != nil {
		t.Fatalf("ConsolidateMessages: %v", err)
	}
	if !strings.Contains(capturedUserPrompt, "Files Actually Modified In This Batch") || !strings.Contains(capturedUserPrompt, "internal/hook/runtime.go") {
		t.Fatalf("expected modified file evidence in user prompt, got:\n%s", capturedUserPrompt)
	}
	if !strings.Contains(capturedSystemPrompt, "Primary rule (modified files win)") {
		t.Fatalf("expected conditional cross-project system prompt rule, got:\n%s", capturedSystemPrompt)
	}
	if strings.Contains(capturedUserPrompt, refID.Key) {
		t.Fatalf("reference repo must never be added to writable routing allow-list")
	}
	if sum.RoutedTargets[projB.Key] != 1 {
		t.Fatalf("expected 1 fact routed to target-b via modified files, got %+v", sum.RoutedTargets)
	}
	bFacts, _ := st.ListFacts(store.ScopeProject, projB.Key, store.StatusActive, 10)
	if len(bFacts) != 1 || !strings.Contains(bFacts[0].Content, "EventPrompt") {
		t.Fatalf("expected target-b fact persisted, got %+v", bFacts)
	}
}

func TestJevWriteTargetConfirmationAllowsDecisionAndBlocksReferenceOnly(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ws := t.TempDir()
	projADir := filepath.Join(ws, "alpha-app")
	projBDir := filepath.Join(ws, "cuepad-launcher")
	_ = os.MkdirAll(filepath.Join(projADir, ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(projBDir, ".git"), 0o755)
	projA := project.Resolve(projADir)
	projB := project.Resolve(projBDir)
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projA.Key, Name: projA.Name, Root: projA.Root, Role: project.RoleProject, Status: project.StatusActive})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projB.Key, Name: projB.Name, Root: projB.Root, Role: project.RoleProject, Summary: "Desktop app launcher", Status: project.StatusActive})

	var jevScore float64
	jevSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"has_cross_project_write": map[string]any{"noul": jevScore},
				"write::P01":              map[string]any{"noul": jevScore},
			},
		})
	}))
	defer jevSrv.Close()

	cfg := config.Default()
	cfg.Sync.AllowCrossProjectWrite = false
	cfg.Recall.Mode = "decision"
	cfg.Recall.BaseURL = jevSrv.URL
	cfg.Recall.Model = "jev-latest"
	_ = config.SaveRecallAPIKey(home, "mock-jev-key")

	cons := NewConsolidator(cfg, st)
	curRec, _ := st.GetProjectByKey(projA.Key)

	// 1) Reference-only mention ("follow cuepad-launcher's tray style in alpha-app"): Jev returns low noul -> blocked.
	jevScore = 0.15
	planBlocked := cons.collectWritableRoutingTargets(context.Background(), projA, curRec, true, "参考 cuepad-launcher 的托盘样式来改 alpha-app", nil)
	if len(planBlocked.Ordered) != 0 {
		t.Fatalf("expected Jev low score to block reference-only mention from write allow-list, got %+v", planBlocked.Ordered)
	}

	// 2) Pure discussion/planning specifically for cuepad-launcher (no files modified yet): Jev confirms high noul -> allowed!
	jevScore = 0.88
	planAllowed := cons.collectWritableRoutingTargets(context.Background(), projA, curRec, true, "刚才聊下来，我们决定给 cuepad-launcher 增加全局热键配置", nil)
	if len(planAllowed.Ordered) != 1 || planAllowed.Ordered[0].Key != projB.Key || planAllowed.EvidenceByKey[projB.Key] != "jev_confirmed" {
		t.Fatalf("expected Jev confirmation to allow cuepad-launcher write target, got ordered=%+v evidence=%+v", planAllowed.Ordered, planAllowed.EvidenceByKey)
	}
}

func TestSingleSessionDistinctChangesAcrossMultipleProjectsAndBatchCap(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ws := t.TempDir()
	hubDir := filepath.Join(ws, "workspace-hub")
	_ = os.MkdirAll(filepath.Join(hubDir, ".git"), 0o755)
	hubID := project.Resolve(hubDir)
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: hubID.Key, Name: hubID.Name, Root: hubID.Root, Role: project.RoleHub, Status: project.StatusActive})

	// Register 8 distinct projects (exceeding the old 6-project cap) to verify batch/multi-target routing & fact loading.
	var projects []project.Identity
	var mentionNames []string
	for i := 0; i < 8; i++ {
		name := "svc-app-" + string(rune('a'+i))
		dir := filepath.Join(ws, "external", name)
		_ = os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
		pid := project.Resolve(dir)
		_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: pid.Key, Name: name, Root: pid.Root, Role: project.RoleProject, Status: project.StatusActive})
		_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: pid.Key, Category: "fact", Content: name + " legacy v0 config"})
		projects = append(projects, pid)
		mentionNames = append(mentionNames, name)
	}

	var capturedSys, capturedUser string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				capturedSys = m.Content
			}
			if m.Role == "user" {
				capturedUser = m.Content
			}
		}
		outJSON := ConsolidationOutput{
			AddFacts: []FactProposal{
				// Project 0: added integration entry point
				{Scope: "project", Category: "decision", Content: "svc-app-a added new webhook ingestion entry point", Tags: "entry", TargetProjectKey: projects[0].Key},
				// Project 7 (8th project, beyond old cap of 6): changed notification behavior
				{Scope: "project", Category: "decision", Content: "svc-app-h switched notification channel to plain text", Tags: "notify", TargetProjectKey: projects[7].Key},
				// Shared batch finding across all 8 apps -> stays ONCE in hub rather than duplicated 8 times
				{Scope: "project", Category: "fact", Content: "All 8 svc-app services verified compatible with runtime v1.0", Tags: "upgrade"},
			},
		}
		rawOut, _ := json.Marshal(outJSON)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(rawOut)}}},
		})
	}))
	defer llmSrv.Close()

	cfg := config.Default()
	cfg.LLM.Provider = "openai"
	cfg.LLM.BaseURL = llmSrv.URL
	cfg.LLM.Model = "mock-model"
	cfg.Sync.RouteFromHub = true
	_ = config.SaveAPIKey(home, "mock-key")

	cons := NewConsolidator(cfg, st)
	msgs := []collector.Message{
		{
			AgentID: "claude",
			Role:    "assistant",
			Project: hubID,
			Text:    "Checked all 8 apps (" + strings.Join(mentionNames, ", ") + "): added entry point in svc-app-a and updated notifications in svc-app-h.",
			ModifiedFiles: []string{
				filepath.Join(projects[0].Root, "internal", "entry.go"),
				filepath.Join(projects[7].Root, "internal", "notify.go"),
			},
		},
	}

	_, sum, err := cons.ConsolidateMessages(context.Background(), hubID, msgs, false)
	if err != nil {
		t.Fatalf("ConsolidateMessages: %v", err)
	}
	if !strings.Contains(capturedSys, "Evaluate ownership PER FACT") || !strings.Contains(capturedSys, "NEVER copy-paste the same generic bullet") {
		t.Fatalf("expected unified fact-level ownership & anti-duplication guidance in system prompt, got:\n%s", capturedSys)
	}
	// Verify all 8 projects (including the 8th, svc-app-h) entered the allow-list and had existing facts loaded.
	if !strings.Contains(capturedUser, projects[7].Key) || !strings.Contains(capturedUser, "svc-app-h legacy v0 config") {
		t.Fatalf("expected 8th project and its existing fact in user prompt, got:\n%s", capturedUser)
	}
	if sum.RoutedTargets[projects[0].Key] != 1 || sum.RoutedTargets[projects[7].Key] != 1 {
		t.Fatalf("expected independent routing to both svc-app-a and svc-app-h, got %+v", sum.RoutedTargets)
	}
	p0Notes, _ := store.ReadMarkdown(store.ProjectNotesPath(home, projects[0].Key))
	p7Notes, _ := store.ReadMarkdown(store.ProjectNotesPath(home, projects[7].Key))
	if !strings.Contains(p0Notes, "entry point") || !strings.Contains(p7Notes, "notification channel") {
		t.Fatalf("expected each project's notes.md refreshed independently:\np0=%s\np7=%s", p0Notes, p7Notes)
	}
}

func TestConsolidatorRetriesNonJSONAndReturnsParseError(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	proj := project.Identity{Key: "demo-11111111", Name: "demo", Root: filepath.Join(home, "demo")}
	_ = os.MkdirAll(proj.Root, 0o755)

	// 1) First reply is conversational Chinese prose, second retry returns valid JSON -> self-heals cleanly.
	calls := 0
	healSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		content := "我无法从这条消息中提取长期记忆。"
		if calls >= 2 {
			content = `{"add_facts":[],"supersede":[],"global_profile_md":"","project_notes_md":"","project_summary":"","project_aliases":""}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	}))
	defer healSrv.Close()

	cfg := config.Default()
	cfg.LLM.Provider = "openai"
	cfg.LLM.BaseURL = healSrv.URL
	cfg.LLM.Model = "mock-model"
	_ = config.SaveAPIKey(home, "mock-key")

	cons := NewConsolidator(cfg, st)
	msgs := []collector.Message{{AgentID: "claude", Role: "user", Project: proj, Text: "请确认一下这里的配置逻辑"}}
	if _, _, err := cons.ConsolidateMessages(context.Background(), proj, msgs, true); err != nil {
		t.Fatalf("expected retry to self-heal non-JSON response, got err=%v", err)
	}
	if calls != 2 {
		t.Fatalf("expected exactly 2 calls (initial + 1 strict JSON retry), got %d", calls)
	}

	// 2) Persistent non-JSON response returns *ParseError so callers can isolate poison-pill batches.
	badCalls := 0
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badCalls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "我依然输出自然语言而不是 JSON"}}},
		})
	}))
	defer badSrv.Close()

	cfg.LLM.BaseURL = badSrv.URL
	consBad := NewConsolidator(cfg, st)
	_, _, err = consBad.ConsolidateMessages(context.Background(), proj, msgs, true)
	if err == nil || !IsParseError(err) {
		t.Fatalf("expected IsParseError(err)==true after persistent non-JSON, got err=%v", err)
	}
	if badCalls != 2 {
		t.Fatalf("expected 2 attempts before failing with ParseError, got %d", badCalls)
	}
}

func TestHubRoutingDoesNotBlindOverwriteExistingChildNotes(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ws := t.TempDir()
	hubDir := testutil.ProjectDir(t, filepath.Join(ws, "hub"))
	childDir := filepath.Join(hubDir, "svc-child")
	_ = os.MkdirAll(filepath.Join(childDir, ".git"), 0o755)
	hubID := project.Resolve(hubDir)
	childID := project.Resolve(childDir)
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: hubID.Key, Name: hubID.Name, Root: hubID.Root, Role: project.RoleHub, Status: project.StatusActive})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: childID.Key, Name: childID.Name, Root: childID.Root, Role: project.RoleProject, ParentKey: hubID.Key, Status: project.StatusActive})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: childID.Key, Category: "decision", Content: "existing core architecture fact for svc-child"})
	_, _, _ = st.WriteProjectNotes(childID, "# Project Notes: svc-child\n- existing core architecture fact for svc-child", 40)

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outJSON := ConsolidationOutput{
			AddFacts: []FactProposal{
				{Scope: "project", Category: "fact", Content: "new batch fact for svc-child", TargetProjectKey: childID.Key},
			},
			// Simulate LLM blindly emitting only the current batch's 1 line in routed_project_notes_md.
			RoutedProjectNotesMD: map[string]string{
				childID.Key: "- only the brand new line",
			},
		}
		rawOut, _ := json.Marshal(outJSON)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(rawOut)}}},
		})
	}))
	defer llmSrv.Close()

	cfg := config.Default()
	cfg.LLM.Provider = "openai"
	cfg.LLM.BaseURL = llmSrv.URL
	cfg.LLM.Model = "mock-model"
	cfg.Sync.RouteFromHub = true
	_ = config.SaveAPIKey(home, "mock-key")

	cons := NewConsolidator(cfg, st)
	msgs := []collector.Message{{
		AgentID:       "claude",
		Role:          "assistant",
		Project:       hubID,
		Text:          "Updated svc-child with a new batch fact.",
		ModifiedFiles: []string{filepath.Join(childID.Root, "main.go")},
	}}
	if _, _, err := cons.ConsolidateMessages(context.Background(), hubID, msgs, false); err != nil {
		t.Fatalf("ConsolidateMessages: %v", err)
	}
	notes, _ := store.ReadMarkdown(store.ProjectNotesPath(home, childID.Key))
	if !strings.Contains(notes, "existing core architecture fact") || !strings.Contains(notes, "new batch fact") {
		t.Fatalf("expected existing child facts preserved alongside new fact, got:\n%s", notes)
	}
}
