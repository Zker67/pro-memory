package llm

import (
	"strings"
	"testing"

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
}
