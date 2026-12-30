package native_test

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestPrimaryClaudeProjectScan(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), ".claude")
	f.cfg.Collector.Roots = map[string]string{"claude": root}
	f.save(t)
	file := filepath.Join(root, "projects", "example", "project.jsonl")
	head := fmt.Sprintf(`{"sessionId":"s","type":"custom-title","customTitle":"Local session (from a project)"}
{"sessionId":"s","type":"user","cwd":%q,"timestamp":%d,"message":{"content":"<relay from=\"coordinator\">private</relay>"}}
{"sessionId":"s","type":"user","timestamp":%d,"message":{"content":"<wake reason=\"webhook\"><project><message trigger=\"true\" from=\"webhook\">private</message></project></wake>"}}
`, f.cwd, f.ts, f.ts+1)
	writeScanFile(t, file, head)
	if r := f.scan(t); r.Added != 0 {
		t.Fatalf("machine triggers entered the queue: %+v", r)
	}
	log := head + fmt.Sprintf(`{"sessionId":"s","type":"user","timestamp":%d,"message":{"content":"<wake reason=\"mention\"><project><message trigger=\"true\" from=\"human\">修复导出</message></project></wake>"}}
{"sessionId":"s","type":"assistant","timestamp":%d,"message":{"content":"导出已修复"}}
`, f.ts+2, f.ts+3)
	writeScanFile(t, file, log)
	if r := f.scan(t, file); r.Added != 2 {
		t.Fatalf("human turn missing: %+v", r)
	}
	if row := historyFixtureThread(t, f, "s"); row.Title != "修复导出" || row.Count != 2 {
		t.Fatalf("placeholder or machine event became a title: %+v", row)
	}
	writeScanFile(t, file, log+`{"sessionId":"s","type":"ai-title","aiTitle":"导出修复进展"}`+"\n")
	if r := f.scan(t, file); r.Added != 0 {
		t.Fatalf("title edit replayed turns: %+v", r)
	}
	if row := historyFixtureThread(t, f, "s"); row.Title != "导出修复进展" || row.Count != 2 {
		t.Fatalf("placeholder blocked a real title: %+v", row)
	}
	if queued, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0); err != nil || len(queued) != 2 || queued[0].Body != "修复导出" || queued[1].Body != "导出已修复" {
		t.Fatalf("unexpected extraction input: %+v %v", queued, err)
	}
}

func TestPrimaryClaudeProjectPreviewUpgradePreservesClaims(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), ".claude")
	f.cfg.Collector.Roots = map[string]string{"claude": root}
	f.save(t)
	file := filepath.Join(root, "projects", "example", "project.jsonl")
	const raw = `<wake reason="mention"><project><message from="human">prior</message><message trigger="true" from="human">实际问题</message></project></wake>`
	log := fmt.Sprintf(`{"sessionId":"s","type":"user","cwd":%q,"timestamp":%d,"message":{"content":[{"type":"text","text":"说明"},{"type":"text","text":%q}]}}
{"sessionId":"s","type":"assistant","timestamp":%d,"message":{"content":"原回答"}}
`, f.cwd, f.ts, raw, f.ts+1)
	writeScanFile(t, file, log)
	if got := f.scan(t); got.Added != 2 {
		t.Fatal(got)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 5, 0)
	if err != nil || len(batch) != 2 || batch[0].Body != "说明\n\n实际问题" {
		t.Fatalf("wrong input to consolidation: %+v %v", batch, err)
	}
	if err := f.st.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	db := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	var uid string
	if err := db.QueryRow(`SELECT uid FROM native_messages WHERE id=?`, batch[0].ID).Scan(&uid); err != nil || uid == "" {
		t.Fatalf("missing pre-upgrade identity: %v", err)
	}
	historyFixtureExec(t, db, `UPDATE watermarks SET cursor='ready' WHERE source LIKE 'native_user_v2_%'`)
	historyFixtureExec(t, db, `UPDATE native_messages SET body=? WHERE uid=?`, "说明\n"+raw, uid)
	if got := f.scan(t); got.Added != 0 || got.Changed != 1 {
		t.Fatalf("preview upgrade missed or duplicated rows: %+v", got)
	}
	var body, status string
	if err := db.QueryRow(`SELECT body,status FROM native_messages WHERE id=? AND uid=?`, batch[0].ID, uid).Scan(&body, &status); err != nil || body != batch[0].Body || status != "queued" {
		t.Fatalf("legacy evidence or claim not corrected: %q %s %v", body, status, err)
	}
	if after, err := f.st.NativeBatch(f.cfg.Collector.Roots, 5, 0); err != nil || len(after) != 0 {
		t.Fatalf("previously claimed message requeued: %+v %v", after, err)
	}
	if got := f.scan(t); got.Added != 0 || got.Changed != 0 {
		t.Fatalf("upgrade ran twice: %+v", got)
	}
}
