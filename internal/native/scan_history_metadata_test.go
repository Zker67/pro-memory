package native_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/klauspost/compress/zstd"
)

func historyFixtureDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func historyFixtureExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func historyFixtureThread(t *testing.T, f *scanFixture, id string) store.HistoryThread {
	t.Helper()
	page, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, thread := range page.Threads {
		if thread.Session == id {
			return thread
		}
	}
	t.Fatalf("missing thread %q", id)
	return store.HistoryThread{}
}

func TestCodexMetadataOnlyRenamePreservesTurnsAndFlags(t *testing.T) {
	f := newScanFixture(t)
	log := f.head("one") + turn("u", "user", "actual question", f.ts) + turn("a", "assistant", "actual answer", f.ts+1)
	writeScanFile(t, f.path, log)
	db := historyFixtureDB(t, filepath.Join(f.root, "state_5.sqlite"))
	historyFixtureExec(t, db, `PRAGMA journal_mode=WAL; CREATE TABLE threads(id TEXT PRIMARY KEY,name TEXT,title TEXT,model TEXT,git_branch TEXT,tokens_used INTEGER,source TEXT);
INSERT INTO threads VALUES('one','手动标题','机器标题','gpt-test','feature/中文',12000,'cli'),('unseen','should not leak',null,null,null,null,null)`)
	writeScanFile(t, filepath.Join(f.root, "session_index.jsonl"), "{\"id\":\"one\",\"thread_name\":\"index title\"}\n")
	if r := f.scan(t); r.Added != 2 || r.Files != 1 {
		t.Fatalf("sidecars counted as transcripts: %+v", r)
	}
	first := historyFixtureThread(t, f, "one")
	if first.Title != "手动标题" || first.Model != "gpt-test" || first.GitBranch != "feature/中文" || first.Tokens != 12000 || first.Source != "cli" {
		t.Fatalf("native fields: %+v", first)
	}
	if err := f.st.SetHistoryFlags(t.Context(), f.cfg.Collector.Roots, first, true, true); err != nil {
		t.Fatal(err)
	}
	before := f.check(t, "actual question", "actual answer")
	internal := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	var revision, n int
	if err := internal.QueryRow("SELECT revision,(SELECT count(*) FROM history_metadata) FROM native_files WHERE relative_path<>''").Scan(&revision, &n); err != nil || n != 1 {
		t.Fatalf("unexpected index-only session %d, %v", n, err)
	}
	historyFixtureExec(t, db, "UPDATE threads SET name=?,tokens_used=tokens_used+10 WHERE id='one'", "会话已改名")
	r, err := native.ScanSource(t.Context(), f.st, f.cfg, "codex")
	if err != nil || r.Skipped != 1 || r.Added != 0 || r.Changed != 0 || r.Errors != 0 {
		t.Fatalf("rename replayed transcript: %+v %v", r, err)
	}
	after := historyFixtureThread(t, f, "one")
	if after.Title != "会话已改名" || after.Tokens != 12010 || !after.Favorite || !after.Pinned {
		t.Fatalf("metadata refresh: %+v", after)
	}
	if err := internal.QueryRow("SELECT revision FROM native_files WHERE relative_path<>''").Scan(&n); err != nil || n != revision {
		t.Fatal("rename touched checkpoint", n, revision, err)
	}
	for i, m := range f.check(t, "actual question", "actual answer") {
		if m.UID != before[i].UID || m.Revision != before[i].Revision || m.ID != before[i].ID {
			t.Fatal("rename rewrote queued turns")
		}
	}
}

func TestCodexMetadataScopeAndSafeIndex(t *testing.T) {
	f := newScanFixture(t)
	index := filepath.Join(f.root, "session_index.jsonl")
	writeScanFile(t, index, `{"id":"one","thread_name":"Old name"}
{"id":"one","thread_name":"New name"}
{"id":"one","thread_name":"partial"}`)
	writeScanFile(t, f.path, f.head("one")+turn("u", "user", "fallback", f.ts))
	db := historyFixtureDB(t, filepath.Join(f.root, "state_5.sqlite"))
	historyFixtureExec(t, db, `CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,model TEXT,source TEXT);
INSERT INTO threads VALUES('one','Generated','hidden model','cli'),('two','# AGENTS.md instructions for hidden','safe','cli'),('three','private task template','safe','{"subagent":{"thread_spawn":{"parent_thread_id":"parent"}}}'),('four','token=verysecretvalue','safe','cli')`)
	f.cfg.Collector.Roots["codex"] = filepath.Dir(f.path)
	f.save(t)
	f.scan(t)
	if got := historyFixtureThread(t, f, "one"); got.Title != "fallback" || got.Model != "" {
		t.Fatalf("narrow directory picked up parent: %+v", got)
	}
	f.cfg.Collector.Roots["codex"] = f.root
	f.save(t)
	for _, id := range []string{"two", "three", "four"} {
		writeScanFile(t, filepath.Join(filepath.Dir(f.path), id+".jsonl"), f.head(id)+turn("u", "user", "fallback "+id, f.ts))
	}
	f.scan(t)
	if got := historyFixtureThread(t, f, "one"); got.Title != "New name" || got.Model != "hidden model" {
		t.Fatalf("index priority: %+v", got)
	}
	if got := historyFixtureThread(t, f, "two"); got.Title != "fallback two" {
		t.Fatalf("injection retained: %+v", got)
	}
	if got := historyFixtureThread(t, f, "three"); got.Title != "fallback three" || got.Source != "subagent" {
		t.Fatalf("worker prompt used as title: %+v", got)
	}
	if got := historyFixtureThread(t, f, "four"); strings.Contains(got.Title, "verysecretvalue") {
		t.Fatal("secret retained in title")
	}
	writeScanFile(t, index, `{"id":"one","thread_name":"Refreshed in native client"}
`)
	if r := f.scan(t, index); r.Added != 0 || r.Changed != 0 || r.Skipped != 4 {
		t.Fatalf("index change replayed turns: %+v", r)
	}
	if got := historyFixtureThread(t, f, "one"); got.Title != "Refreshed in native client" {
		t.Fatalf("new index title not visible: %+v", got)
	}
}

func TestCodexMetadataCheckpointBackfillAndAbsoluteTokens(t *testing.T) {
	f := newScanFixture(t)
	log := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"one","git":{"branch":"topic/old"},"cwd":%q,"source":"cli"}}
{"type":"turn_context","payload":{"model":"native-model"}}
`, f.cwd) + turn("u", "user", "question", f.ts)
	usage := func(n int) string {
		return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},"last_token_usage":{"total_tokens":11}}}}
`, n)
	}
	log += usage(112) + `{"type":"response_item","payload":{"type":"function_call_output","output":"` + strings.Repeat("x", 400<<10) + "\"}}\n" + usage(200)
	writeScanFile(t, f.path, log)
	f.scan(t)
	first := historyFixtureThread(t, f, "one")
	if first.Tokens != 200 || first.Model != "native-model" || first.GitBranch != "topic/old" || first.Source != "cli" {
		t.Fatalf("inline metadata: %+v", first)
	}
	db := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	historyFixtureExec(t, db, `DELETE FROM history_metadata;DELETE FROM watermarks WHERE source LIKE 'history_metadata_%'`)
	if r := f.scan(t); r.Skipped != 1 || r.Changed != 0 || r.Added != 0 {
		t.Fatalf("old checkpoint replayed %+v", r)
	}
	if got := historyFixtureThread(t, f, "one"); got != first {
		t.Fatalf("old metadata backfill: %+v, want %+v", got, first)
	}
	writeScanFile(t, f.path, log+usage(500))
	if r := f.scan(t, f.path); r.Added != 0 {
		t.Fatalf("token event added turn: %+v", r)
	}
	if got := historyFixtureThread(t, f, "one"); got.Tokens != 500 || got.Model != first.Model || got.GitBranch != first.GitBranch {
		t.Fatalf("incomplete incremental metadata: %+v", got)
	}
	f.check(t, "question")
}

func TestClaudeAndGeminiMetadataRename(t *testing.T) {
	f := newScanFixture(t)
	base := filepath.Dir(f.root)
	claude, gemini := filepath.Join(base, ".claude"), filepath.Join(base, ".gemini")
	f.cfg.Collector.Roots = map[string]string{"claude": claude, "gemini": gemini}
	f.save(t)
	cli := filepath.Join(claude, "projects", "project", "one.jsonl")
	journal := filepath.Join(gemini, "tmp", "p", "chats", "session-two.jsonl")
	log := fmt.Sprintf(`{"sessionId":"one","type":"user","cwd":%q,"gitBranch":"feat/a","uuid":"u","timestamp":%d,"message":{"content":"question"}}
{"sessionId":"one","type":"assistant","uuid":"a","timestamp":%d,"message":{"content":"answer","model":"claude-model"}}
{"sessionId":"one","type":"custom-title","customTitle":"New session"}
{"sessionId":"one","type":"ai-title","aiTitle":"Generated title"}
`, f.cwd, f.ts, f.ts+1)
	writeScanFile(t, cli, log)
	gem := fmt.Sprintf(`{"$set":{"sessionId":"two","summary":"Gemini summary","cwd":%q}}
{"type":"user","id":"u","content":"question","timestamp":%d}
{"type":"gemini","id":"a","model":"gemini-model","content":"answer","timestamp":%d}
`, f.cwd, f.ts, f.ts+1)
	writeScanFile(t, journal, gem)
	if r := f.scan(t); r.Added != 4 {
		t.Fatal(r)
	}
	if got := historyFixtureThread(t, f, "one"); got.Title != "Generated title" || got.Model != "claude-model" || got.GitBranch != "feat/a" {
		t.Fatalf("claude title %+v", got)
	}
	if got := historyFixtureThread(t, f, "two"); got.Title != "Gemini summary" || got.Model != "gemini-model" {
		t.Fatalf("gemini title %+v", got)
	}
	log += `{"sessionId":"one","type":"custom-title","customTitle":"Chosen title"}
`
	writeScanFile(t, cli, log)
	writeScanFile(t, journal, gem+`{"$set":{"summary":"Changed summary"}}
`)
	if r := f.scan(t, cli, journal); r.Added != 0 {
		t.Fatal(r)
	}
	writeScanFile(t, cli, log+`{"sessionId":"one","type":"ai-title","aiTitle":"Should not replace"}
`)
	if r := f.scan(t, cli); r.Added != 0 {
		t.Fatal(r)
	}
	if got := historyFixtureThread(t, f, "one"); got.Title != "Chosen title" || got.Count != 2 {
		t.Fatalf("claude rename %+v", got)
	}
	if got := historyFixtureThread(t, f, "two"); got.Title != "Changed summary" || got.Count != 2 {
		t.Fatalf("gemini rename %+v", got)
	}
}

func TestCodexMetadataWarmSweep(t *testing.T) {
	f := newScanFixture(t)
	writeScanFile(t, f.path, f.head("one")+turn("u", "user", "actual question", f.ts))
	db := historyFixtureDB(t, filepath.Join(f.root, "state_5.sqlite"))
	historyFixtureExec(t, db, `CREATE TABLE threads(id TEXT PRIMARY KEY,name TEXT);
WITH RECURSIVE ids(v) AS (VALUES(1) UNION ALL SELECT v+1 FROM ids WHERE v<2000)
INSERT INTO threads SELECT 'other'||v,'unrelated title'||v FROM ids;
INSERT INTO threads VALUES('one','Chosen')`)
	start := time.Now()
	f.scan(t)
	cold := time.Since(start)
	start = time.Now()
	for range 5 {
		if r := f.scan(t); r.Added != 0 || r.Changed != 0 || r.Skipped != 1 {
			t.Fatal(r)
		}
	}
	t.Logf("2001-row client index, 1 transcript, cold sweep %v, average warm sweep %v", cold, time.Since(start)/5)
	if got := historyFixtureThread(t, f, "one"); got.Title != "Chosen" {
		t.Fatal(got)
	}
}
func TestCodexMetadataHeaderBeforeFirstQuestion(t *testing.T) {
	f := newScanFixture(t)
	head := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"one","git":{"branch":"topic/first"},"cwd":%q,"source":"cli"}}
{"type":"turn_context","payload":{"model":"split-model"}}
`, f.cwd)
	writeScanFile(t, filepath.Join(f.root, "session_index.jsonl"), `{"id":"one","thread_name":"Early index name"}
`)
	writeScanFile(t, f.path, head)
	if r := f.scan(t); r.Added != 0 {
		t.Fatal(r)
	}
	page, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{})
	if err != nil || page.Total != 0 {
		t.Fatalf("header alone became a conversation %v %v", page, err)
	}
	writeScanFile(t, f.path, head+turn("u", "user", "first question", f.ts))
	if r := f.scan(t, f.path); r.Added != 1 {
		t.Fatal(r)
	}
	if got := historyFixtureThread(t, f, "one"); got.Title != "Early index name" || got.Model != "split-model" || got.GitBranch != "topic/first" {
		t.Fatalf("header fields lost before first question: %+v", got)
	}
	if r := f.scan(t); r.Skipped != 1 || r.Changed != 0 || r.Added != 0 {
		t.Fatal(r)
	}
	f.check(t, "first question")
}

func TestGeminiOldSnapshotMetadata(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), ".gemini")
	f.cfg.Collector.Roots = map[string]string{"gemini": root}
	f.save(t)
	path := filepath.Join(root, "tmp", "p", "chats", "session-snapshot.json")
	log := fmt.Sprintf(`{"sessionId":"snap","messages":[{"type":"user","id":"u","content":"question","timestamp":%d},{"type":"gemini","id":"a","model":"gemini-test","content":"answer","timestamp":%d}],"summary":"After messages"}`, f.ts, f.ts+1)
	writeScanFile(t, path, log)
	f.scan(t)
	db := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	historyFixtureExec(t, db, `DELETE FROM history_metadata;DELETE FROM watermarks WHERE source LIKE 'history_metadata_%'`)
	if r := f.scan(t); r.Skipped != 1 || r.Changed != 0 || r.Added != 0 {
		t.Fatalf("metadata replayed old snapshot: %+v", r)
	}
	if got := historyFixtureThread(t, f, "snap"); got.Title != "After messages" || got.Model != "gemini-test" {
		t.Fatalf("snapshot header not restored: %+v", got)
	}
}
func TestCodexMetadataOldCompressedArchive(t *testing.T) {
	f := newScanFixture(t)
	archive := filepath.Join(f.root, "archived_sessions", "rollout-old.jsonl.zst")
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	log := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"old","cwd":%q,"git":{"branch":"topic/archive"},"source":"cli"}}
{"type":"turn_context","payload":{"model":"archive-model"}}
`, f.cwd) + turn("u", "user", "archived question", f.ts)
	data := enc.EncodeAll([]byte(log), nil)
	enc.Close()
	writeScanFile(t, archive, string(data))
	if r := f.scan(t); r.Added != 1 {
		t.Fatal(r)
	}
	db := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	historyFixtureExec(t, db, `DELETE FROM history_metadata;DELETE FROM watermarks WHERE source LIKE 'history_metadata_%'`)
	if r := f.scan(t); r.Skipped != 1 || r.Changed != 0 || r.Added != 0 {
		t.Fatalf("archive metadata replayed messages %+v", r)
	}
	if got := historyFixtureThread(t, f, "old"); got.Model != "archive-model" || got.GitBranch != "topic/archive" || got.Source != "cli" {
		t.Fatalf("archive metadata not restored: %+v", got)
	}
	f.check(t, "archived question")
}

func TestCodexMetadataSidecarRetryPreservesCheckpoint(t *testing.T) {
	f := newScanFixture(t)
	writeScanFile(t, f.path, f.head("one")+turn("u", "user", "fallback", f.ts))
	state := filepath.Join(f.root, "state_5.sqlite")
	writeScanFile(t, state, "incomplete")
	r, err := native.Scan(t.Context(), f.st, f.cfg, nil)
	if err != nil || r.Errors != 1 || r.Added != 1 {
		t.Fatalf("sidecar failure blocked good transcript: %+v %v", r, err)
	}
	if got := historyFixtureThread(t, f, "one"); got.Title != "fallback" {
		t.Fatalf("fallback title missing: %+v", got)
	}
	writeScanFile(t, state, "")
	db := historyFixtureDB(t, state)
	historyFixtureExec(t, db, `CREATE TABLE threads(id TEXT PRIMARY KEY,name TEXT);INSERT INTO threads VALUES('one','Recovered name')`)
	if r := f.scan(t); r.Skipped != 1 || r.Changed != 0 || r.Added != 0 {
		t.Fatalf("sidecar recovery replayed messages %+v", r)
	}
	if got := historyFixtureThread(t, f, "one"); got.Title != "Recovered name" {
		t.Fatalf("stale title: %+v", got)
	}
	f.check(t, "fallback")
}
