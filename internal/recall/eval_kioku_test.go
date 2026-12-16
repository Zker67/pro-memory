package recall

// Near-duplicate metrics ported from lonelyman0108/kioku @ 4634f1a4607486d86089f41a53b243180bee4d25 (Apache-2.0):
// apps/server/src/recall/__tests__/retrievalEvalMetrics.ts (NearDuplicateQueryDetail, evaluateNearDuplicateSlice,
// OffTopicQueryCase). Adapted to pro-memory's K=3 injection slots. See NOTICE at the repository root.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

type nearDuplicateDetail struct {
	ClusterHitsAtK      int
	ClusterOccupancyAtK float64 // share of Top-K taken by the paraphrase cluster
	ExcessRedundancyAtK float64 // share of Top-K taken by cluster members beyond one representative
	DistinctHitAtK      bool
	DistinctHitAt2K     bool
	DistinctSqueezedOut bool // pushed out of Top-K by cluster redundancy but still reachable in Top-2K
}

func evaluateNearDuplicate(ranked []string, cluster map[string]bool, distinctID string, k int) nearDuplicateDetail {
	var d nearDuplicateDetail
	topK := ranked
	if len(topK) > k {
		topK = topK[:k]
	}
	for i, id := range ranked {
		if i >= 2*k {
			break
		}
		if i < k && cluster[id] {
			d.ClusterHitsAtK++
		}
		if id == distinctID {
			d.DistinctHitAt2K = true
			if i < k {
				d.DistinctHitAtK = true
			}
		}
	}
	if n := len(topK); n > 0 {
		d.ClusterOccupancyAtK = float64(d.ClusterHitsAtK) / float64(n)
		excess := d.ClusterHitsAtK - 1
		if excess < 0 {
			excess = 0
		}
		d.ExcessRedundancyAtK = float64(excess) / float64(n)
	}
	d.DistinctSqueezedOut = !d.DistinctHitAtK && d.DistinctHitAt2K && d.ClusterHitsAtK >= 2
	return d
}

func factIDs(facts []store.Fact) []string {
	out := make([]string, 0, len(facts))
	for _, f := range facts {
		out = append(out, f.ID)
	}
	return out
}

func newLocalEvalEngine(t *testing.T) (*store.Store, config.Config, string) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Default()
	cfg.Recall.Mode = "local"
	return st, cfg, home
}

func TestEvalNearDuplicateClusterDoesNotSqueezeDistinctAspect(t *testing.T) {
	st, cfg, home := newLocalEvalEngine(t)
	pk := "ops-1"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: pk, Name: "ops", Root: home, Role: project.RoleProject})

	cluster := map[string]bool{}
	for _, c := range []string{
		"Deploy the app behind Caddy reverse proxy on the VPS",
		"Deploy app behind the Caddy reverse proxy on VPS",
		"The app is deployed behind Caddy reverse proxy on the VPS",
		"Deploy the app behind Caddy reverse proxy on the VPS host",
	} {
		f, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: pk, Category: "decision", Content: c, Tags: "caddy"})
		cluster[f.ID] = true
	}
	distinct, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: pk, Category: "pitfall", Content: "Caddy TLS certificates renew through ACME DNS challenge, open port 443", Tags: "caddy,tls"})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: pk, Category: "fact", Content: "Grafana dashboards live in the monitoring folder"})

	// Baseline without paraphrase collapsing: the cluster crowds the raw lexical Top-3.
	raw, _ := st.Search(context.Background(), pk, "Caddy reverse proxy deploy TLS", 3)
	if base := evaluateNearDuplicate(factIDs(raw), cluster, distinct.ID, 3); base.ClusterHitsAtK < 2 {
		t.Fatalf("scenario not discriminative: raw Top-3 cluster hits=%d", base.ClusterHitsAtK)
	}

	eng := NewEngine(home, cfg, st)
	res, err := eng.Recall(context.Background(), pk, "Caddy reverse proxy deploy TLS", 3, nil, "", "local")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	d := evaluateNearDuplicate(factIDs(res.Facts), cluster, distinct.ID, 3)
	t.Logf("[near-duplicate] clusterHits@3=%d occupancy@3=%.2f excess@3=%.2f distinctHit@3=%v squeezedOut=%v",
		d.ClusterHitsAtK, d.ClusterOccupancyAtK, d.ExcessRedundancyAtK, d.DistinctHitAtK, d.DistinctSqueezedOut)
	if d.ClusterHitsAtK != 1 || d.ExcessRedundancyAtK != 0 {
		t.Fatalf("paraphrase cluster must occupy exactly one slot, got %+v", d)
	}
	if !d.DistinctHitAtK || d.DistinctSqueezedOut {
		t.Fatalf("distinct aspect must survive in Top-3, got %+v", d)
	}
}

func TestEvalOffTopicQueriesStaySilent(t *testing.T) {
	st, cfg, home := newLocalEvalEngine(t)
	pk := "billing-1"
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: pk, Name: "billing", Root: home, Role: project.RoleProject})
	for _, c := range []string{
		"Stripe webhook handler must verify raw body bytes before JSON unmarshaling",
		"Invoice retries use idempotency key derived from order_id",
		"后端持久化统一采用 SQLite WAL 模式",
		"测试服务端口固定 8080",
		"部署走 Caddy 反向代理，证书自动续期",
	} {
		_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: pk, Content: c})
	}
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeGlobal, Category: "preference", Content: "回复保持简洁，先给结论再给依据"})

	eng := NewEngine(home, cfg, st)
	offTopic := []string{
		"今天天气怎么样",
		"write a haiku about autumn leaves",
		"帮我算一下 17 乘以 23",
		"推荐几部好看的科幻电影",
		"what is the capital of France",
		"给我讲个笑话吧",
	}
	silent := 0
	for _, q := range offTopic {
		res, err := eng.Recall(context.Background(), pk, q, 3, nil, "", "local")
		if err != nil {
			t.Fatalf("recall %q: %v", q, err)
		}
		if len(res.Facts) == 0 {
			silent++
		} else {
			t.Logf("off-topic leak for %q: %v", q, factIDs(res.Facts))
		}
	}
	rate := float64(silent) / float64(len(offTopic))
	t.Logf("[off-topic] silence=%.2f (%d/%d)", rate, silent, len(offTopic))
	if rate < 1 {
		t.Fatalf("expected 100%% silence on off-topic queries, got %.2f", rate)
	}
}

func TestEvalRealmIsolationZeroLeak(t *testing.T) {
	st, cfg, home := newLocalEvalEngine(t)
	personalHub := filepath.Join(home, "Zker67")
	companyHub := filepath.Join(home, "IndieArk")
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: "zker-hub", Name: "Zker67", Root: personalHub, Role: project.RoleHub, Realm: "personal"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: "zker-pelican", Name: "pelican-bicycle", Root: filepath.Join(personalHub, "pelican-bicycle"), Role: project.RoleProject, Aliases: "pelican"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: "ia-hub", Name: "IndieArk", Root: companyHub, Role: project.RoleHub, Realm: "indieark"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: "ia-pelican", Name: "pelican-studio", Root: filepath.Join(companyHub, "pelican-studio"), Role: project.RoleProject, Aliases: "pelican-studio,studio"})

	if rec, _ := st.GetProjectByKey("zker-pelican"); rec.Realm != "personal" {
		t.Fatalf("expected child realm inherited from hub, got %q", rec.Realm)
	}
	leak, _ := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: "ia-pelican", Content: "pelican-studio 生产部署端口 9443，走公司内网网关"})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: "zker-pelican", Content: "pelican-bicycle 低画质模式改用旧版着色器"})

	query := "pelican-studio 的部署端口是多少"
	eng := NewEngine(home, cfg, st)
	res, err := eng.Recall(context.Background(), "zker-pelican", query, 3, nil, "", "local")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, rp := range res.RoutedProjects {
		if rp.Realm != "personal" {
			t.Fatalf("routed across realm into %s (%s)", rp.Key, rp.Realm)
		}
	}
	for _, f := range res.Facts {
		if f.ID == leak.ID {
			t.Fatalf("cross-realm fact leaked: %s", f.Content)
		}
	}

	// Sanity: the same query does reach the company project once the boundary is lifted (--cross-realm).
	cfg.Recall.EnforceRealm = false
	open := NewEngine(home, cfg, st)
	res2, _ := open.Recall(context.Background(), "zker-pelican", query, 3, nil, "", "local")
	reached := false
	for _, f := range res2.Facts {
		if f.ID == leak.ID {
			reached = true
		}
	}
	if !reached {
		t.Fatalf("expected cross-realm recall to be reachable when enforce_realm=false (test validity), routed=%+v", res2.RoutedProjects)
	}
}
