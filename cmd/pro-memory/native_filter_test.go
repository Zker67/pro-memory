package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Zker67/pro-memory/internal/shared"
)

func TestNativeFiltersBothTransports(t *testing.T) {
	home, dir, path := memoryCLIFixture(t)
	g := readMemoryJSON[shared.Source](t, "grant", "codex", path)
	rule := filepath.Join(filepath.Dir(path), "AGENTS.md")
	if err := os.WriteFile(rule, []byte("导出规则"), 0600); err != nil {
		t.Fatal(err)
	}
	readMemoryJSON[shared.Source](t, "grant", "codex", rule)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	for _, grant := range []string{"", g.ID} {
		args := []string{"native-list", "导出", "--kind", "memory", "--sort", "title", "--days", "7"}
		remote := toolArgs{"query": "导出", "kind": "memory", "sort": "title", "days": 7}
		visible := 2
		if grant != "" {
			args = append(args, "--grant", grant)
			remote["grant"] = grant
			visible = 1
		}
		p := readMemoryJSON[shared.NativePage](t, args...)
		var m shared.NativePage
		callHistory(t, cs, "memory_native_list", remote, &m)
		if !reflect.DeepEqual(p, m) || p.Total != 1 || p.Counts["memory"] != 1 || p.Counts["all"] != visible || p.Counts["instruction"] != visible-1 || p.AgentCounts["codex"] != 1 || p.Items[0].Grant != g.ID || !p.Items[0].HasMemory {
			t.Fatal(p, m)
		}
	}
	f := readMemoryJSON[shared.FindPage](t, "find", "导出", "--source", "native", "--kind", "instruction", "--days", "7", "--sort", "oldest")
	var remote shared.FindPage
	callHistory(t, cs, "memory_find", toolArgs{"source": "native", "query": "导出", "kind": "instruction", "days": 7, "sort": "oldest"}, &remote)
	if !reflect.DeepEqual(f, remote) || len(f.Items) != 1 || f.Items[0].Kind != "instruction" {
		t.Fatal(f, remote)
	}
	for _, args := range [][]string{{"native-list", "--kind", "bad"}, {"native-list", "--sort", "unknown"}, {"native-list", "--days", "0"}, {"find", "导出", "--kind", "memory"}} {
		rejectMemoryCLI(t, args...)
	}
	callHistory(t, cs, "memory_native_list", toolArgs{"days": -3}, nil)
	callHistory(t, cs, "memory_native_list", toolArgs{"kind": "bad"}, nil)
	callHistory(t, cs, "memory_find", toolArgs{"query": "导出", "sort": "oldest"}, nil)
}

func TestNativeListRevisionPreventsShiftedPages(t *testing.T) {
	home, dir, path := memoryCLIFixture(t)
	readMemoryJSON[shared.Source](t, "grant", "codex", path)
	p := readMemoryJSON[shared.NativePage](t, "native-list", "--limit", "1")
	if p.Revision == "" {
		t.Fatal("missing list revision")
	}
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	var m shared.NativePage
	callHistory(t, cs, "memory_native_list", toolArgs{"revision": p.Revision, "limit": 1}, &m)
	if m.Revision != p.Revision {
		t.Fatal("different revision for the same query")
	}
	rule := filepath.Join(filepath.Dir(path), "AGENTS.md")
	if err := os.WriteFile(rule, []byte("new file"), 0600); err != nil {
		t.Fatal(err)
	}
	readMemoryJSON[shared.Source](t, "grant", "codex", rule)
	rejectMemoryCLI(t, "native-list", "--revision", p.Revision, "--offset", "1")
	callHistory(t, cs, "memory_native_list", toolArgs{"revision": p.Revision, "offset": 1}, nil)
	if fresh := readMemoryJSON[shared.NativePage](t, "native-list"); fresh.Total != 2 || fresh.Revision == p.Revision {
		t.Fatal("failed to refresh", fresh)
	}
}
