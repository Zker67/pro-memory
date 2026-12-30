package native_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/store"
)

func TestCodexInternalNeverIndexedOrStaged(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.SkipSubagents = false
	f.save(t)
	hidden := strings.Replace(f.head("internal"), `"payload":{`, `"payload":{"source":{"internal":"guardian"},`, 1)
	writeScanFile(t, f.path, hidden+turn("hidden", "user", "internal payload", f.ts))
	writeScanFile(t, filepath.Join(filepath.Dir(f.path), "review.jsonl"), f.head("main")+turn("visible", "user", "/review", f.ts+1))
	if r := f.scan(t); r.Added != 1 {
		t.Fatalf("unexpected scan %+v", r)
	}
	writeScanFile(t, f.path, hidden+turn("hidden", "user", "internal payload", f.ts)+turn("a", "assistant", "answer", f.ts+2))
	if r := f.scan(t, f.path); r.Added != 0 {
		t.Fatalf("unexpected append %+v", r)
	}
	f.check(t, "/review")
	h, err := f.st.History(t.Context(), map[string]string{"codex": f.root}, store.HistoryFilter{})
	if err != nil || h.Total != 1 || len(h.Threads) != 1 || h.Threads[0].Session != "main" {
		t.Fatalf("unexpected history %+v, %v", h, err)
	}
}
