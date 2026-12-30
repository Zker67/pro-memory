package native_test

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestKiroV3ScanChildAssignmentAndRename(t *testing.T) {
	f := newScanFixture(t)
	f.root = filepath.Join(filepath.Dir(f.home), ".kiro")
	f.cfg.Collector.Roots = map[string]string{"kiro": f.root}
	f.save(t)
	dir := filepath.Join(f.root, "sessions", "workspace", "sess_primary")
	main := filepath.Join(dir, "messages.jsonl")
	child := filepath.Join(dir, "sub-executions", "worker_1.jsonl")
	side := filepath.Join(dir, "session.json")
	writeScanFile(t, side, fmt.Sprintf(`{"title":"Primary thread","modelId":"model-v3","workspacePaths":[%q]}`, f.cwd))
	mainBody := fmt.Sprintf(`{"id":"u","timestamp":%d,"payload":{"type":"user","content":"inspect question"}}
{"id":"other","timestamp":%d,"payload":{"type":"sub_agent_start","subSessionId":"other","explanation":"unrelated","prompt":"ignore"}}
{"id":"dispatch","timestamp":%d,"payload":{"type":"sub_agent_start","subSessionId":"worker_1","explanation":"Inspect file","prompt":"read one file"}}
{"id":"end","timestamp":%d,"payload":{"type":"sub_agent_complete","subSessionId":"worker_1","response":"never repeat the tool response"}}
{"id":"a","timestamp":%d,"payload":{"type":"assistant","operationType":"Say","content":"final answer"}}
`, f.ts, f.ts+1, f.ts+2, f.ts+4, f.ts+5)
	writeScanFile(t, main, mainBody)
	writeScanFile(t, child, fmt.Sprintf(`{"id":"w","timestamp":%d,"payload":{"type":"assistant","operationType":"Say","content":"child answer"}}
`, f.ts+3))
	if scan := f.scan(t); scan.Added != 4 {
		t.Fatalf("first scan: %+v", scan)
	}
	if scan := f.scan(t, main, child, child); scan.Added != 0 {
		t.Fatalf("notification replay: %+v", scan)
	}
	if scan := f.scan(t); scan.Added != 0 {
		t.Fatalf("sweep replay: %+v", scan)
	}
	parent := historyFixtureThread(t, f, "sess_primary")
	worker := historyFixtureThread(t, f, "worker_1")
	links, err := f.st.HistoryRelations(t.Context(), f.cfg.Collector.Roots, worker)
	if err != nil || len(links) != 1 || !links[0].Parent || links[0].Session != parent.Session || links[0].Kind != "subagent" {
		t.Fatalf("Kiro parent link: %+v %v", links, err)
	}
	if resolved, err := f.st.ResolveHistoryRelation(t.Context(), f.cfg.Collector.Roots, worker, links[0]); err != nil || resolved.Session != parent.Session {
		t.Fatalf("Kiro navigation: %+v %v", resolved, err)
	}
	if parent.Title != "Primary thread" || parent.Count != 2 || parent.Model != "model-v3" ||
		worker.Title != "Inspect file" || worker.Count != 2 || worker.Model != parent.Model || worker.Project != parent.Project {
		t.Fatalf("metadata parent=%+v worker=%+v", parent, worker)
	}
	tr, err := f.st.Transcript(t.Context(), f.cfg.Collector.Roots, worker, "", 0, 0, 10)
	if err != nil || len(tr.Messages) != 2 || tr.Messages[0].Body != "read one file" || tr.Messages[1].Body != "child answer" {
		t.Fatalf("dispatch %+v %v", tr, err)
	}
	for _, msg := range tr.Messages {
		if !msg.Subagent || msg.Owner != parent.Session || msg.Status != "history" {
			t.Fatalf("subagent: %+v", msg)
		}
	}
	questions, err := f.st.PromptTranscript(t.Context(), f.cfg.Collector.Roots, worker, "", 0, 0, 10)
	if err != nil || questions.Total != 0 {
		t.Fatalf("subagent reported as human: %+v %v", questions, err)
	}
	writeScanFile(t, side, fmt.Sprintf(`{"title":"Renamed primary thread","modelId":"model-updated","workspacePaths":[%q]}`, f.cwd))
	if scan := f.scan(t, side); scan.Added != 0 {
		t.Fatalf("metadata created turns: %+v", scan)
	}
	if after := historyFixtureThread(t, f, "sess_primary"); after.Title != "Renamed primary thread" || after.Model != "model-updated" {
		t.Fatalf("sidecar update %+v", after)
	}
	if after := historyFixtureThread(t, f, "worker_1"); after.Title != "Inspect file" || after.Model != "model-updated" {
		t.Fatalf("child sidecar update %+v", after)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(batch) != 2 || batch[0].Body != "inspect question" || batch[1].Body != "final answer" {
		t.Fatalf("unexpected consolidation input: %+v %v", batch, err)
	}
}
