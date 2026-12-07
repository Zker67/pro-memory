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
	"github.com/Zker67/pro-memory/internal/store"
)

func TestJevDecisionRecallRankingCutAndOptOut(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projKey := "demo-12345678"
	fSQLite, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: projKey, Category: "decision", Content: "后端持久化统一采用 SQLite WAL 模式"})
	fStyle, _ := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "preference", Content: "回复保持简洁，先给结论再给依据"})
	fPort, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: projKey, Category: "decision", Content: "测试服务端口固定 8080"})

	var capturedEndpoint string
	var capturedAuth string
	modeFlag := "match"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedEndpoint = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if modeFlag == "optout" {
			_, _ = w.Write([]byte(`{"model":"jev-1.13.0","answers":{"needs_memory":{"type":"noul","noul":0.08}}}`))
			return
		}
		if modeFlag == "fail" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`overloaded`))
			return
		}
		resp := map[string]any{
			"model": "jev-1.13.0",
			"answers": map[string]any{
				"needs_memory": map[string]any{"type": "noul", "noul": 0.94},
				"rank": map[string]any{
					"type":   "choice",
					"choice": fSQLite.ID,
					"probabilities": map[string]float64{
						fSQLite.ID: 0.88,
						fPort.ID:   0.09,
						fStyle.ID:  0.03,
					},
				},
				"how_many": map[string]any{"type": "score", "score": 1.1},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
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

	// 1) Synonym query with zero lexical overlap ("本地存东西用什么方案" vs "SQLite") -> Jev picks fSQLite and cuts to top 1!
	res, err := eng.Recall(context.Background(), projKey, "咱们本地存东西用什么方案", 3, nil, "", "")
	if err != nil {
		t.Fatalf("jev recall err: %v", err)
	}
	if capturedEndpoint != "/v1/systemone" || capturedAuth != "Bearer jev-test-secret" {
		t.Fatalf("unexpected request endpoint=%q auth=%q", capturedEndpoint, capturedAuth)
	}
	if res.ModeUsed != "decision" || len(res.Facts) != 1 || res.Facts[0].ID != fSQLite.ID {
		t.Fatalf("expected 1 fact (%s) from decision mode, got mode=%q facts=%+v", fSQLite.ID, res.ModeUsed, res.Facts)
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
