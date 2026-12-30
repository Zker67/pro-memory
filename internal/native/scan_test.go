package native_test

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
	"github.com/Zker67/pro-memory/internal/testutil"
)

type scanFixture struct {
	home, root, path, cwd string
	ts                    int64
	cfg                   config.Config
	st                    *store.Store
}

func newScanFixture(t *testing.T) *scanFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &scanFixture{
		home: filepath.Join(base, "memory"),
		root: filepath.Join(base, ".codex"),
		cwd:  testutil.ProjectDir(t, filepath.Join(base, "sample-app")),
		ts:   time.Now().Unix() - 120,
		cfg:  config.Default(),
	}
	f.path = filepath.Join(f.root, "sessions", "rollout-demo.jsonl")
	if err := os.MkdirAll(filepath.Dir(f.path), 0700); err != nil {
		t.Fatal(err)
	}
	f.cfg.Service.Enabled = true
	f.cfg.Collector.Mode = "native"
	f.cfg.Collector.History = true
	f.cfg.Collector.SkipSubagents = true
	f.cfg.Collector.Roots = map[string]string{"codex": f.root}
	f.save(t)
	f.st = f.open(t)
	return f
}

func (f *scanFixture) save(t *testing.T) {
	t.Helper()
	if err := config.Save(f.home, f.cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(f.home)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg
}

func (f *scanFixture) open(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(f.home, filepath.Join(f.home, "native.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	return st
}

func (f *scanFixture) head(id string) string {
	return fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q}}\n", id, f.cwd)
}

func turn(id, role, body string, ts int64) string {
	return fmt.Sprintf("{\"type\":\"response_item\",\"timestamp\":%d,\"payload\":{\"type\":\"message\",\"role\":%q,\"id\":%q,\"content\":%q}}\n", ts, role, id, body)
}

func writeScanFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *scanFixture) scan(t *testing.T, paths ...string) native.Report {
	t.Helper()
	r, err := native.Scan(t.Context(), f.st, f.cfg, paths)
	if err != nil || r.Errors != 0 {
		t.Fatalf("scan failed: %+v, %v", r, err)
	}
	return r
}

func (f *scanFixture) check(t *testing.T, want ...string) []store.NativeMessage {
	t.Helper()
	batch, err := f.st.NativeBatch(map[string]string{"codex": f.root}, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range batch {
		got = append(got, m.Body)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pending %q, want %q", got, want)
	}
	return batch
}

func TestScanConcurrentSweepAndNotification(t *testing.T) {
	f := newScanFixture(t)
	file := f.head("one") + turn("u", "user", "<pro-memory-context>private</pro-memory-context>继续", f.ts)
	answer := turn("a", "assistant", "done token=verysecretvalue", f.ts+1)
	writeScanFile(t, f.path, file+answer[:12])
	if r := f.scan(t, f.path, f.path); r.Added != 1 {
		t.Fatalf("partial line committed: %+v", r)
	}
	f.check(t, "继续")
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.st = f.open(t)
	watcher := f.open(t)
	file += answer + turn("u2", "user", "继续", f.ts+2)
	writeScanFile(t, f.path, file)
	type result struct {
		report native.Report
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	run := func(st *store.Store, paths []string) {
		<-start
		report, err := native.Scan(t.Context(), st, f.cfg, paths)
		results <- result{report, err}
	}
	go run(f.st, nil)
	go run(watcher, []string{f.path, f.path})
	close(start)
	added := 0
	for range 2 {
		got := <-results
		if got.err != nil || got.report.Errors != 0 {
			t.Errorf("concurrent scan: %+v %v", got.report, got.err)
		}
		added += got.report.Added
	}
	if added != 2 {
		t.Fatalf("added %d messages, want 2", added)
	}
	batch := f.check(t, "继续", "done token=[REDACTED]", "继续")
	if batch[0].Role != "user" || batch[1].Role != "assistant" || batch[1].Session != "one" || batch[1].CWD != f.cwd {
		t.Fatalf("lost context: %+v", batch)
	}
	if at, ok := syncer.LastActivityTime(f.home); !ok || at.Unix() != f.ts+2 {
		t.Fatalf("scan time substituted for message activity: %v", at)
	}
	if r := f.scan(t); r.Added != 0 || r.Changed != 0 || r.Skipped != 1 {
		t.Fatalf("unchanged log reparsed: %+v", r)
	}
	if r := f.scan(t, f.path); r.Added != 0 || r.Changed != 0 || r.Skipped != 1 {
		t.Fatalf("duplicate notification: %+v", r)
	}
	for i := range batch {
		batch[i].Status = "filtered"
	}
	if err := f.st.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	archived := filepath.Join(f.root, "archived_sessions", "rollout-old.jsonl")
	writeScanFile(t, archived, file)
	if r := f.scan(t); r.Added != 0 {
		t.Fatalf("archive duplicated records: %+v", r)
	}
	f.check(t)
}

func TestScanRotationAndRecovery(t *testing.T) {
	f := newScanFixture(t)
	first := f.head("one") + turn("u", "user", "one", f.ts)
	writeScanFile(t, f.path, first)
	f.scan(t)
	second := f.head("two") + turn("u", "user", "two", f.ts+1)
	writeScanFile(t, f.path, second)
	f.scan(t, f.path)
	writeScanFile(t, f.path, second+"{invalid secret\n")
	if r, err := native.Scan(t.Context(), f.st, f.cfg, nil); err != nil || r.Errors != 1 {
		t.Fatalf("invalid log missing gap: %+v %v", r, err)
	}
	h, err := f.st.NativeHealth()
	if err != nil || h.Errors != 1 {
		t.Fatalf("gap not persisted: %+v %v", h, err)
	}
	f.check(t, "one", "two")
	// Exercise a JSONL record that crosses the scanner's normal read window.
	large := "{\"type\":\"response_item\",\"payload\":{\"type\":\"function_call_output\",\"output\":\"" + strings.Repeat("z", 1100000) + "\"}}\n"
	writeScanFile(t, f.path, second+large+turn("a", "assistant", "fixed", f.ts+2))
	f.scan(t)
	f.check(t, "one", "two", "fixed")
	h, err = f.st.NativeHealth()
	if err != nil || h.Errors != 0 {
		t.Fatalf("gap not cleared: %+v %v", h, err)
	}
	writeScanFile(t, f.path, f.head("three")+turn("u", "user", "new", f.ts+3))
	f.scan(t)
	f.check(t, "one", "two", "fixed", "new")
}

func TestScanGrantsAndSourceBoundaries(t *testing.T) {
	f := newScanFixture(t)
	outside := filepath.Join(filepath.Dir(f.root), "other", "rollout-private.jsonl")
	hidden := filepath.Join(f.root, "history.jsonl")
	for _, p := range []string{outside, hidden} {
		writeScanFile(t, p, f.head("private")+turn("u", "user", "outside sessions", f.ts))
	}
	if r := f.scan(t, outside, hidden); r.Files != 0 {
		t.Fatalf("notification traversed unauthorized paths: %+v", r)
	}
	if r := f.scan(t); r.Files != 0 {
		t.Fatalf("sweep traversed unauthorized paths: %+v", r)
	}
	stale := f.cfg
	f.cfg.Hosts.Disabled = []string{"codex"}
	f.save(t)
	log := f.head("one") + turn("u", "user", "hook disabled", f.ts)
	writeScanFile(t, f.path, log)
	if r := f.scan(t, f.path); r.Added != 1 {
		t.Fatalf("hook switch suppressed collection: %+v", r)
	}
	if r, err := native.Scan(t.Context(), f.st, stale, nil); err != nil || r.Added != 0 || r.Skipped != 1 {
		t.Fatalf("hook switch invalidated a live collector: %+v %v", r, err)
	}
	batch := f.check(t, "hook disabled")
	batch[0].Status = "filtered"
	if err := f.st.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	f.cfg.Service.Enabled = false
	f.save(t)
	writeScanFile(t, f.path, log+turn("p", "user", "during pause", f.ts+1))
	if r, err := native.Scan(t.Context(), f.st, stale, nil); err == nil || r.Added != 0 {
		t.Fatalf("stale grant accepted during service pause: %+v %v", r, err)
	}
	if r := f.scan(t); r.Files != 0 {
		t.Fatalf("disabled service scanned: %+v", r)
	}
	f.cfg.Service.Enabled = true
	f.save(t)
	if r := f.scan(t); r.Added != 1 {
		t.Fatalf("resume missed history: %+v", r)
	}
	f.check(t)
	if err := os.Remove(config.ConfigPath(f.home)); err != nil {
		t.Fatal(err)
	}
	writeScanFile(t, f.path, f.head("two")+turn("u", "user", "after revoke", f.ts+1))
	if r, err := native.Scan(t.Context(), f.st, f.cfg, []string{f.path}); err == nil || r.Added != 0 {
		t.Fatalf("read after revoke: %+v %v", r, err)
	}
	sessions, err := f.st.NativeSessions(t.Context(), time.Unix(0, 0), f.cfg.Collector.ActiveRoots())
	if err != nil || !slices.Equal(sessions["codex"], []string{"one"}) {
		t.Fatalf("sessions: %+v %v", sessions, err)
	}
}

func TestScanLinkCannotEscapeRoot(t *testing.T) {
	f := newScanFixture(t)
	outside := filepath.Join(filepath.Dir(f.root), "private")
	writeScanFile(t, filepath.Join(outside, "rollout-private.jsonl"), f.head("private")+turn("u", "user", "outside sessions", f.ts))
	link := filepath.Join(filepath.Dir(f.path), "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if r := f.scan(t); r.Added != 0 {
		t.Fatalf("sweep followed link: %+v", r)
	}
	r, err := native.Scan(t.Context(), f.st, f.cfg, []string{filepath.Join(link, "rollout-private.jsonl")})
	if err != nil || r.Added != 0 {
		t.Fatalf("notification followed link: %+v %v", r, err)
	}
	f.check(t)
}

func TestScanMigrationAndEligibility(t *testing.T) {
	f := newScanFixture(t)
	if err := f.st.SetWatermark("native_cutover", fmt.Sprint(f.ts)); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"unique", "repeated", "unmatched"} {
		if err := f.st.EnqueueCapture(store.QueuedEvent{Host: "codex", SessionID: "one", Role: "user", Text: body, CreatedAt: f.ts}); err != nil {
			t.Fatal(err)
		}
	}
	writeScanFile(t, f.path, f.head("one")+turn("u", "user", "unique", f.ts)+turn("u2", "user", "repeated", f.ts-2)+turn("u3", "user", "repeated", f.ts-1)+turn("a", "assistant", "fresh", f.ts+1))
	dir := filepath.Dir(f.path)
	worker := strings.Replace(f.head("child"), "\"payload\":{", "\"payload\":{\"source\":\"subagent\",", 1)
	writeScanFile(t, filepath.Join(dir, "rollout-worker.jsonl"), worker+turn("u", "user", "subagent", f.ts+1))
	writeScanFile(t, filepath.Join(dir, "rollout-unknown.jsonl"), f.head("unknown")+strings.Replace(turn("u", "user", "unknown time", 0), "\"timestamp\":0,", "", 1))
	writeScanFile(t, filepath.Join(dir, "rollout-unassigned.jsonl"), "{\"type\":\"session_meta\",\"payload\":{\"id\":\"no-project\"}}\n"+turn("u", "user", "no project", f.ts+1))
	if r := f.scan(t); r.Added != 7 {
		t.Fatalf("history incomplete: %+v", r)
	}
	if r := f.scan(t); r.Added != 0 {
		t.Fatalf("migration was replayed: %+v", r)
	}
	f.check(t, "fresh")
	h, err := f.st.NativeHealth()
	if err != nil || h.Legacy != 2 || h.Unassigned != 1 || h.LastScan == 0 {
		t.Fatalf("unresolved queue or assignments: %+v %v", h, err)
	}
	if n, err := f.st.PendingCaptureCount(); err != nil || n != 3 {
		t.Fatalf("legacy queue modified: %d %v", n, err)
	}
}

func TestScanStreamingRevisionAndOwnership(t *testing.T) {
	f := newScanFixture(t)
	prefix := f.head("stream")
	writeScanFile(t, f.path, prefix+turn("a", "assistant", "partial", f.ts))
	f.scan(t)
	draft := f.check(t, "partial")
	writeScanFile(t, f.path, prefix+turn("a", "assistant", "partial reply", f.ts))
	if r := f.scan(t, f.path); r.Added != 0 {
		t.Fatalf("stream appended another turn: %+v", r)
	}
	final := f.check(t, "partial reply")
	draft[0].Status = "filtered"
	if err := f.st.StageNativeJobs(nil, draft); !errors.Is(err, store.ErrNativeConflict) {
		t.Fatalf("stale draft staged: %v", err)
	}
	final[0].Status = "filtered"
	if err := f.st.StageNativeJobs(nil, final); err != nil {
		t.Fatal(err)
	}
	writeScanFile(t, f.path, prefix+turn("a", "assistant", "partial reply corrected", f.ts))
	f.scan(t, f.path)
	f.check(t)
}

// Simulate a crash after the first short transaction. The file checkpoint
// must remain recoverable while already published UIDs remain singletons.
func TestScanRecoversCommittedPrefix(t *testing.T) {
	f := newScanFixture(t)
	var log strings.Builder
	log.WriteString(f.head("chunked"))
	var want []string
	for i := range 100 {
		body := fmt.Sprintf("keep durable record %03d", i)
		log.WriteString(turn(fmt.Sprintf("id%d", i), "user", body, f.ts+int64(i)))
		want = append(want, body)
	}
	writeScanFile(t, f.path, log.String())
	db, err := sql.Open("sqlite", filepath.Join(f.home, "native.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER interrupt BEFORE INSERT ON native_messages WHEN NEW.message_id='id70' BEGIN SELECT RAISE(ABORT,'interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	first, err := native.Scan(t.Context(), f.st, f.cfg, nil)
	if err != nil || first.Errors != 1 || first.Added < 1 || first.Added >= 70 {
		t.Fatalf("expected a partial scan, got %+v %v", first, err)
	}
	if _, err := db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.st = f.open(t)
	if retry := f.scan(t); retry.Added+first.Added != len(want) {
		t.Fatalf("lost or replayed prefix: %+v %+v", first, retry)
	}
	f.check(t, want...)
	if again := f.scan(t); again.Changed != 0 || again.Skipped != 1 {
		t.Fatalf("unexpected re-read: %+v", again)
	}
}

func TestScanHistoryWhileExtractionDisabled(t *testing.T) {
	f := newScanFixture(t)
	stale := f.cfg
	f.cfg.Collector.ExtractDisabled = []string{"codex"}
	f.save(t)
	// Even turns at or beyond the cutoff are history-only while extraction is off.
	log := f.head("read-only") + turn("u", "user", "visible history", time.Now().Unix()+2)
	writeScanFile(t, f.path, log)
	stale.Collector.Since = f.cfg.Collector.Since
	if r, err := native.Scan(t.Context(), f.st, stale, []string{f.path}); err == nil || r.Added != 0 {
		t.Fatalf("stale extraction setting accepted: %+v %v", r, err)
	}
	if r := f.scan(t, f.path); r.Added != 1 {
		t.Fatalf("missed history-only message: %+v", r)
	}
	sessions, err := f.st.NativeSessions(t.Context(), time.Unix(0, 0), f.cfg.Collector.ActiveRoots())
	if err != nil || !slices.Equal(sessions["codex"], []string{"read-only"}) {
		t.Fatalf("missing visible history: %+v %v", sessions, err)
	}
	f.check(t)
	if _, ok := syncer.LastActivityTime(f.home); ok {
		t.Fatal("history-only scan scheduled extraction")
	}
	f.cfg.Collector.ExtractDisabled = nil
	f.save(t)
	since := f.cfg.Collector.Since["codex"]
	if since <= f.ts {
		t.Fatal("missing extraction restart cutoff")
	}
	// NativeBatch also requires messages to have reached their timestamp.
	time.Sleep(time.Until(time.Unix(since, 0)))
	log += turn("late", "assistant", "arrived after restart", since-1) + turn("new", "user", "new request", since)
	writeScanFile(t, f.path, log)
	if r := f.scan(t); r.Added != 2 {
		t.Fatalf("restart lost or replayed messages: %+v", r)
	}
	f.check(t, "new request")
	if r := f.scan(t, f.path); r.Added != 0 {
		t.Fatalf("rescan duplicated messages: %+v", r)
	}
	f.check(t, "new request")
}
