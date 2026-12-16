package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestConsolidatorNeverRoutesWritesAcrossRealms(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	personal := filepath.Join(home, "Zker67")
	company := filepath.Join(home, "IndieArk")
	cur := store.ProjectRecord{Key: "zk-app", Name: "zk-app", Root: filepath.Join(personal, "zk-app"), Role: project.RoleProject}
	sibling := store.ProjectRecord{Key: "zk-lib", Name: "zk-lib", Root: filepath.Join(personal, "zk-lib"), Role: project.RoleProject}
	work := store.ProjectRecord{Key: "ia-svc", Name: "ia-svc", Root: filepath.Join(company, "ia-svc"), Role: project.RoleProject}
	for _, r := range []store.ProjectRecord{cur, sibling, work} {
		_ = os.MkdirAll(r.Root, 0o755)
	}
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: "zk-hub", Name: "Zker67", Root: personal, Role: project.RoleHub, Realm: "personal"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: "ia-hub", Name: "IndieArk", Root: company, Role: project.RoleHub, Realm: "indieark"})
	for _, r := range []store.ProjectRecord{cur, sibling, work} {
		if _, err := st.UpsertProjectRecord(r); err != nil {
			t.Fatalf("upsert %s: %v", r.Key, err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{
			"add_facts": []map[string]any{
				{"scope": "project", "category": "decision", "content": "ia-svc gateway timeout raised to 30s", "target_project_key": "ia-svc"},
				{"scope": "project", "category": "decision", "content": "zk-lib exports a stable v2 API", "target_project_key": "zk-lib"},
			},
			"supersede": []any{}, "global_profile_md": "", "project_notes_md": "",
		}
		raw, _ := json.Marshal(out)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": string(raw)}}}})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.LLM.BaseURL = srv.URL
	cfg.LLM.Model = "mock-model"
	_ = config.SaveAPIKey(home, "mock-key")
	cons := NewConsolidator(cfg, st)

	proj := cur.Identity()
	msgs := []collector.Message{{
		AgentID: "claude", Role: "assistant", Project: proj,
		Text:          "改了 ia-svc 的网关超时，也更新了 zk-lib 的 v2 API",
		ModifiedFiles: []string{filepath.Join(work.Root, "gateway.go"), filepath.Join(sibling.Root, "api.go")},
	}}
	_, sum, err := cons.ConsolidateMessages(context.Background(), proj, msgs, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if sum.RoutedTargets["ia-svc"] != 0 || sum.RoutedTargets["zk-lib"] != 1 {
		t.Fatalf("expected only same-realm routing, got %+v", sum.RoutedTargets)
	}
	if facts, _ := st.ListFacts(store.ScopeProject, "ia-svc", store.StatusActive, 10); len(facts) != 0 {
		t.Fatalf("cross-realm write leaked into ia-svc: %+v", facts)
	}
	if facts, _ := st.ListFacts(store.ScopeProject, "zk-lib", store.StatusActive, 10); len(facts) != 1 {
		t.Fatalf("expected same-realm routed write into zk-lib, got %d", len(facts))
	}
}
