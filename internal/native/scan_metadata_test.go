package native_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestGeminiLaterWorkspaceAndRewind(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), "gemini")
	f.cfg.Collector.Roots = map[string]string{"gemini": root}
	f.save(t)
	dir := filepath.Join(root, "workspace")
	path := filepath.Join(dir, "chats", "session-real.json")
	write := func(body string) {
		writeScanFile(t, path, fmt.Sprintf(`{"sessionId":"s","messages":[{"id":"q","type":"user","content":"question","timestamp":%d},{"type":"gemini","content":%q,"timestamp":%d}]}`, f.ts, body, f.ts+1))
	}
	write("a long draft")
	if r := f.scan(t); r.Added != 2 {
		t.Fatal(r)
	}
	if n, err := f.st.NativePending(); err != nil || n != 0 {
		t.Fatal("unassigned messages dispatched", n, err)
	}
	writeScanFile(t, filepath.Join(dir, ".project_root"), f.cwd)
	if r := f.scan(t); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("workspace marker alone was ignored: %+v", r)
	}
	write("final")
	if r := f.scan(t, path); r.Added != 0 {
		t.Fatal("draft counted twice", r)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(batch) != 2 || batch[1].Body != "final" || batch[1].CWD != f.cwd {
		t.Fatal("workspace or edited draft missing", err)
	}
	writeScanFile(t, path, `{"sessionId":"s","messages":[]}`)
	f.scan(t, path)
	if n, err := f.st.NativePending(); err != nil || n != 0 {
		t.Fatal("rewound messages still pending", n, err)
	}
}

func TestScanHarnessSuccessorRemoved(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"deepseek_harness": f.root}
	f.save(t)
	for _, v := range []int{3, 4} {
		path := filepath.Join(f.root, fmt.Sprintf("session.v%d.jsonl", v))
		header := fmt.Sprintf(`{"type":"session","version":%d,"id":"s","cwd":%q}`, v, f.cwd)
		body := fmt.Sprintf(`{"type":"user/message","seq":0,"time":%d,"data":{"id":"u%d","content":"text %d"}}`, f.ts, v, v)
		writeScanFile(t, path, header+"\n"+body+"\n")
	}
	if r := f.scan(t); r.Added != 1 || r.Files != 2 {
		t.Fatal("only latest generation is active", r)
	}
	if r := f.scan(t); r.Skipped != 2 {
		t.Fatal("unchanged generations reparsed", r)
	}
	if err := os.Remove(filepath.Join(f.root, "session.v4.jsonl")); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Added != 1 || r.Files != 1 {
		t.Fatal("unchanged predecessor stayed superseded", r)
	}
	if r := f.scan(t); r.Skipped != 1 || r.Added != 0 {
		t.Fatal("restored predecessor duplicated", r)
	}
}

func TestScanKiroWorkspaceEventRechecksAssignedTurns(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"kiro": f.root}
	f.save(t)
	path := filepath.Join(f.root, "id.jsonl")
	meta := filepath.Join(f.root, "id.json")
	body := fmt.Sprintf(`{"kind":"Prompt","data":{"meta":{"timestamp":%d},"content":[{"kind":"text","data":"question"}]}}`, f.ts)
	writeScanFile(t, path, body+"\n")
	if r := f.scan(t); r.Added != 1 {
		t.Fatal(r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatal("missing project treated as pending", n, err)
	}
	writeScanFile(t, meta, fmt.Sprintf(`{"cwd":%q}`, f.cwd))
	if r := f.scan(t, meta, meta); r.Changed != 1 || r.Added != 0 {
		t.Fatal("sidecar change missed or duplicated an unchanged log", r)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 20, 0)
	if err != nil || len(batch) != 1 || batch[0].CWD != f.cwd || batch[0].Body != "question" {
		t.Fatal("workspace resolution did not refresh earlier turns", err)
	}
}
