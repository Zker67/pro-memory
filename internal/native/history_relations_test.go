package native_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestCodexHistoryRelationsMetadataBackfill(t *testing.T) {
	f := newScanFixture(t)
	writeScanFile(t, f.path, f.head("main")+turn("q", "user", "root question", f.ts))
	for id, control := range map[string]string{
		"child":    `"source":{"subagent":{"thread_spawn":{"parent_thread_id":"main"}}}`,
		"direct":   `"source":{"subagent":{"parent_thread_id":"main"}}`,
		"fork":     `"forked_from_id":"main"`,
		"conflict": `"source":{"subagent":{"parent_thread_id":"direct","thread_spawn":{"parent_thread_id":"main"}}}`,
	} {
		header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,%s}}
`, id, f.cwd, control)
		writeScanFile(t, filepath.Join(filepath.Dir(f.path), id+".jsonl"), header+turn(id, "user", "question "+id, f.ts+5))
	}
	if r := f.scan(t); r.Added != 5 || r.Errors != 0 {
		t.Fatal(r)
	}
	check := func() {
		t.Helper()
		root := historyFixtureThread(t, f, "main")
		links, err := f.st.HistoryRelations(t.Context(), f.cfg.Collector.Roots, root)
		if err != nil || len(links) != 3 {
			t.Fatal("metadata relationship count", links, err)
		}
		for _, r := range []store.HistoryRelation{{Session: "child", Kind: "subagent"}, {Session: "direct", Kind: "subagent"}, {Session: "fork", Kind: "fork"}} {
			if !slices.Contains(links, r) {
				t.Fatal("missing direct relation", r, links)
			}
		}
	}
	check()
	db := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	historyFixtureExec(t, db, `DROP TABLE history_parents; UPDATE watermarks SET source=replace(source,'history_metadata_v2_','history_metadata_v1_') WHERE source LIKE 'history_metadata_v2_%'`)
	if r := f.scan(t); r.Skipped != 5 || r.Added != 0 || r.Changed != 0 || r.Errors != 0 {
		t.Fatal("backfill rewrote turns", r)
	}
	check()
	if r := f.scan(t); r.Skipped != 5 || r.Added != 0 || r.Changed != 0 || r.Errors != 0 {
		t.Fatal("warm scan rewrote turns", r)
	}
}
