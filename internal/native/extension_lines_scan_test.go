package native_test

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"path/filepath"
	"testing"
)

// Exercise the scanner, persistent identities and handoff, not just the decoders.
func TestLineSourceHandoffAfterRestart(t *testing.T) {
	f := newScanFixture(t)
	roots := map[string]string{}
	heads := map[string]string{}
	tails := map[string]string{}
	var changed []string
	for _, host := range []string{"pi", "omp", "workbuddy", "deepseek_harness"} {
		root := filepath.Join(filepath.Dir(f.root), host)
		roots[host] = root
		path := filepath.Join(root, "session.v4.jsonl")
		changed = append(changed, path)
		switch host {
		case "pi", "omp":
			heads[path] = fmt.Sprintf(`{"type":"session","id":"common","version":3,"cwd":%q}
{"type":"message","id":"same","parentId":null,"timestamp":%d,"message":{"role":"user","content":"same question"}}
`, f.cwd, f.ts)
			tails[path] = fmt.Sprintf(`{"type":"message","id":"reply","parentId":"same","timestamp":%d,"message":{"role":"assistant","content":"same answer"}}
`, f.ts+1)
		case "workbuddy":
			heads[path] = fmt.Sprintf(`{"type":"message","role":"user","id":"same","sessionId":"common","timestamp":%d,"cwd":%q,"content":"same question"}
`, f.ts, f.cwd)
			tails[path] = fmt.Sprintf(`{"type":"message","role":"assistant","id":"reply","sessionId":"common","timestamp":%d,"content":"same answer"}
`, f.ts+1)
		case "deepseek_harness":
			heads[path] = fmt.Sprintf(`{"type":"session","version":4,"id":"common","cwd":%q}
{"type":"user/message","data":{"id":"same","source":{"kind":"user"},"content":"same question"},"time":%d,"seq":0}
`, f.cwd, f.ts)
			tails[path] = fmt.Sprintf(`{"type":"assistant/message","data":{"message":{"id":"reply","content":"same answer"}},"time":%d,"seq":1}
`, f.ts+1)
		}
		writeScanFile(t, path, heads[path]+tails[path][:12])
	}
	f.cfg.Collector.Roots = roots
	f.save(t)
	if r := f.scan(t, changed...); r.Added != 4 {
		t.Fatalf("partial rows: %+v", r)
	}
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.st = f.open(t)
	for _, path := range changed {
		writeScanFile(t, path, heads[path]+tails[path])
	}
	if r := f.scan(t); r.Added != 4 {
		t.Fatalf("missing restart tail: %+v", r)
	}
	batch, err := f.st.NativeBatch(roots, 20, 0)
	if err != nil || len(batch) != 8 {
		t.Fatalf("handoff count %d, error %v", len(batch), err)
	}
	seen := map[string]bool{}
	for i, m := range batch {
		id := m.Host + "/" + m.Role
		if seen[id] || m.CWD != f.cwd || m.Session != "common" || m.Body != "same question" && m.Body != "same answer" {
			t.Fatalf("wrong turn %v", m)
		}
		seen[id] = true
		batch[i].Status = "filtered"
	}
	if err := f.st.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	z := gzip.NewWriter(&archive)
	omp := filepath.Join(roots["omp"], "session.v4.jsonl")
	if _, err := z.Write([]byte(heads[omp] + tails[omp])); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	writeScanFile(t, omp+".gz", archive.String())
	if r := f.scan(t, append(changed, omp+".gz")...); r.Added != 0 {
		t.Fatalf("mirrored archive duplicated rows: %+v", r)
	}
	if r := f.scan(t); r.Added != 0 || r.Changed != 0 {
		t.Fatalf("unchanged scan: %+v", r)
	}
	if n, err := f.st.NativePendingFor(roots); err != nil || n != 0 {
		t.Fatalf("reopened %d handed-off turns: %v", n, err)
	}
}
