package recall

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// TestGoldenEvalTwoStageLargePoolAndZeroDuplication verifies Strategy B (pool > 24):
//   - Pass 1 Choice sends `null` criteria (zero duplicated candidate text)
//   - Pass 2 verifies only the Top-K shortlist with independent Noul questions
//   - Multiple genuinely relevant cards are all recalled while low-fit cards are dropped
//   - Tight ctx deadline gracefully degrades to Pass 1 probability cutoff without failing open to empty
func TestGoldenEvalTwoStageLargePoolAndZeroDuplication(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projKey := "eval-large-0001"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{
		Key:     projKey,
		Name:    "billing-service",
		Root:    home,
		Role:    project.RoleProject,
		Summary: "Subscription billing microservice in Go",
	})

	// Seed 32 active facts (> directNoulPoolCap=24) with 2 genuinely relevant facts.
	for i := 1; i <= 30; i++ {
		_, _ = st.AddFact(store.Fact{
			Scope:      store.ScopeProject,
			ProjectKey: projKey,
			Category:   "fact",
			Content:    fmt.Sprintf("Background service note #%02d about metrics dashboard layout", i),
			Tags:       "metrics,ui",
		})
	}
	fStripe, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: projKey,
		Category:   "pitfall",
		Content:    "Stripe webhook handler must verify raw body bytes before JSON unmarshaling",
		Tags:       "stripe,webhook,security",
	})
	fIdem, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: projKey,
		Category:   "decision",
		Content:    "Invoice retries use idempotency key derived from order_id + billing_cycle",
		Tags:       "stripe,invoice,idempotency",
	})

	var passCount int32
	var pass1NullCriteriaOK bool
	var pass2ShortlistSize int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&passCount, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		questions, _ := body["questions"].(map[string]any)
		stateMap, _ := body["state"].(map[string]any)
		cands, _ := stateMap["candidates"].(map[string]any)
		w.Header().Set("Content-Type", "application/json")

		// Pass 1: has `rank` (Choice) and `needs_memory`
		if rankQ, isPass1 := questions["rank"].(map[string]any); isPass1 {
			if crit, ok := rankQ["criteria"].(map[string]any); ok && len(crit) == len(cands) {
				allNull := true
				for _, v := range crit {
					if v != nil {
						allNull = false
						break
					}
				}
				pass1NullCriteriaOK = allNull
			}
			probs := make(map[string]float64, len(cands))
			for shortID, raw := range cands {
				cm, _ := raw.(map[string]any)
				content, _ := cm["content"].(string)
				switch {
				case strings.Contains(content, "Stripe webhook"):
					probs[shortID] = 0.52
				case strings.Contains(content, "idempotency key"):
					probs[shortID] = 0.36
				default:
					probs[shortID] = 0.004
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "jev-1.14.0",
				"answers": map[string]any{
					"needs_memory": map[string]any{"type": "noul", "noul": 0.93},
					"rank": map[string]any{
						"type":          "choice",
						"probabilities": probs,
					},
				},
			})
			return
		}

		// Pass 2: parallel fit::Mxx Noul over shortlist only
		pass2ShortlistSize = len(cands)
		answers := make(map[string]any, len(cands))
		for shortID, raw := range cands {
			cm, _ := raw.(map[string]any)
			content, _ := cm["content"].(string)
			score := 0.08
			if strings.Contains(content, "Stripe webhook") {
				score = 0.95
			} else if strings.Contains(content, "idempotency key") {
				score = 0.84
			}
			answers["fit::"+shortID] = map[string]any{"type": "noul", "noul": score}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "jev-1.14.0",
			"answers": answers,
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Recall.Mode = "decision"
	cfg.Recall.BaseURL = srv.URL
	cfg.Recall.MaxCandidates = 80
	_ = config.SaveRecallAPIKey(home, "eval-key")

	eng := NewEngine(home, cfg, st)
	res, err := eng.Recall(context.Background(), projKey, "排查支付回调验签和重复扣款问题", 3, nil, "", "")
	if err != nil {
		t.Fatalf("two-stage recall err: %v", err)
	}
	if !pass1NullCriteriaOK {
		t.Fatalf("expected Pass 1 Choice criteria to use null values to avoid duplicating candidate text")
	}
	if atomic.LoadInt32(&passCount) != 2 {
		t.Fatalf("expected 2 passes for pool=32, got %d", passCount)
	}
	if pass2ShortlistSize > twoStageShortlistMax || pass2ShortlistSize < 2 {
		t.Fatalf("unexpected Pass 2 shortlist size: %d", pass2ShortlistSize)
	}
	if len(res.Facts) != 2 || res.Facts[0].ID != fStripe.ID || res.Facts[1].ID != fIdem.ID {
		t.Fatalf("expected exactly 2 relevant facts [%s, %s], got %+v", fStripe.ID, fIdem.ID, res.Facts)
	}
	if res.Trace == nil || res.Trace.Strategy != "two_stage_noul" || res.Trace.Passes != 2 {
		t.Fatalf("expected two_stage_noul trace, got %+v", res.Trace)
	}

	// Tight ctx budget (< pass2MinRemainingBudget) should skip Pass 2 and degrade cleanly to choice_fallback.
	atomic.StoreInt32(&passCount, 0)
	tightCtx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	resTight, err := eng.Recall(tightCtx, projKey, "排查支付回调验签和重复扣款问题", 3, nil, "", "")
	if err != nil {
		t.Fatalf("tight budget recall err: %v", err)
	}
	if atomic.LoadInt32(&passCount) != 1 || resTight.Trace == nil || resTight.Trace.Strategy != "choice_fallback" {
		t.Fatalf("expected 1 pass choice_fallback under tight budget, got passes=%d trace=%+v", passCount, resTight.Trace)
	}
	if len(resTight.Facts) != 2 {
		t.Fatalf("expected choice_fallback relative cutoff to keep top 2 (0.52 & 0.36) and drop 0.004 noise, got %d", len(resTight.Facts))
	}
}

// TestGoldenEvalHybridPoolRescuesOldFactsAndCrossProjectQuota verifies:
//   - An older fact beyond the recency cap is rescued into Jev's pool by Layer 1 lexical pre-recall
//   - Routed external project facts are guaranteed slots even when global/current facts are much newer
func TestGoldenEvalHybridPoolRescuesOldFactsAndCrossProjectQuota(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projA := "proj-alpha-1111"
	projB := "proj-cuepad-2222"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projA, Name: "alpha-app", Root: filepath.Join(home, "alpha"), Role: project.RoleProject})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projB, Name: "cuepad", Root: filepath.Join(home, "cuepad"), Role: project.RoleProject, Aliases: "桌面快捷面板"})

	// Insert 1 very old critical fact in projA and 1 old fact in projB.
	oldFact, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: projA,
		Category:   "pitfall",
		Content:    "Legacy OAuth2 PKCE verifier must stay 64 chars to pass IdP validation",
		Tags:       "oauth2,pkce,auth",
	})
	extFact, _ := st.AddFact(store.Fact{
		Scope:      store.ScopeProject,
		ProjectKey: projB,
		Category:   "decision",
		Content:    "CuePad frameless window disables DWM shadow on Windows 11",
		Tags:       "window,dwm,windows",
	})

	// Sleep 1s so newer noise facts have strictly larger RFC3339 timestamps (or just add 35 newer facts after).
	// Even with equal timestamps, SQLite rowid / ordering plus 35 newer facts push oldFact past cap=20.
	for i := 1; i <= 35; i++ {
		_, _ = st.AddFact(store.Fact{
			Scope:      store.ScopeGlobal,
			Category:   "fact",
			Content:    fmt.Sprintf("Recent unrelated global log entry number %02d for padding", i),
			Tags:       "misc",
		})
	}

	cfg := config.Default()
	cfg.Recall.MaxCandidates = 20
	eng := NewEngine(home, cfg, st)

	// 1) Old fact in projA rescued via Layer 1 lexical pre-recall despite cap=20 < 36 total facts.
	pool1, lexHits, err := eng.buildCandidatePool(context.Background(), projA, nil, "OAuth2 PKCE 校验失败怎么修", 20, nil, "")
	if err != nil {
		t.Fatalf("buildCandidatePool 1: %v", err)
	}
	if lexHits == 0 {
		t.Fatalf("expected lexical pre-recall to rescue old OAuth2 PKCE fact")
	}
	foundOld := false
	for _, f := range pool1 {
		if f.ID == oldFact.ID {
			foundOld = true
			break
		}
	}
	if !foundOld {
		t.Fatalf("expected old OAuth2 PKCE fact (%s) to be present in cap=20 hybrid pool", oldFact.ID)
	}

	// 2) Routed external project fact guaranteed a slot even for a zero-lexical-overlap semantic query.
	pool2, _, err := eng.buildCandidatePool(context.Background(), projA, []string{projB}, "看看那个窗口渲染方案", 20, nil, "")
	if err != nil {
		t.Fatalf("buildCandidatePool 2: %v", err)
	}
	foundExt := false
	for _, f := range pool2 {
		if f.ID == extFact.ID {
			foundExt = true
			break
		}
	}
	if !foundExt {
		t.Fatalf("expected routed external project fact (%s) to receive guaranteed slot in hybrid pool", extFact.ID)
	}
}

// TestGoldenEvalAmbiguousShortTermDoesNotFalseShortCircuit verifies that a repo named with a common
// short/ambiguous word (e.g. "notion" or "api") does NOT blindly short-circuit in decision mode;
// instead it is sent to Jev with `local_match_hint=true` so Jev can reject unrelated mentions
// while high-confidence distinctive names (e.g. "pro-memory") still take the 0ms local fast path.
func TestGoldenEvalAmbiguousShortTermDoesNotFalseShortCircuit(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	curKey := "cur-app-0001"
	notionKey := "notion-ops-0002"
	pmKey := "pro-memory-0003"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: curKey, Name: "cur-app", Root: filepath.Join(home, "cur-app"), Role: project.RoleProject})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: notionKey, Name: "notion", Root: filepath.Join(home, "notion"), Role: project.RoleProject, Summary: "Private Notion ops sync repo"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: pmKey, Name: "pro-memory", Root: filepath.Join(home, "pro-memory"), Role: project.RoleProject, Summary: "Local-first long-term memory CLI"})

	var jevCalls int32
	var sawHintTrue bool
	allowNotion := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&jevCalls, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		stateMap, _ := body["state"].(map[string]any)
		w.Header().Set("Content-Type", "application/json")

		answers := map[string]any{
			"needs_project": map[string]any{"type": "noul", "noul": 0.12},
		}
		if allowNotion {
			answers["needs_project"] = map[string]any{"type": "noul", "noul": 0.89}
		}
		if projs, ok := stateMap["projects"].(map[string]any); ok {
			for shortID, raw := range projs {
				pm, _ := raw.(map[string]any)
				if hint, _ := pm["local_match_hint"].(bool); hint {
					sawHintTrue = true
				}
				score := 0.08
				if allowNotion && pm["name"] == "notion" {
					score = 0.87
				}
				answers["fit::"+shortID] = map[string]any{"type": "noul", "noul": score}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "jev-1.14.0",
			"answers": answers,
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Recall.Mode = "decision"
	cfg.Recall.BaseURL = srv.URL
	cfg.Recall.CrossProject = true
	cfg.Recall.ProjectJevRoute = false
	_ = config.SaveRecallAPIKey(home, "eval-key")

	eng := NewEngine(home, cfg, st)

	// 1) Ambiguous word "notion" in an unrelated prompt -> sent to Jev with local_match_hint=true and rejected (0 targets).
	route1 := eng.RouteProjects(context.Background(), curKey, "帮我写一个把 Markdown 导入 Notion 官方 API 的脚本", "")
	if !sawHintTrue || atomic.LoadInt32(&jevCalls) != 1 {
		t.Fatalf("expected ambiguous 'notion' hit to trigger Jev confirmation with local_match_hint=true, calls=%d hint=%v", jevCalls, sawHintTrue)
	}
	if len(route1.Targets) != 0 {
		t.Fatalf("expected Jev to reject false-positive ambiguous 'notion' route, got %+v", route1)
	}

	// 2) When Jev confirms the weak hit actually targets the repo, it routes cleanly.
	allowNotion = true
	route2 := eng.RouteProjects(context.Background(), curKey, "检查一下我们 notion 运维私库里的同步脚本", "")
	if route2.Source != "jev" || len(route2.Targets) != 1 || route2.Targets[0].Key != notionKey {
		t.Fatalf("expected Jev-confirmed route to notion repo, got %+v", route2)
	}

	// 3) High-confidence distinctive name "pro-memory" takes 0ms local fast path (0 extra Jev calls).
	callsBefore := atomic.LoadInt32(&jevCalls)
	route3 := eng.RouteProjects(context.Background(), curKey, "参考一下 pro-memory 的 SQLite WAL 写法", "")
	if route3.Source != "local" || len(route3.Targets) != 1 || route3.Targets[0].Key != pmKey {
		t.Fatalf("expected high-confidence local route for pro-memory, got %+v", route3)
	}
	if atomic.LoadInt32(&jevCalls) != callsBefore {
		t.Fatalf("expected 0 Jev calls for high-confidence distinctive name, got +%d", atomic.LoadInt32(&jevCalls)-callsBefore)
	}
}

// TestGoldenEvalStaticContextFuzzyDedup verifies that paraphrased facts already covered in
// static notes.md / profile.md are filtered out so dynamic recall slots are not wasted.
func TestGoldenEvalStaticContextFuzzyDedup(t *testing.T) {
	staticMD := strings.Join([]string{
		"<!-- pro-memory: loaded at session start -->",
		"- 后端存储统一采用 SQLite WAL 模式，零外部数据库依赖。",
		"- 所有公开 CLI 输出均需对 API Key 脱敏。",
	}, "\n")
	lines := tokenizeStaticLines(staticMD)

	// Paraphrased duplicate (not verbatim substring) -> should be detected as covered.
	if !isCoveredByStaticContext(staticMD, lines, "后端存储采用 SQLite WAL 模式，无外部数据库依赖") {
		t.Fatalf("expected paraphrased fact already in notes.md to be deduped")
	}
	// Distinct detail not covered in notes.md -> must NOT be falsely deduped.
	if isCoveredByStaticContext(staticMD, lines, "SQLite WAL 模式下连接池必须设置 busy_timeout=5000 防止并发锁表") {
		t.Fatalf("expected genuinely new detail about busy_timeout NOT to be deduped")
	}
}
