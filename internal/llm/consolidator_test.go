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

func TestHubConsolidationRoutingAllowListAndReferenceProtection(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	hubDir := t.TempDir()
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

