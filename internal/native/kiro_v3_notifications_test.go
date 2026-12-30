package native_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

func TestKiroV3TargetedNotifications(t *testing.T) {
	f := newScanFixture(t)
	f.root = filepath.Join(filepath.Dir(f.home), ".kiro")
	f.cfg.Collector.Roots = map[string]string{"kiro": f.root}
	f.save(t)
	dir := filepath.Join(f.root, "sessions", "project", "sess_active")
	main := filepath.Join(dir, "messages.jsonl")
	side := filepath.Join(dir, "session.json")
	const children = 12
	writeSide := func(version int) {
		writeScanFile(t, side, fmt.Sprintf(`{"workspacePaths":[%q],"modelId":"v3","lastModifiedAt":%d}`, f.cwd, version))
	}
	writeSide(1)
	body := fmt.Sprintf(`{"id":"u","timestamp":%d,"payload":{"type":"user","content":"primary"}}
`, f.ts)
	dispatch := func(i int) string {
		return fmt.Sprintf(`{"timestamp":%d,"payload":{"type":"sub_agent_start","subSessionId":"worker_%d","explanation":"Task %d","prompt":"private task %d"}}
`, f.ts+1, i, i, i)
	}
	for i := range children {
		// The last child arrives before its parent has recorded the dispatch.
		if i < children-1 {
			body += dispatch(i)
		}
		child := filepath.Join(dir, "sub-executions", fmt.Sprintf("worker_%d.jsonl", i))
		writeScanFile(t, child, fmt.Sprintf(`{"id":"a","timestamp":%d,"payload":{"type":"assistant","operationType":"Say","content":"answer %d"}}
`, f.ts+2, i))
	}
	writeScanFile(t, main, body)
	other := filepath.Join(f.root, "sessions", "another", "sess_other", "messages.jsonl")
	writeScanFile(t, filepath.Join(filepath.Dir(other), "session.json"), "{}")
	writeScanFile(t, other, `{"id":"other","payload":{"type":"user","content":"other"}}`+"\n")
	if first := f.scan(t); first.Files != children+2 || first.Added != children*2+1 {
		t.Fatalf("initial scan %+v", first)
	}
	if warm := f.scan(t); warm.Changed != 0 || warm.Skipped != children+2 {
		t.Fatalf("warm sweep %+v", warm)
	}
	body += fmt.Sprintf(`{"id":"more","timestamp":%d,"payload":{"type":"assistant","operationType":"Say","content":"ordinary reply"}}
`, f.ts+3)
	writeScanFile(t, main, body)
	writeSide(2)
	if change := f.scan(t, main, side, main); change.Files != 1 || change.Changed != 1 || change.Added != 1 {
		t.Fatalf("ordinary append touched unrelated files: %+v", change)
	}
	if warm := f.scan(t); warm.Changed != 0 || warm.Skipped != children+2 {
		t.Fatalf("children invalidated by parent timestamp: %+v", warm)
	}
	body += dispatch(children - 1)
	writeScanFile(t, main, body)
	if late := f.scan(t, main); late.Files != 2 || late.Changed != 2 || late.Added != 1 {
		t.Fatalf("late dispatch %+v", late)
	}
	if child := historyFixtureThread(t, f, "worker_11"); child.Title != "Task 11" || child.Count != 2 {
		t.Fatalf("missing task: %+v", child)
	}
	writeScanFile(t, main, body+`{"payload":`)
	if report, err := native.Scan(t.Context(), f.st, f.cfg, []string{main}); err != nil || report.Errors != 1 || report.Files != 1 {
		t.Fatalf("partial parent fanned out: %+v %v", report, err)
	}
	if child := historyFixtureThread(t, f, "worker_11"); child.Title != "Task 11" || child.Count != 2 {
		t.Fatalf("partial parent erased child: %+v", child)
	}
	writeScanFile(t, main, body)
	if recovery := f.scan(t, main); recovery.Added != 0 || recovery.Changed != 1 {
		t.Fatalf("recovery %+v", recovery)
	}
	v2 := filepath.Join(f.root, "sessions", "cli", "old")
	writeScanFile(t, v2+".json", fmt.Sprintf(`{"cwd":%q}`, f.cwd))
	writeScanFile(t, v2+".jsonl", fmt.Sprintf(`{"kind":"Prompt","data":{"meta":{"timestamp":%d},"content":[{"kind":"text","data":"legacy"}]}}
`, f.ts))
	if scan := f.scan(t, v2+".json"); scan.Files != 1 || scan.Added != 1 {
		t.Fatalf("v2 routing %+v", scan)
	}
	if scan := f.scan(t, filepath.Join(dir, "tool-outputs", "other.json"), filepath.Join(filepath.Dir(f.root), "session.json")); scan.Files != 0 {
		t.Fatalf("unrelated metadata %+v", scan)
	}
}
