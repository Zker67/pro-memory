package main

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

// Exercise real adapter layouts in an isolated home, including unassigned
// clients. No fixture may disappear between ingestion and the agent surface.
func TestHistoryAgentSourceMatrix(t *testing.T) {
	home, dir, base := t.TempDir(), testutil.TempProject(t), t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Chdir(dir)
	cfg := config.Default()
	cfg.LLM.Provider = "none"
	cfg.Sync.AutoTrigger = false
	cfg.Collector.History = false
	cfg.Collector.Roots = map[string]string{}
	ids := config.SourceIDs()
	at := time.Now().Unix() - 100
	for i, id := range ids {
		root := filepath.Join(base, id)
		if err := clients.Write(root, id, dir, "矩阵提问 "+id, "矩阵回复 "+id, at-int64(i*20)); err != nil {
			t.Fatal(id, err)
		}
		cfg.Collector.Roots[id] = root
	}
	if err := config.Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	report, err := native.Scan(t.Context(), st, cfg, nil)
	if err != nil || report.Errors != 0 || int(report.Added) != 2*len(ids) {
		t.Fatalf("failed fixture scan: %+v %v", report, err)
	}
	if err := st.RefreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	cs := mcpClient(t, home, dir, "2025-11-25", "--scope", "all")
	clientsPage := readHistoryJSON[history.ClientPage](t, "clients", "--all", "--limit", "50")
	var remote history.ClientPage
	callHistory(t, cs, "history_clients", toolArgs{"limit": 50}, &remote)
	if !reflect.DeepEqual(clientsPage, remote) || remote.Total != len(ids) || len(remote.Clients) != len(ids) {
		t.Fatalf("client coverage %d/%d", remote.Total, len(ids))
	}
	for i, id := range ids {
		t.Run(id, func(t *testing.T) {
			client := remote.Clients[i]
			if client.Agent != id || client.Messages != 2 || client.Sessions != 1 {
				t.Fatal(client)
			}
			results := readHistoryJSON[history.Results](t, "search", "矩阵提问", "--agent", id, "--all", "--prompts-only", "--metadata-only")
			var hits history.Results
			callHistory(t, cs, "history_search", toolArgs{"agent": id, "query": "矩阵提问", "prompts_only": true, "metadata_only": true}, &hits)
			if !reflect.DeepEqual(results, hits) || len(hits.Sessions) != 1 || hits.Sessions[0].Snippet != "" || hits.Sessions[0].MatchRole != "user" {
				t.Fatalf("inconsistent direct prompt: %+v %+v", results, hits)
			}
			hit := hits.Sessions[0]
			var detail history.Inspection
			callHistory(t, cs, "history_inspect", toolArgs{"session": hit.Ref}, &detail)
			info := readHistoryJSON[history.Inspection](t, "inspect", hit.Ref, "--all")
			if !reflect.DeepEqual(info, detail) || info.Info == nil || info.Info.Agent != id || info.Info.ToolsSupported != client.ToolsSupported || info.Info.Count != 2 {
				t.Fatalf("mismatched inspect result: %+v", info)
			}
			var page history.Page
			callHistory(t, cs, "history_context", toolArgs{"session": hit.Ref, "message_id": hit.MessageID}, &page)
			if len(page.Messages) != 1 || page.Messages[0].Body != "矩阵提问 "+id {
				t.Fatalf("wrong prompt: %+v", page)
			}
		})
	}
}
