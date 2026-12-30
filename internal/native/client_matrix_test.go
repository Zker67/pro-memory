package native_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

// Walk the entire registry via its public grant keys. A source which is only
// listed in settings (or can only be parsed in isolation) cannot pass.
func TestClientMatrix(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.History = false
	f.cfg.Collector.Roots = map[string]string{}
	ids := config.SourceIDs()
	// Keep a floor independent of the registry: removing a reader should
	// fail this test even if its fixtures would otherwise be skipped.
	// Wake v0.11.8 clients and the independent Trae CN handoff reader.
	for _, required := range []string{
		"claude", "codex", "qoder", "copilot", "cursor", "cursor_ide",
		"opencode", "kiro", "gemini", "pi", "omp", "grok", "kimi",
		"antigravity", "deepseek_harness", "hermes", "openclaw",
		"codebuddy", "workbuddy", "zcode", "craft", "devin", "kilo",
		"kilocode", "grok_bot", "mimo", "doubao", "qwen_work", "qwen_legacy",
		"factory", "trae_cn", "finch", "alma",
	} {
		if !slices.Contains(ids, required) {
			t.Errorf("missing client source %s", required)
		}
	}
	for i, host := range ids {
		root := filepath.Join(filepath.Dir(f.root), "fixture-"+host)
		if err := clients.Write(root, host, f.cwd, "原文 "+host, "答复 "+host, f.ts-int64(20*i)); err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if !native.HasSourceFiles(t.Context(), host, root) {
			t.Errorf("%s not discoverable", host)
		}
		f.cfg.Collector.Roots[host] = root
	}
	f.save(t)
	roots := f.cfg.Collector.ActiveRoots()
	for _, host := range ids {
		t.Run(host, func(t *testing.T) {
			ctx := t.Context()
			scan, err := native.ScanSource(ctx, f.st, f.cfg, host)
			if err != nil || scan.Errors != 0 || scan.Added != 2 {
				t.Fatalf("first scan %+v %v", scan, err)
			}
			p, err := f.st.History(ctx, roots, store.HistoryFilter{Host: host, Query: "原文"})
			if err != nil || p.Total != 1 || len(p.Threads) != 1 || p.Threads[0].Host != host {
				t.Fatalf("search %+v %v", p, err)
			}
			detail, err := f.st.Transcript(ctx, roots, p.Threads[0], "答复", 0, 0, 16)
			if err != nil || len(detail.Messages) != 2 || detail.Hits != 1 {
				t.Fatalf("transcript %+v %v", detail, err)
			}
			for i, m := range detail.Messages {
				if m.Role != []string{"user", "assistant"}[i] || m.Body != []string{"原文 " + host, "答复 " + host}[i] {
					t.Fatalf("unexpected role or body: %+v", m)
				}
			}
		})
	}
	if t.Failed() {
		return
	}
	f.cfg.Hosts.Disabled = []string{"cursor"}
	f.save(t)
	if active := f.cfg.Collector.ActiveRoots(); active["cursor"] != roots["cursor"] || active["cursor_ide"] != roots["cursor_ide"] || len(active) != len(ids) {
		t.Fatal("Cursor hook switch must leave both collection sources active")
	}
	events := native.WatchRoots(f.cfg)
	if len(events) < len(ids) {
		t.Fatal("not every grant can be watched")
	}
	check := f.scan(t)
	if check.Added != 0 || check.Errors != 0 || check.Skipped < len(ids) {
		t.Fatalf("repeat scan %+v", check)
	}
	p, err := f.st.History(t.Context(), roots, store.HistoryFilter{Query: "原文", Limit: 100})
	if err != nil || p.Total != len(ids) {
		t.Fatalf("cross-source count %d want %d %v", p.Total, len(ids), err)
	}
	if n, err := f.st.NativePendingFor(roots); err != nil || n != 0 {
		t.Fatalf("unexpected extraction after history read %d %v", n, err)
	}
	t.Logf("%d grants, %d turns, rescan added 0", len(ids), 2*len(ids))
}

func TestDiscoverySkipsProfileBackups(t *testing.T) {
	f := newScanFixture(t)
	base := filepath.Dir(f.root)
	f.cfg.Collector.Roots = map[string]string{
		"hermes":     filepath.Join(base, ".hermes"),
		"cursor_ide": filepath.Join(base, "Cursor", "User"),
		"copilot":    filepath.Join(base, ".copilot"),
	}
	f.save(t)
	allowed := native.WatchDirectoryFilter(f.cfg)
	var notifications []string
	for host, path := range map[string]string{
		"hermes":     "backups/archive/state.db",
		"cursor_ide": "globalStorage/extension/state.vscdb",
		"copilot":    "backup/session-store.db",
	} {
		root := f.cfg.Collector.Roots[host]
		file := filepath.Join(root, path)
		writeScanFile(t, file, "not a database")
		if native.HasSourceFiles(t.Context(), host, root) || allowed(filepath.Dir(file)) {
			t.Errorf("%s discovered a database outside its scope", host)
		}
		notifications = append(notifications, file)
	}
	if !allowed(filepath.Join(base, ".hermes", "profiles", "user")) || !allowed(filepath.Join(base, "Cursor", "User", "workspaceStorage", "id")) {
		t.Fatal("regular profiles must stay watched")
	}
	if f.scan(t).Files != 0 || f.scan(t, notifications...).Files != 0 {
		t.Fatal("profile backups should not be scanned")
	}
}
