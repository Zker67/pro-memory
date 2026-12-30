package native_test

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestFinchScanActiveBranchReplacesPending(t *testing.T) {
	f := newScanFixture(t)
	f.root = filepath.Join(filepath.Dir(f.home), ".finch")
	f.cfg.Collector.Roots = map[string]string{"finch": f.root}
	f.save(t)
	path := filepath.Join(f.root, "pi", "sessions", "--sample--", "stamp_fallback.jsonl")
	body := fmt.Sprintf(`{"kind":"header","id":"main","cwd":%q}
{"kind":"entry","type":"message","id":"u","timestamp":%d,"message":{"role":"user","content":"question"}}
{"kind":"entry","type":"message","id":"a","parentId":"u","timestamp":%d,"message":{"role":"assistant","content":"original answer","model":"old","usage":{"totalTokens":100}}}
{"kind":"value","op":"set","key":"main","namespace":"pi.branch.tip","value":"a"}
`, f.cwd, f.ts*1000, (f.ts+1)*1000)
	writeScanFile(t, path, body)
	if scan := f.scan(t); scan.Added != 2 {
		t.Fatalf("first branch: %+v", scan)
	}
	body += fmt.Sprintf(`[{"kind":"entry","type":"message","id":"b","parentId":"u","timestamp":%d,"message":{"role":"assistant","content":"revised answer","model":"new","usage":{"totalTokens":64}}},{"kind":"value","op":"set","key":"main","namespace":"pi.branch.tip","value":"b"}]
`, (f.ts+2)*1000)
	writeScanFile(t, path, body)
	if scan := f.scan(t, path, path); scan.Added != 1 {
		t.Fatalf("regeneration: %+v", scan)
	}
	if scan := f.scan(t); scan.Added != 0 {
		t.Fatalf("sweep replay: %+v", scan)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(batch) != 2 || batch[0].Body != "question" || batch[1].Body != "revised answer" {
		t.Fatalf("pending old branch: %+v %v", batch, err)
	}
	if thread := historyFixtureThread(t, f, "main"); thread.Model != "new" || thread.Tokens != 64 {
		t.Fatalf("stale branch metadata: %+v", thread)
	}
}

func TestFinchChildBeforeAndAfterForkCommit(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.home), ".finch")
	f.cfg.Collector.Roots = map[string]string{"finch": root}
	f.save(t)
	dir := filepath.Join(root, "pi", "sessions", "sample")
	parent := filepath.Join(dir, "time_parent.jsonl")
	child := filepath.Join(dir, "time_child.jsonl")
	prefix := fmt.Sprintf(`{"kind":"entry","type":"message","id":"u","timestamp":%d,"message":{"role":"user","content":"copied question"}}
{"kind":"entry","type":"message","id":"a","parentId":"u","timestamp":%d,"message":{"role":"assistant","content":"copied answer"}}
`, f.ts*1000, (f.ts+1)*1000)
	writeScanFile(t, parent, fmt.Sprintf(`{"kind":"header","id":"parent","cwd":%q}
`, f.cwd)+prefix)
	body := fmt.Sprintf(`{"kind":"header","id":"child","parentSessionId":"parent","cwd":%q}
`, f.cwd) + prefix + fmt.Sprintf(`{"kind":"entry","type":"message","id":"n","parentId":"a","timestamp":%d,"message":{"role":"user","content":"new child question"}}
`, (f.ts+2)*1000)
	writeScanFile(t, child, body)
	f.scan(t)
	pending, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(pending) != 2 || pending[0].Session != "parent" || pending[1].Session != "parent" {
		t.Fatalf("unconfirmed fork was extracted: %+v %v", pending, err)
	}
	childThread := historyFixtureThread(t, f, "child")
	if childThread.Count != 3 {
		t.Fatalf("incomplete child should remain readable: %+v", childThread)
	}
	body += `[{"kind":"entry","type":"custom","id":"marker","parentId":"n","customType":"finch.session_fork_committed","data":{"entryId":"a"}},{"kind":"value","op":"set","key":"main","namespace":"pi.branch.tip","value":"marker"}]
`
	writeScanFile(t, child, body)
	f.scan(t, child)
	pending, err = f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(pending) != 3 || pending[2].Session != "child" || pending[2].Body != "new child question" {
		t.Fatalf("confirmed child %+v %v", pending, err)
	}
	if th := historyFixtureThread(t, f, "child"); th.Count != 1 {
		t.Fatalf("repeated prefix %+v", th)
	}
	if err := f.st.StageNativeJobs(nil, pending); err != nil {
		t.Fatal(err)
	}
	f.scan(t, child, parent)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("repeated claim %d %v", n, err)
	}
}
