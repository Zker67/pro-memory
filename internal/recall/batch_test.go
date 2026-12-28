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
	"github.com/Zker67/pro-memory/internal/store"
)

// Each request has the same simulated service cost. Check the actual request
// count and chosen IDs, not wall time, so a slow CI host cannot hide a regression.
func TestBatchedRouteAndRank(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 32; i++ {
		key := fmt.Sprintf("subproject-%02d", i)
		if _, err := st.UpsertProjectRecord(store.ProjectRecord{Key: key, Name: key, Role: "project", Root: filepath.Join(home, key)}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "fact", Content: fmt.Sprintf("Background operations fact number %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	card, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "decision", Content: "Use WAL checkpoints for durable journaling"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Recall.Mode = "decision"
	cfg.Recall.ProjectJevRoute = true
	cfg.Recall.FallbackLocal = false
	cfg.Recall.APIKeyEnv = "PRO_MEMORY_SYNTHETIC_KEY"
	t.Setenv(cfg.Recall.APIKeyEnv, "synthetic")
	for _, tc := range []struct {
		name     string
		want     int
		wantFact bool
	}{
		{"no-memory", 1, false}, {"verified", 2, true}, {"legacy", 3, true}, {"rejected", 4, true}, {"external", 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				time.Sleep(50 * time.Millisecond)
				var body struct {
					Questions map[string]any
					State     struct {
						Candidates map[string]struct{ Content string }
						Projects   map[string]any
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				a := map[string]any{}
				no := map[string]any{"noul": 0.01}
				yes := map[string]any{"noul": 0.98}
				route := body.Questions["needs_project"] != nil
				if tc.name == "rejected" && route && body.Questions["rank"] != nil {
					w.WriteHeader(422)
					return
				}
				if route {
					a["needs_project"] = no
					if tc.name == "external" {
						a["needs_project"] = yes
						a["target_project"] = map[string]any{"probabilities": map[string]float64{"P01": 1}}
					}
				}
				if body.Questions["needs_memory"] != nil && !(route && tc.name == "legacy") {
					a["needs_memory"] = yes
					if tc.name == "no-memory" || (tc.name == "external" && route) {
						a["needs_memory"] = no
					}
					probs := map[string]float64{}
					for k, v := range body.State.Candidates {
						if strings.Contains(v.Content, "WAL") {
							probs[k] = 1
						}
					}
					a["rank"] = map[string]any{"probabilities": probs}
				}
				for k, v := range body.State.Candidates {
					if body.Questions["fit::"+k] != nil {
						a["fit::"+k] = no
						if strings.Contains(v.Content, "WAL") {
							a["fit::"+k] = yes
						}
					}
				}
				if len(body.State.Projects) > 0 && !route {
					a["fit::P01"] = yes
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"answers": a})
			}))
			defer srv.Close()
			cfg.Recall.BaseURL = srv.URL
			eng := NewEngine(home, cfg, st)
			start := time.Now()
			res, err := eng.Recall(context.Background(), "subproject-00", "How do we persist changes?", 3, nil, "", "")
			t.Logf("calls=%d elapsed=%v", calls.Load(), time.Since(start))
			if err != nil || (tc.wantFact && (len(res.Facts) != 1 || res.Facts[0].ID != card.ID)) || (!tc.wantFact && len(res.Facts) != 0) {
				t.Fatalf("facts=%v err=%v", res.Facts, err)
			}
			if tc.name == "external" && len(res.RoutedProjects) != 1 {
				t.Fatal("lost external route")
			}
			if res.Trace == nil || res.Trace.SharedRoutePass != (tc.name == "verified" || tc.name == "no-memory") {
				t.Fatalf("wrong trace: %+v", res.Trace)
			}
			if int(calls.Load()) != tc.want {
				t.Errorf("calls=%d want=%d", calls.Load(), tc.want)
			}
		})
	}
}

func TestLocalIdentifierRequiresUniqueEligibleFact(t *testing.T) {
	st, cfg, home := newLocalEvalEngine(t)
	cfg.Recall.Mode = "decision"
	cfg.Recall.CrossProject = false
	cfg.Recall.FallbackLocal = false
	cfg.Recall.APIKeyEnv = "PRO_MEMORY_EMPTY_KEY"
	t.Setenv(cfg.Recall.APIKeyEnv, "")
	eng := NewEngine(home, cfg, st)
	const pk = "sample-app"
	card, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: pk, Content: "Check trusted_hash before enabling a hook"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := eng.Recall(context.Background(), pk, "查一下 trusted_hash 的记忆", 3, nil, "", "")
	if err != nil || got.Trace == nil || got.Trace.Strategy != "exact_identifier" || len(got.Facts) != 1 || got.Facts[0].ID != card.ID {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	for _, tc := range []struct {
		q, static string
		excluded  map[string]bool
	}{
		{"不要使用记忆 trusted_hash", "", nil}, {"trusted_hash", card.Content, nil}, {"trusted_hash", "", map[string]bool{card.ID: true}}, {"trusted_hash 所属的另一个项目", "", nil},
	} {
		if _, ok := eng.lookupIdentifier(context.Background(), pk, tc.q, tc.excluded, tc.static); ok {
			t.Errorf("should abstain on %q", tc.q)
		}
	}
	if _, err := st.AddFact(store.Fact{Scope: store.ScopeGlobal, Content: "Review trusted_hash in all clients"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := eng.lookupIdentifier(context.Background(), pk, "trusted_hash", nil, ""); ok {
		t.Fatal("ambiguous lookup skipped semantic verification")
	}
}

func TestDedupPreservesConstraints(t *testing.T) {
	const text = "Deploy the backend to production with retry delay 15 seconds"
	var seen cardSet
	f := store.Fact{Content: text, Scope: store.ScopeProject, ProjectKey: "projectA"}
	if !seen.accept(f) || seen.accept(f) {
		t.Fatal("duplicate admission")
	}
	for _, other := range []string{"Do not " + text, strings.Replace(text, "15", "16", 1)} {
		f.Content = other
		if !seen.accept(f) || isCoveredByStaticContext(other, tokenizeStaticLines(other), text) {
			t.Errorf("lost constraint %q", other)
		}
	}
	f.Content = text
	f.ProjectKey = "projectB"
	if !seen.accept(f) {
		t.Fatal("merged cross-project records")
	}
}
