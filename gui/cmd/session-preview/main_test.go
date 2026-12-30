package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/pkg/app"
	"github.com/egoist/mygo/ui"
)

func TestIsolatedPreview(t *testing.T) {
	for _, sample := range []bool{false, true} {
		root := t.TempDir()
		svc := openPreview(root, sample)
		defer svc.Close()
		cfg := svc.Config()
		if cfg.Sync.AutoTrigger || cfg.Collector.History || cfg.LLM.Provider != "none" {
			t.Fatal("preview can trigger extraction")
		}
		if !sample && len(cfg.Collector.Roots) != 0 {
			t.Fatal("preview silently granted access")
		}
		if !sample {
			m := model.New(svc, filepath.Join(root, "prefs"))
			m.Page.Set(model.PageHistory)
			m.CanOpenAtLoginFn = func() bool { return false }
			m.OpenSourceSettings("")
			tt := ui.NewTester(func() { shell.View(m) }, 1160, 760)
			for range 30 {
				tt.Advance(16 * time.Millisecond)
				time.Sleep(10 * time.Millisecond)
			}
			if _, ok := tt.Find("查找本机来源"); !ok {
				tt.Close()
				t.Fatal("new local preview must open discovery without a grant")
			}
			tt.Close()
			continue
		}
		shared, err := svc.Shared(filepath.Join(root, "workspace", "alpha"))
		if err != nil {
			t.Fatal(err)
		}
		// Check the source layout independently of the workbench. A mixed
		// thread belongs in both filtered sets and only once in the union.
		all, err := shared.NativeList(t.Context(), app.SharedNativeInput{Agent: "codex", Limit: 20})
		if err != nil || all.Total != 1028 || len(all.Items) != 20 {
			t.Fatalf("unexpected synthetic inventory: %d %v", all.Total, err)
		}
		top := map[string]int{}
		for _, row := range all.Items {
			top[row.Kind]++
			if row.Snippet != "" {
				t.Fatal("unfiltered inventory loaded an excerpt")
			}
		}
		if top["summary"] != 19 || top["instruction"] != 1 {
			t.Fatalf("preview no longer reproduces summary-heavy first page: %v", top)
		}
		hidden, err := shared.Find(t.Context(), app.SharedFindInput{Source: "native", Query: "未启用的补充笔记"})
		if err != nil || len(hidden.Items) != 0 {
			t.Fatal("search exposed a residual memory from a different store", err)
		}
		only, err := shared.NativeList(t.Context(), app.SharedNativeInput{Agent: "codex", Kind: "memory", Limit: 1})
		if err != nil || only.Total < 250 || len(only.Items) != 1 || only.Items[0].Title != "时区与日期字段约定" || !only.Items[0].HasMemory {
			t.Fatalf("missing mixed thread on first memory page: %d %v", only.Total, err)
		}
		discovered, err := shared.Discover(t.Context(), app.SharedDiscoveryInput{})
		if err != nil || discovered.Total < 2 {
			t.Fatal("missing isolated memory discovery samples", err)
		}
		for _, v := range discovered.Items {
			if !previewAllowsEdit(true, root, v.Path) || previewAllowsEdit(false, root, v.Path) || !strings.HasPrefix(v.Grant, "na1_") {
				t.Fatalf("unexpected preview candidate or permission: %s manual=%v linked=%v", v.Agent, v.ManualOnly, v.Grant != "")
			}
		}
		if previewAllowsEdit(true, root, t.TempDir()) {
			t.Fatal("external writes allowed in preview")
		}
		realm, err := shared.WithNativeScope("realm").NativeList(t.Context(), app.SharedNativeInput{Query: "另一个项目的导出记录"})
		if err != nil || len(realm.Items) != 1 {
			t.Fatal("missing second project sample", err)
		}
		hitsByKind, err := shared.Find(t.Context(), app.SharedFindInput{Query: "导出", Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if len(hitsByKind.Unavailable) != 0 || len(hitsByKind.NativeGaps) != 0 {
			t.Fatalf("unexpected gaps in the complete sample: %v %+v", hitsByKind.Unavailable, hitsByKind.NativeGaps)
		}
		alma, err := shared.NativeList(t.Context(), app.SharedNativeInput{Agent: "alma", Query: "离线副本"})
		if err != nil || alma.Total != 1 || alma.Items[0].Kind != "memory" {
			t.Fatal("missing independent Alma memory", err)
		}
		byKind := map[string]int{}
		linked := false
		for _, item := range hitsByKind.Items {
			byKind[item.Source]++
			if item.Source == "fact" {
				trace, err := shared.Trace(t.Context(), app.SharedTraceInput{ID: item.ID})
				if err != nil {
					t.Fatal(err)
				}
				if len(trace.Items) == 1 && trace.Items[0].MessageID > 0 {
					linked = true
				}
			}
		}
		if byKind["profile"] != 1 || byKind["native"] != 5 || byKind["history"] < 1 || !linked {
			t.Fatalf("sample search %v linked=%v", byKind, linked)
		}
		p, err := svc.History(t.Context(), app.HistoryFilter{Limit: 100})
		if err != nil || p.Total != len(app.Sources())+2 {
			t.Fatalf("preview: %d %v", p.Total, err)
		}
		if first := p.Threads[0]; !first.Favorite || !first.Pinned || first.Model != "gpt-5" || first.GitBranch != "feature/export" || first.Tokens != 1836 || first.Source != "cli" {
			t.Fatalf("sample did not exercise the native metadata and flags: %+v", first)
		}
		for _, spec := range app.Sources() {
			found, err := svc.History(t.Context(), app.HistoryFilter{Host: spec.ID})
			if err != nil || found.Total < 1 {
				t.Fatalf("missing %s %v", spec.ID, err)
			}
		}
		hits, err := svc.History(t.Context(), app.HistoryFilter{Query: "export.go"})
		if err != nil || hits.Total != 1 || hits.Threads[0].Hits != 2 {
			t.Fatal("expected two export.go matches")
		}
		// The CLI and MCP reader must see the same isolated native inventory.
		r, err := history.New(svc.Home(), root, "all")
		if err != nil {
			t.Fatal(err)
		}
		list, err := r.List(t.Context(), history.ListInput{Limit: 50})
		if err != nil || list.Total != p.Total {
			t.Fatalf("reader total %d / GUI %d: %v", list.Total, p.Total, err)
		}
		seen := map[string]bool{}
		for _, h := range list.Sessions {
			if h.Snippet != "" || h.MessageID != 0 || h.Ref == "" {
				t.Fatalf("unexpected list payload: %+v", h)
			}
			seen[h.Agent] = true
		}
		for _, spec := range app.Sources() {
			if !seen[spec.ID] {
				t.Fatalf("missing reader client %s", spec.ID)
			}
		}
		found, err := r.Search(t.Context(), history.SearchInput{Query: "export.go", ListInput: history.ListInput{Starred: true, Since: "7d"}})
		if err != nil || found.Total != 1 || found.Sessions[0].MessageCount != 2 || found.Sessions[0].MessageID != hits.Threads[0].HitID {
			t.Fatalf("reader search: %+v %v", found, err)
		}
		if out := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); out != "" {
			m := model.New(svc, filepath.Join(root, "prefs"))
			m.Page.Set(model.PageHistory)
			tt := ui.NewTester(func() { shell.View(m) }, 1400, 860)
			defer tt.Close()
			end := time.Now().Add(6 * time.Second)
			for {
				tt.Advance(16 * time.Millisecond)
				if _, ok := tt.Find("如何在导出时保留原始时间？"); ok {
					break
				}
				if time.Now().After(end) {
					t.Fatal("preview did not load")
				}
				time.Sleep(10 * time.Millisecond)
			}
			for range 30 {
				tt.Advance(16 * time.Millisecond)
				time.Sleep(10 * time.Millisecond)
			}
			file, err := os.Create(filepath.Join(out, "all-clients.png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(file, tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
