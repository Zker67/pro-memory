package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestConsolidatorAttributionTombstonesAndPlannedTTL(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	proj := project.Identity{Key: "demo-22222222", Name: "demo", Root: filepath.Join(home, "demo")}
	_ = os.MkdirAll(proj.Root, 0o755)
	_ = st.UpsertProject(proj)

	used, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: proj.Key, Content: "Run migrations with goose up"})
	ignored, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: proj.Key, Content: "Frontend uses pnpm workspaces"})
	gone, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: proj.Key, Content: "Use Redis for session cache"})
	_, _ = st.ForgetFact(gone.ID)
	stale, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: proj.Key, Category: "planned", Content: "Split billing into its own service", ExpiresAt: time.Now().Unix() - 3600})
	_ = st.RecordInjectedFactIDs("sess-abc", []string{used.ID, ignored.ID})

	var capturedUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		for _, m := range req.Messages {
			if m.Role == "user" {
				capturedUser = m.Content
			}
		}
		out := map[string]any{
			"add_facts": []map[string]any{
				{"scope": "project", "category": "fact", "content": "use redis   for SESSION cache", "tags": ""},
				{"scope": "project", "category": "planned", "content": "Add OpenTelemetry tracing next sprint", "tags": "obs"},
			},
			"supersede":         []any{},
			"global_profile_md": "",
			"project_notes_md":  "",
			"used_fact_ids":     []string{used.ID, "mem_not_injected"},
		}
		raw, _ := json.Marshal(out)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "<think>reasoning {draft}</think>\n" + string(raw)}}},
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.LLM.BaseURL = srv.URL
	cfg.LLM.Model = "mock-model"
	_ = config.SaveAPIKey(home, "mock-key")

	cons := NewConsolidator(cfg, st)
	msgs := []collector.Message{{
		AgentID: "claude", SessionKey: "claude:sess-abc", Role: "user", Project: proj,
		Text: "按 goose up 跑完迁移了，下个迭代加 OpenTelemetry tracing",
	}}
	_, sum, err := cons.ConsolidateMessages(context.Background(), proj, msgs, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}

	for _, want := range []string{"Recently Recalled Facts", used.ID, ignored.ID, "Recently Deleted Facts", "Use Redis for session cache", "[EXPIRED] " + stale.Content, `"used_fact_ids":[]`} {
		if !strings.Contains(capturedUser, want) {
			t.Fatalf("expected consolidation prompt to contain %q", want)
		}
	}
	if sum.BlockedTombstones != 1 || sum.AddedFacts != 1 {
		t.Fatalf("expected 1 tombstone block and 1 added fact, got %+v", sum)
	}
	if sum.RecallAttributed != 2 || sum.RecallUsed != 1 {
		t.Fatalf("expected attribution 2 injected / 1 used, got %+v", sum)
	}

	gu, _ := st.GetFact(used.ID)
	gi, _ := st.GetFact(ignored.ID)
	if gu.UsedCount != 1 || gu.RecalledCount != 1 || gi.UsedCount != 0 || gi.RecalledCount != 1 {
		t.Fatalf("unexpected attribution counters used=%d/%d ignored=%d/%d", gu.UsedCount, gu.RecalledCount, gi.UsedCount, gi.RecalledCount)
	}
	active, _ := st.ListFacts(store.ScopeProject, proj.Key, store.StatusActive, 50)
	var plannedNew *store.Fact
	for i := range active {
		if strings.EqualFold(strings.TrimSpace(active[i].Content), "use redis for session cache") || strings.Contains(strings.ToLower(active[i].Content), "redis") {
			t.Fatalf("tombstoned fact was resurrected: %+v", active[i])
		}
		if strings.Contains(active[i].Content, "OpenTelemetry") {
			plannedNew = &active[i]
		}
	}
	if plannedNew == nil || plannedNew.ExpiresAt < time.Now().Unix()+29*86400 {
		t.Fatalf("expected new planned fact with ~30d TTL, got %+v", plannedNew)
	}
}
