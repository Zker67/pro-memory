package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/shared"
)

func TestMemoryNativeScanContinuation(t *testing.T) {
	home, dir, _ := memoryCLIFixture(t)
	docs := filepath.Join(t.TempDir(), "notes")
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	// Only two matches in the first 16 MiB. The last file must still be
	// reachable via a document scan offset distinct from the hit offset.
	const term = "继续定位"
	const size = 2 << 20
	blank := []byte(strings.Repeat(" ", size))
	for i := 0; i < 9; i++ {
		data := blank
		if i == 0 || i == 1 || i == 8 {
			data = append([]byte(term), blank[len(term):]...)
		}
		if err := os.WriteFile(filepath.Join(docs, strconv.Itoa(i)+".md"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	grant := readMemoryJSON[shared.Source](t, "grant", "opencode", docs)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory")
	const tool = "memory_native_list"
	args := []string{"native-list", term, "--grant", grant.ID, "--limit", "1"}
	first := readMemoryJSON[shared.NativePage](t, args...)
	if first.Total != 2 || len(first.Items) != 1 || first.NextOffset != 1 || first.NextScanOffset != 8 {
		t.Fatalf("missing first continuation: %+v", first)
	}
	var tail shared.NativePage
	callHistory(t, cs, tool, toolArgs{"query": term, "grant": grant.ID, "limit": 1, "offset": first.NextOffset}, &tail)
	if tail.NextOffset != 0 || tail.NextScanOffset != first.NextScanOffset || len(tail.Items) != 1 || tail.Items[0].Ref == first.Items[0].Ref {
		t.Fatalf("bad last hit in batch: %+v", tail)
	}
	scan := strconv.Itoa(tail.NextScanOffset)
	next := readMemoryJSON[shared.NativePage](t, append(args, "--scan-offset", scan)...)
	var remote shared.NativePage
	callHistory(t, cs, tool, toolArgs{"query": term, "grant": grant.ID, "limit": 1, "scan_offset": tail.NextScanOffset}, &remote)
	if !reflect.DeepEqual(next, remote) || len(next.Items) != 1 || next.Items[0].Title != "8.md" || next.NextOffset != 0 || next.NextScanOffset != 0 {
		t.Fatalf("missing last batch or inconsistent transports: %+v %+v", next, remote)
	}
	var meta shared.NativePage
	callHistory(t, cs, tool, toolArgs{"grant": grant.ID, "scan_offset": tail.NextScanOffset}, &meta)
	if len(meta.Items) != 1 || meta.Items[0].Ref != next.Items[0].Ref || meta.Items[0].Snippet != "" {
		t.Fatal("metadata scan should not read document contents")
	}
	for _, invalid := range []toolArgs{{"scan_offset": 8}, {"agent": "opencode", "scan_offset": 8}, {"grant": grant.ID, "scan_offset": 0}, {"grant": grant.ID, "scan_offset": -1}, {"grant": grant.ID, "scan_offset": 1.5}, {"grant": grant.ID, "scan_offset": nil}} {
		callHistory(t, cs, tool, invalid, nil)
	}
	readMemoryJSON[any](t, "revoke", grant.ID)
	callHistory(t, cs, tool, toolArgs{"query": term, "grant": grant.ID, "scan_offset": 8}, nil)
	rejectMemoryCLI(t, append(args, "--scan-offset", scan)...)
}

func TestMemoryNativeScanTextHints(t *testing.T) {
	for _, tc := range []struct {
		page       shared.NativePage
		want, omit string
	}{
		{shared.NativePage{NextOffset: 1, NextScanOffset: 8}, "--offset 1", "--scan-offset 8"},
		{shared.NativePage{NextScanOffset: 8}, "--scan-offset 8", "下一页加 --offset"},
		{shared.NativePage{Skipped: 3}, "native-list --grant", "--scan-offset"},
	} {
		var text strings.Builder
		if err := printMemory(&text, tc.page); err != nil || !strings.Contains(text.String(), tc.want) || strings.Contains(text.String(), tc.omit) {
			t.Fatalf("incorrect next action %q: %v", text.String(), err)
		}
	}
}
