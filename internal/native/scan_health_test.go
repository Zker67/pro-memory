package native_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

func (f *scanFixture) health(t *testing.T, host string) native.SourceHealth {
	t.Helper()
	h, err := native.ReadSourceHealth(f.st, host, f.cfg.Collector.Roots[host])
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestScanSourceIsScopedAndReportsNoFiles(t *testing.T) {
	f := newScanFixture(t)
	other := filepath.Join(filepath.Dir(f.root), "missing-claude")
	f.cfg.Collector.Roots["claude"] = other
	f.save(t)
	for _, host := range []string{"", "unknown", "cursor"} {
		if _, err := native.ScanSource(t.Context(), f.st, f.cfg, host); err == nil {
			t.Errorf("scanned unauthorized source %q", host)
		}
	}
	if r, err := native.ScanSource(t.Context(), f.st, f.cfg, "codex"); err != nil || r.Files != 0 || r.Errors != 0 {
		t.Fatalf("empty directory: %+v %v", r, err)
	}
	if h := f.health(t, "codex"); h.CheckedAt == 0 || h.AddedAt != 0 || h.Files != 0 || h.Errors != 0 || h.Unavailable {
		t.Fatalf("empty directory reported unhealthy: %+v", h)
	}
	if h := f.health(t, "claude"); h != (native.SourceHealth{}) {
		t.Fatalf("targeted sweep changed another host: %+v", h)
	}
	if global, err := f.st.GetWatermark("native_scan"); err != nil || global != "" {
		t.Fatalf("targeted scan advanced global watermark: %q %v", global, err)
	}
	if r, err := native.ScanSource(t.Context(), f.st, f.cfg, "claude"); err != nil || r.Errors != 1 {
		t.Fatalf("missing directory: %+v %v", r, err)
	}
	if h := f.health(t, "claude"); !h.Unavailable || h.Errors != 1 || h.CheckedAt == 0 {
		t.Fatalf("missing directory not reported: %+v", h)
	}
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if h := f.health(t, "claude"); h.Unavailable || h.Errors != 0 {
		t.Fatalf("recovered directory not reconciled: %+v", h)
	}
	writeScanFile(t, f.path, f.head("old")+turn("user", "user", "authorized without a hook", f.ts))
	stale := f.cfg
	f.cfg.Hosts.Disabled = []string{"codex"}
	f.save(t)
	if r, err := native.ScanSource(t.Context(), f.st, stale, "codex"); err != nil || r.Added != 1 || r.Errors != 0 {
		t.Fatalf("targeted collection depends on the hook: %+v %v", r, err)
	}
	delete(f.cfg.Collector.Roots, "codex")
	f.save(t)
	if r, err := native.ScanSource(t.Context(), f.st, stale, "codex"); err == nil || r.Files != 0 {
		t.Fatalf("stale grant read after revocation: %+v %v", r, err)
	}
}

func TestScanSourceHealthSurvivesReopenAndUnrelatedNotifications(t *testing.T) {
	f := newScanFixture(t)
	other := filepath.Join(filepath.Dir(f.path), "rollout-more.jsonl")
	writeScanFile(t, f.path, "{bad\n")
	writeScanFile(t, other, f.head("one")+turn("u", "user", "private body", f.ts))
	if r, err := native.Scan(t.Context(), f.st, f.cfg, nil); err != nil || r.Errors != 1 || r.Added != 1 {
		t.Fatalf("partial results: %+v %v", r, err)
	}
	first := f.health(t, "codex")
	if first.Unavailable || first.Errors != 1 || first.Files != 2 || first.AddedAt <= f.ts || first.CheckedAt < first.AddedAt {
		t.Fatalf("partial directory state: %+v", first)
	}
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.st = f.open(t)
	f.scan(t, other)
	if h := f.health(t, "codex"); h.Files != 2 || h.Errors != 1 || h.AddedAt != first.AddedAt || h.CheckedAt < first.CheckedAt {
		t.Fatalf("duplicate event overwrote scan history: %+v", h)
	}
	writeScanFile(t, f.path, f.head("two")+turn("u", "user", "second", f.ts+1))
	if r := f.scan(t, f.path); r.Added != 1 {
		t.Fatal(r)
	}
	if h := f.health(t, "codex"); h.Errors != 1 {
		t.Fatalf("event prematurely cleared source-wide failures: %+v", h)
	}
	if r := f.scan(t); r.Skipped != 2 || r.Added != 0 {
		t.Fatal(r)
	}
	if h := f.health(t, "codex"); h.Errors != 0 || h.AddedAt < first.AddedAt {
		t.Fatalf("clean rescan health: %+v", h)
	}
	if h, err := native.ReadSourceHealth(f.st, "codex", filepath.Dir(f.path)); err != nil || h.CheckedAt != 0 {
		t.Fatalf("unrelated root leaked health: %+v %v", h, err)
	}
	db, err := sql.Open("sqlite", filepath.Join(f.home, "native.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var state string
	if err := db.QueryRow("SELECT source || cursor FROM watermarks WHERE source LIKE 'native_source_%'").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(state, filepath.Base(f.root)) || strings.Contains(state, "private body") || strings.Contains(state, filepath.Base(f.path)) {
		t.Fatal("source health stores raw data")
	}
}

func TestScanInterruptedDoesNotPublishSuccess(t *testing.T) {
	f := newScanFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := native.ScanSource(ctx, f.st, f.cfg, "codex"); err == nil {
		t.Fatal("cancelled scan reported success")
	}
	if h := f.health(t, "codex"); h.CheckedAt != 0 {
		t.Fatalf("cancelled scan published state: %+v", h)
	}
}

func TestScanKnownHomesWatchOnlyTranscriptSubtrees(t *testing.T) {
	f := newScanFixture(t)
	for _, tc := range []struct{ host, home, scope string }{
		{"kimi", ".kimi-code", "sessions"},
		{"pi", ".pi", "agent/sessions"},
		{"workbuddy", ".workbuddy", "projects"},
		{"deepseek_harness", ".dsh", "sessions"},
		{"antigravity", "antigravity-cli", "brain"},
		{"antigravity", "antigravity-ide", "brain"},
		{"antigravity", "antigravity", "brain"},
	} {
		root := filepath.Join(filepath.Dir(f.root), tc.home)
		f.cfg.Collector.Roots = map[string]string{tc.host: root}
		want := filepath.Join(root, tc.scope)
		if got := native.WatchRoots(f.cfg); len(got) != 1 || got[0] != want {
			t.Errorf("%s: watch roots %q, want %q", tc.host, got, want)
		}
	}
}

func TestScanHermesWALAndWithdrawal(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"hermes": f.root}
	f.save(t)
	path := filepath.Join(f.root, "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("PRAGMA journal_mode=WAL")
	exec("PRAGMA wal_autocheckpoint=0")
	exec("CREATE TABLE sessions(id TEXT PRIMARY KEY,cwd TEXT,hidden INTEGER)")
	exec("CREATE TABLE messages(id INTEGER PRIMARY KEY,session_id TEXT,role TEXT,content TEXT,timestamp REAL)")
	exec("INSERT INTO sessions VALUES('s',?,0)", f.cwd)
	exec("INSERT INTO messages VALUES(1,'s','user','question',?)", f.ts)
	if r := f.scan(t); r.Added != 1 || r.Files != 1 {
		t.Fatal(r)
	}
	exec("INSERT INTO messages VALUES(2,'s','assistant','answer',?)", f.ts+1)
	if r := f.scan(t, path+"-wal", path, path+"-wal"); r.Added != 1 || r.Files != 1 {
		t.Fatalf("coalesced WAL event missed or duplicated rows: %+v", r)
	}
	if r := f.scan(t); r.Skipped != 1 || r.Added != 0 {
		t.Fatalf("unchanged WAL reparsed: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 2 {
		t.Fatal("visible turns not pending", n, err)
	}
	exec("UPDATE sessions SET hidden=1 WHERE id='s'")
	if r := f.scan(t); r.Changed != 1 || r.Added != 0 {
		t.Fatalf("WAL-only update missed during reconciliation: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatal("withdrawn turns remain pending", n, err)
	}
	exec("UPDATE sessions SET hidden=0 WHERE id='s'")
	if r := f.scan(t, path+"-wal"); r.Added != 0 || r.Changed != 1 {
		t.Fatalf("WAL-only update duplicated existing history: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 2 {
		t.Fatal("restored turns not pending", n, err)
	}
}
