package native_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

// Exercise both real readers against one isolated grant. Kiro can create
// its target directory well before it finishes copying a conversation.
func TestKiroV3ScanMigration(t *testing.T) {
	f := newScanFixture(t)
	f.root = filepath.Join(filepath.Dir(f.home), ".kiro")
	f.cfg.Collector.Roots = map[string]string{"kiro": f.root}
	f.save(t)
	legacy := filepath.Join(f.root, "sessions", "cli", "common")
	dir := filepath.Join(f.root, "sessions", "001", "common")
	path := filepath.Join(dir, "messages.jsonl")
	writeScanFile(t, legacy+".json", fmt.Sprintf(`{"cwd":%q}`, f.cwd))
	writeScanFile(t, legacy+".jsonl", fmt.Sprintf(`{"kind":"Prompt","uuid":"shared","data":{"meta":{"timestamp":%d},"content":[{"kind":"text","data":"repeated question"}]}}
{"kind":"AssistantMessage","uuid":"answer","data":{"meta":{"timestamp":%d},"content":[{"kind":"text","data":"legacy reply"}]}}
`, f.ts, f.ts+1))
	// A JSONL dump of the tools must not fall through to the v2 parser.
	writeScanFile(t, filepath.Join(dir, "tool-outputs", "dump.jsonl"), `{"kind":"Prompt","data":{"content":[{"kind":"text","data":"private output"}]}}`+"\n")
	writeScanFile(t, path, "")
	check := func(answer string) {
		t.Helper()
		thread := historyFixtureThread(t, f, "common")
		tr, err := f.st.Transcript(t.Context(), f.cfg.Collector.Roots, thread, "", 0, 0, 10)
		if err != nil || len(tr.Messages) != 2 || tr.Messages[0].Body != "repeated question" || tr.Messages[1].Body != answer {
			t.Fatalf("visible Kiro generation %+v %v", tr, err)
		}
	}
	if scan := f.scan(t); scan.Added != 2 || scan.Files != 2 {
		t.Fatalf("empty migration %+v", scan)
	}
	check("legacy reply")
	legacyBatch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(legacyBatch) != 2 {
		t.Fatalf("initial legacy batch %+v %v", legacyBatch, err)
	}
	if err := f.st.StageNativeJobs(nil, legacyBatch[:1]); err != nil {
		t.Fatal(err)
	}
	writeScanFile(t, filepath.Join(dir, "session.json"), fmt.Sprintf(`{"workspacePaths":[%q]}`, f.cwd))
	writeScanFile(t, path, `{"payload":{"type":"agent_note","content":"internal"}}`+"\n")
	f.scan(t, path)
	check("legacy reply")
	body := fmt.Sprintf(`{"id":"shared","timestamp":%d,"payload":{"type":"user","content":"repeated question"}}
{"id":"answer","timestamp":%d,"payload":{"type":"assistant","operationType":"Say","content":"modern reply"}}
`, f.ts, f.ts+1)
	writeScanFile(t, path, body+`{"payload":`)
	if report, err := native.Scan(t.Context(), f.st, f.cfg, []string{path}); err != nil || report.Errors != 1 || report.Added != 0 {
		t.Fatalf("partial migration %+v %v", report, err)
	}
	check("legacy reply")
	writeScanFile(t, path, body)
	f.scan(t, path)
	check("modern reply")
	if batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0); err != nil || len(batch) != 1 || batch[0].Body != "modern reply" {
		t.Fatalf("migration requeued legacy prompt %+v %v", batch, err)
	}
	if scan := f.scan(t); scan.Added != 0 {
		t.Fatal(scan)
	}
	writeScanFile(t, path, "")
	f.scan(t, path)
	check("legacy reply")
	if batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0); err != nil || len(batch) != 1 || batch[0].Body != "legacy reply" {
		t.Fatalf("fallback claim %+v %v", batch, err)
	}
}
