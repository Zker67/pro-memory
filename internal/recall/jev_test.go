package recall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestJevDecisionRecallDirectNoulRankingAndOptOut(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projKey := "demo-12345678"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{
		Key:     projKey,
		Name:    "demo-app",
		Root:    home,
		Role:    project.RoleProject,
		Summary: "Local-first Go CLI demo",
	})
	fSQLite, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: projKey, Category: "decision", Content: "后端持久化统一采用 SQLite WAL 模式", Tags: "sqlite,storage"})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "preference", Content: "回复保持简洁，先给结论再给依据", Tags: "style"})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: projKey, Category: "decision", Content: "测试服务端口固定 8080", Tags: "port"})

	var capturedEndpoint string
	var capturedAuth string
	var sawStructuredState bool
	var sawWorkspaceContext bool
	var sawTagsAndAge bool
	var sawHowMany bool
	modeFlag := "match"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedEndpoint = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		questions, _ := body["questions"].(map[string]any)
		if _, has := questions["how_many"]; has {
			sawHowMany = true
		}

		if stateMap, ok := body["state"].(map[string]any); ok {
			sawStructuredState = true
			if ws, ok := stateMap["workspace"].(map[string]any); ok && ws["project"] == "demo-app" && ws["summary"] == "Local-first Go CLI demo" {
				sawWorkspaceContext = true
			}
			if cands, ok := stateMap["candidates"].(map[string]any); ok {
				for _, raw := range cands {
					if cm, ok := raw.(map[string]any); ok {
						if cm["tags"] == "sqlite,storage" && cm["age"] != "" {
							sawTagsAndAge = true
						}
					}
				}
			}
		}

		if modeFlag == "optout" {
			_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"needs_memory":{"type":"noul","noul":0.08}}}`))
			return
		}
		if modeFlag == "fail" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`overloaded`))
			return
		}

		// Score per-candidate fit::Mxx Noul based on content inside structured JSON state.
		answers := map[string]any{
			"needs_memory": map[string]any{"type": "noul", "noul": 0.94},
		}
		if stateMap, ok := body["state"].(map[string]any); ok {
			if cands, ok := stateMap["candidates"].(map[string]any); ok {
				for shortID, raw := range cands {
					cm, _ := raw.(map[string]any)
					content, _ := cm["content"].(string)
					score := 0.05
					if strings.Contains(content, "SQLite WAL") {
						score = 0.91
					}
					answers["fit::"+shortID] = map[string]any{"type": "noul", "noul": score}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "jev-1.14.0",
			"answers": answers,
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	_ = cfg.SetKey("recall.mode", "decision")
	_ = cfg.SetKey("recall.base_url", srv.URL)
	_ = cfg.SetKey("recall.model", "jev-latest")
	_ = cfg.SetKey("recall.api_key_env", "NON_EXISTENT_JEV_TEST_KEY")
	if err := config.SaveRecallAPIKey(home, "jev-test-secret"); err != nil {
		t.Fatalf("save recall key: %v", err)
	}

	eng := NewEngine(home, cfg, st)

	// 1) Synonym query ("本地存东西用什么方案" vs "SQLite") -> direct_noul picks fSQLite with calibrated Noul score.
	res, err := eng.Recall(context.Background(), projKey, "咱们本地存东西用什么方案", 3, nil, "", "")
	if err != nil {
		t.Fatalf("jev recall err: %v", err)
	}
	if capturedEndpoint != "/v1/systemone" || capturedAuth != "Bearer jev-test-secret" {
		t.Fatalf("unexpected request endpoint=%q auth=%q", capturedEndpoint, capturedAuth)
	}
	if !sawStructuredState || !sawWorkspaceContext || !sawTagsAndAge || sawHowMany {
		t.Fatalf("protocol checks failed: structured=%v workspace=%v tagsAge=%v howMany=%v",
			sawStructuredState, sawWorkspaceContext, sawTagsAndAge, sawHowMany)
	}
	if res.ModeUsed != "decision" || len(res.Facts) != 1 || res.Facts[0].ID != fSQLite.ID {
		t.Fatalf("expected 1 fact (%s) from decision mode, got mode=%q facts=%+v", fSQLite.ID, res.ModeUsed, res.Facts)
	}
	if res.Trace == nil || res.Trace.Strategy != "direct_noul" || res.Trace.Passes != 1 || len(res.Trace.Candidates) != 3 {
		t.Fatalf("expected direct_noul trace with 1 pass and 3 candidates, got %+v", res.Trace)
	}

	// 2) Small talk / explicit opt-out -> Jev returns low noul -> 0 facts injected.
	modeFlag = "optout"
	res2, err := eng.Recall(context.Background(), projKey, "不用看记忆，直接写个冒泡排序", 3, nil, "", "")
	if err != nil {
		t.Fatalf("optout err: %v", err)
	}
	if res2.ModeUsed != "decision" || len(res2.Facts) != 0 {
		t.Fatalf("expected 0 facts when noul < min_noul, got %+v", res2)
	}

	// 3) Jev outage -> automatically falls back to local programmatic search cleanly.
	modeFlag = "fail"
	res3, err := eng.Recall(context.Background(), projKey, "8080 端口是什么", 3, nil, "", "")
	if err != nil {
		t.Fatalf("expected graceful fallback on Jev failure, got err: %v", err)
	}
	if res3.ModeUsed != "local (fallback)" || len(res3.Facts) == 0 || !strings.Contains(res3.Facts[0].Content, "8080") {
		t.Fatalf("expected local fallback to recall 8080 fact, got %+v", res3)
	}
}

func TestResolveSystemOneEndpoint(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "https://api.typesafe.ai/v1/systemone"},
		{"https://api.typesafe.ai", "https://api.typesafe.ai/v1/systemone"},
		{"https://api.typesafe.ai/", "https://api.typesafe.ai/v1/systemone"},
		{"https://gateway.example.com/v1", "https://gateway.example.com/v1/systemone"},
		{"https://gateway.example.com/v1/", "https://gateway.example.com/v1/systemone"},
		{"https://proxy.example.com/typesafe", "https://proxy.example.com/typesafe/v1/systemone"},
		{"https://gateway.example.com/v1/systemone", "https://gateway.example.com/v1/systemone"},
	}
	for _, tc := range cases {
		if got := resolveSystemOneEndpoint(tc.in); got != tc.want {
			t.Fatalf("resolveSystemOneEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
