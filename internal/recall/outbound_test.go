package recall

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestJevOutboundPromptStripsSecretsAndSkipsSecretOnlyPrompts(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projKey := "demo-87654321"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projKey, Name: "demo", Root: home, Role: project.RoleProject})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: projKey, Category: "decision", Content: "DeepSeek 调用统一走 openai SDK", Tags: "deepseek"})

	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev","answers":{"needs_memory":{"type":"noul","noul":0.1}}}`))
	}))
	defer srv.Close()

	cfg := config.Default()
	_ = cfg.SetKey("recall.mode", "decision")
	_ = cfg.SetKey("recall.base_url", srv.URL)
	_ = cfg.SetKey("recall.api_key_env", "NON_EXISTENT_JEV_TEST_KEY")
	if err := config.SaveRecallAPIKey(home, "jev-test-secret"); err != nil {
		t.Fatalf("save recall key: %v", err)
	}
	eng := NewEngine(home, cfg, st)

	secret := "sk-livesecretabcdefghijklmnop"
	if _, err := eng.Recall(context.Background(), projKey, "deepseek 用 "+secret+" 调用报 401 怎么办", 3, nil, "", ""); err != nil {
		t.Fatalf("recall: %v", err)
	}
	mu.Lock()
	if len(bodies) == 0 {
		mu.Unlock()
		t.Fatalf("expected at least one Jev request")
	}
	for _, b := range bodies {
		if strings.Contains(b, secret) || strings.Contains(b, "REDACTED") {
			mu.Unlock()
			t.Fatalf("outbound Jev body leaked secret or placeholder: %s", b)
		}
	}
	if !strings.Contains(strings.Join(bodies, "\n"), "deepseek") {
		mu.Unlock()
		t.Fatalf("expected the non-secret part of the prompt to be sent")
	}
	before := len(bodies)
	mu.Unlock()

	// A prompt made only of a secret never reaches the external decision model.
	res, err := eng.Recall(context.Background(), projKey, "  "+secret+"  ", 3, nil, "", "")
	if err != nil {
		t.Fatalf("secret-only recall must fall back locally, got %v", err)
	}
	mu.Lock()
	after := len(bodies)
	mu.Unlock()
	if after != before {
		t.Fatalf("secret-only prompt must not trigger Jev requests (before=%d after=%d)", before, after)
	}
	if res.ModeUsed == "decision" {
		t.Fatalf("expected local fallback for secret-only prompt, got mode=%q", res.ModeUsed)
	}
}
