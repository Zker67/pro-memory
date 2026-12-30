package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

// Keep the stdio server alive while grants change. Every call, including
// context on a previously returned ID, must see the same grant set as the CLI.
func TestAccountHistoryCLIAndMCP(t *testing.T) {
	home, project, base := t.TempDir(), testutil.TempProject(t), t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Chdir(project)
	cfg := config.Default()
	cfg.Sync.AutoTrigger = false
	cfg.LLM.Provider = "none"
	hosts := []string{"claude", "antigravity"}
	at := time.Now().Unix() - 120
	for _, host := range hosts {
		for _, name := range []string{"primary", "additional"} {
			root := filepath.Join(base, host+"-"+name)
			if err := clients.Write(root, host, project, "accountcheck "+host+" "+name, "reply "+name, at); err != nil {
				t.Fatal(err)
			}
			if name == "primary" {
				cfg.Collector.Roots[host] = root
			} else {
				cfg.Collector.ExtraRoots[host] = []string{root}
			}
		}
	}
	save := func() {
		t.Helper()
		if err := config.Save(home, cfg); err != nil {
			t.Fatal(err)
		}
		var err error
		cfg, err = config.Load(home)
		if err != nil {
			t.Fatal(err)
		}
	}
	save()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if report, err := native.Scan(t.Context(), st, cfg, nil); err != nil || report.Added != 8 || report.Errors != 0 {
		t.Fatal(report, err)
	}
	if err := st.RefreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	cs := mcpClient(t, home, project, "2025-11-25")
	for _, host := range hosts {
		query := func(want int) history.Results {
			t.Helper()
			cli := readHistoryJSON[history.Results](t, "search", "accountcheck", "--agent", host)
			var mcp history.Results
			callHistory(t, cs, "history_search", toolArgs{"query": "accountcheck", "agent": host}, &mcp)
			if !reflect.DeepEqual(cli, mcp) || cli.Total != want || len(cli.Sessions) != want {
				t.Fatalf("%s: CLI %+v MCP %+v", host, cli, mcp)
			}
			var counts history.ClientPage
			callHistory(t, cs, "history_clients", toolArgs{"agent": host}, &counts)
			if counts.Total != min(want, 1) || len(counts.Clients) != counts.Total ||
				want > 0 && (counts.Clients[0].Agent != host || counts.Clients[0].Sessions != want || counts.Clients[0].Messages != 2*want) {
				t.Fatalf("%s account visibility disagrees with client counts: %+v", host, counts)
			}
			return cli
		}
		page := query(2)
		var revoked, retained history.Hit
		for _, hit := range page.Sessions {
			if hit.Agent != host || strings.Contains(hit.Reference, "@") {
				t.Fatal(hit)
			}
			var details history.Page
			callHistory(t, cs, "history_show", toolArgs{"agent": host, "session": hit.Ref, "limit": 1}, &details)
			if len(details.Messages) != 1 || details.Count != 2 || details.Ref != hit.Ref {
				t.Fatal(details)
			}
			if strings.Contains(details.Messages[0].Body, "additional") {
				revoked = hit
			} else {
				retained = hit
			}
		}
		if revoked.Ref == "" || retained.Ref == "" || revoked.Ref == retained.Ref || revoked.MessageID == 0 {
			t.Fatal(page)
		}
		delete(cfg.Collector.ExtraRoots, host)
		save()
		if query(1).Sessions[0].Ref != retained.Ref {
			t.Fatal("wrong account retained")
		}
		callHistory(t, cs, "history_show", toolArgs{"session": revoked.Ref}, nil)
		callHistory(t, cs, "history_context", toolArgs{"message_id": revoked.MessageID}, nil)
		for _, section := range inspectSections {
			callHistory(t, cs, "history_inspect", toolArgs{"session": revoked.Ref, "section": section}, nil)
		}
		var info history.Inspection
		callHistory(t, cs, "history_inspect", toolArgs{"session": retained.Ref}, &info)
		if info.Info == nil || info.Info.Ref != retained.Ref || info.Info.Agent != host || strings.Contains(info.Info.Reference, "@") {
			t.Fatalf("wrong account or exposed internal ID: %+v", info.Info)
		}
		if _, err := callHistoryCLI(t, "show", revoked.Ref, "--json"); err == nil {
			t.Fatal("revoked reference remained valid")
		}
		if err := cfg.SetHostDisabled(host, true); err != nil {
			t.Fatal(err)
		}
		save()
		if query(1).Sessions[0].Ref != retained.Ref {
			t.Fatal("disabling injection hid authorized history")
		}
		delete(cfg.Collector.Roots, host)
		save()
		query(0)
		callHistory(t, cs, "history_show", toolArgs{"session": retained.Ref}, nil)
		callHistory(t, cs, "history_inspect", toolArgs{"session": retained.Ref}, nil)
	}
}
