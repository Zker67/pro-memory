package doctor

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/store"
)

func coverageFixture(t *testing.T) (string, *store.Store, config.Config, *sql.DB) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Default()
	cfg.Collector.Roots = map[string]string{"codex": home, "claude": home, "cursor": home, "gemini": home}
	db, err := sql.Open("sqlite", config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return home, st, cfg, db
}

func recordSession(t *testing.T, db *sql.DB, root, host, id string, ts int64, child bool) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO native_messages(uid,root,host,session,ts,subagent,role)
		VALUES(lower(hex(randomblob(16))),?,?,?,?,?,'user')`, root, host, id, ts, child); err != nil {
		t.Fatal(err)
	}
}

func TestHostCoverage(t *testing.T) {
	for _, tc := range []struct {
		name           string
		total, matched int
		captureAge     time.Duration
		installed      bool
		status, want   string
	}{
		{"all covered", 10, 10, 0, true, "ok", "codex=10/10"},
		{"some covered", 10, 1, 0, true, "ok", "codex=1/10"},
		{"installed but silent", 10, 0, 0, true, "warn", "codex=0/10"},
		{"legacy capture does not mask a silent hook", 10, 0, time.Hour, true, "warn", "codex=0/10"},
		{"old capture does not suppress warning", 3, 0, 8 * 24 * time.Hour, true, "warn", "codex=0/3"},
		{"small sample", 2, 0, 0, true, "ok", "small sample"},
		{"no active sessions", 0, 0, 0, true, "ok", "skipped"},
		{"uninstalled host", 10, 0, 0, false, "ok", "skipped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, st, cfg, db := coverageFixture(t)
			now := time.Now()
			for i := 0; i < tc.total; i++ {
				id := fmt.Sprintf("private-id-%d", i)
				recordSession(t, db, home, "codex", id, now.Unix(), false)
				if i < tc.matched {
					if _, err := st.CheckAndMarkPrompt(id, "hash"); err != nil {
						t.Fatal(err)
					}
				}
			}
			for i := 0; i < 5; i++ {
				recordSession(t, db, home, "grok-bot", fmt.Sprintf("external-%d", i), now.Unix(), false)
				recordSession(t, db, home, "codex", fmt.Sprintf("child-%d", i), now.Unix(), true)
				recordSession(t, db, home, "cursor", fmt.Sprintf("uninstalled-%d", i), now.Unix(), false)
			}
			if tc.captureAge > 0 {
				if err := st.EnqueueCapture(store.QueuedEvent{Host: "codex", SessionID: "another-id", Text: "private text", CreatedAt: now.Add(-tc.captureAge).Unix()}); err != nil {
					t.Fatal(err)
				}
			}
			hosts := []hook.HostStatus{{Host: "codex", Installed: tc.installed}, {Host: "cursor"}, {Host: "grok-bot", Installed: true}}
			got := buildHostCoverageCheck(cfg, st, hosts)
			if got.Name != "host_coverage" || got.Status != tc.status || !strings.Contains(got.Detail, tc.want) || strings.Contains(got.Detail, "private") || strings.Contains(got.Detail, "grok") || strings.Contains(got.Detail, "cursor") {
				t.Fatalf("unexpected coverage: %+v", got)
			}
			if tc.status == "warn" && !strings.Contains(got.Detail, "PRO_MEMORY_HOOK_TRACE") {
				t.Fatalf("missing guidance: %+v", got)
			}
		})
	}
}

func TestDoctorAppendsHostCoverageWithoutChangingOtherChecks(t *testing.T) {
	home, st, cfg, db := coverageFixture(t)
	now := time.Now().Unix()
	recordSession(t, db, home, "claude", "a", now, false)
	for _, id := range []string{"b", "c", "d"} {
		recordSession(t, db, home, "codex", id, now, false)
	}
	if _, err := st.CheckAndMarkPrompt("a", "hash"); err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueCapture(store.QueuedEvent{Host: "claude", Text: "private text"}); err != nil {
		t.Fatal(err)
	}
	hosts := []hook.HostStatus{{Host: "claude", Installed: true}, {Host: "codex", Installed: true}}
	before, err := st.DataVersion()
	if err != nil {
		t.Fatal(err)
	}
	rep := RunWithHooks(home, cfg, hosts)
	if after, err := st.DataVersion(); err != nil || before != after {
		t.Fatalf("doctor changed state: %d -> %d (%v)", before, after, err)
	}
	last := rep.Checks[len(rep.Checks)-1]
	if last.Name != "host_coverage" || last.Status != "warn" || !strings.Contains(last.Detail, "claude=1/1, codex=0/3") {
		t.Fatalf("report: %+v", rep.Checks)
	}
	for _, check := range rep.Checks {
		if check.Name == "collector_native" && (check.Status != "warn" || !strings.Contains(check.Detail, "legacy captures awaiting review=1")) {
			t.Fatalf("unprocessed legacy capture missing from diagnostics: %+v", check)
		}
	}
	var top map[string]json.RawMessage
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &top); err != nil || len(top) != 3 || top["home_dir"] == nil || top["checks"] == nil || top["hooks"] == nil || strings.Contains(string(data), "private text") {
		t.Fatalf("unexpected report: %s", data)
	}
	for _, name := range []string{"config", "sqlite_store", "memory_hygiene", "collector_native", "sync_pipeline", "llm_consolidator", "recall_engine", "host_coverage"} {
		if strings.Count(string(data), `"name":"`+name+`"`) != 1 {
			t.Fatalf("missing or duplicated %s: %+v", name, rep.Checks)
		}
	}

	// Disabled hosts must not trigger a host_coverage warning.
	cfg.Hosts.Disabled = []string{"codex"}
	repDisabled := RunWithHooks(home, cfg, hosts)
	lastDisabled := repDisabled.Checks[len(repDisabled.Checks)-1]
	if lastDisabled.Name != "host_coverage" || lastDisabled.Status != "ok" || strings.Contains(lastDisabled.Detail, "codex=") {
		t.Fatalf("disabled codex should be excluded from host_coverage warning, got %+v", lastDisabled)
	}
}

func TestCoverageSkipsBusyDatabase(t *testing.T) {
	home, st, cfg, db := coverageFixture(t)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA journal_mode=DELETE"); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("ROLLBACK")
	started := time.Now()
	got := buildHostCoverageCheck(cfg, ro, []hook.HostStatus{{Host: "codex", Installed: true}})
	if got.Status != "ok" || !strings.Contains(got.Detail, "unavailable") || time.Since(started) > 500*time.Millisecond {
		t.Fatalf("busy database: %+v in %s", got, time.Since(started))
	}
}

func TestCoverageSkipsMissingAndIncompatibleDatabases(t *testing.T) {
	home, st, cfg, db := coverageFixture(t)
	hosts := []hook.HostStatus{{Host: "codex", Installed: true}}
	checkSkip := func(home string) {
		t.Helper()
		rep := RunWithHooks(home, cfg, hosts)
		last := rep.Checks[len(rep.Checks)-1]
		if last.Name != "host_coverage" || last.Status != "ok" || !strings.Contains(last.Detail, "skipped") {
			t.Fatalf("expected graceful skip: %+v", rep)
		}
	}
	emptyHome := filepath.Join(home, "empty")
	checkSkip(emptyHome)
	if _, err := os.Stat(emptyHome); !os.IsNotExist(err) {
		t.Fatal("doctor created an uninitialized home")
	}
	if _, err := db.Exec("DROP TABLE native_messages"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	got := buildHostCoverageCheck(cfg, st, hosts)
	if got.Status != "ok" || !strings.Contains(got.Detail, "unavailable") || time.Since(started) > 200*time.Millisecond {
		t.Fatalf("missing native schema: %+v in %s", got, time.Since(started))
	}
	checkSkip(home)
}

func TestNativeCheckNoImplicitAuthorization(t *testing.T) {
	home, st, cfg, _ := coverageFixture(t)
	cfg.Collector.Roots = nil
	if got := nativeCheck(cfg, st); got.Status != "warn" || !strings.Contains(got.Detail, "no active") {
		t.Fatalf("missing grants: %+v", got)
	}
	missing := filepath.Join(home, "missing")
	cfg.Collector.Roots = map[string]string{"codex": missing, "claude": home, "cursor": missing}
	cfg.Hosts.Disabled = []string{"cursor"}
	if got := nativeCheck(cfg, st); got.Status != "warn" || !strings.Contains(got.Detail, "last_scan=never") ||
		!strings.Contains(got.Detail, "codex=unavailable") || !strings.Contains(got.Detail, "claude=readable") ||
		!strings.Contains(got.Detail, "cursor=unavailable") || strings.Contains(got.Detail, missing) {
		t.Fatalf("unscanned grant: %+v", got)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("doctor created grant directory")
	}
	cfg.Collector.Mode = "off"
	if got := nativeCheck(cfg, st); got.Status != "ok" || !strings.Contains(got.Detail, "disabled") {
		t.Fatalf("disabled: %+v", got)
	}
}

func TestNativeCheckReportsScanAndGaps(t *testing.T) {
	home, st, cfg, _ := coverageFixture(t)
	cfg.Collector.Roots = map[string]string{"codex": home}
	now := time.Now()
	if err := st.SetWatermark("native_scan", fmt.Sprint(now.Unix())); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: "private-file", Stamp: "1"}, nil); err != nil {
		t.Fatal(err)
	}
	got := nativeCheck(cfg, st)
	if got.Status != "ok" || !strings.Contains(got.Detail, "last_scan="+now.Format(time.RFC3339)) || !strings.Contains(got.Detail, "files=1") {
		t.Fatalf("successful scan: %+v", got)
	}
	if err := st.NativeFault(t.Context(), "private-file", true); err != nil {
		t.Fatal(err)
	}
	if got := nativeCheck(cfg, st); got.Status != "warn" || !strings.Contains(got.Detail, "errors=1") || strings.Contains(got.Detail, "private") {
		t.Fatalf("failed source: %+v", got)
	}
	_, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: "private-file", Stamp: "2", Revision: 1},
		[]store.NativeMessage{{UID: "private-uid", Host: "codex", Session: "private-session", TS: now.Unix(), Status: "unassigned"}})
	if err != nil {
		t.Fatal(err)
	}
	got = nativeCheck(cfg, st)
	if got.Status != "warn" || !strings.Contains(got.Detail, "errors=0, unassigned=1") || strings.Contains(got.Detail, "private") {
		t.Fatalf("recovered but unassigned: %+v", got)
	}
}

func TestHostAdoptionUsesActiveSessionLedgers(t *testing.T) {
	home, st, cfg, db := coverageFixture(t)
	now := time.Now().Unix()
	hosts := []hook.HostStatus{{Host: "codex", Installed: true}, {Host: "cursor", Installed: true}, {Host: "gemini", Installed: true}}
	for _, id := range []string{"private-a", "private-b", "private-a", "shared"} {
		recordSession(t, db, home, "codex", id, now, false)
	}
	recordSession(t, db, home, "cursor", "private-c", now, false)
	recordSession(t, db, home, "gemini", "pending", now, false)
	recordSession(t, db, home, "claude", "shared", now, false)
	recordSession(t, db, home, "codex", "child", now, true)
	recordSession(t, db, home, "codex", "expired", now-8*86400, false)
	for _, sid := range []string{"private-a", "private-b", "private-c", "pending", "shared", "child", "expired"} {
		if err := st.RecordInjectedFactIDs(sid, []string{"mem_a", "mem_b", "mounted:repo"}); err != nil {
			t.Fatal(err)
		}
		if sid == "pending" {
			continue
		}
		used := []string{"mem_a"}
		if sid == "private-c" {
			used = nil
		}
		if _, _, err := st.RecordSessionRecallAttribution([]string{sid}, []string{"mem_a", "mem_b"}, used); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.RecordSessionRecallAttribution([]string{"private-a"}, []string{"mem_a", "mem_b"}, []string{"mem_a", "mem_b"}); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	got := buildHostCoverageCheck(cfg, ro, hosts)
	if got.Status != "ok" || !strings.Contains(got.Detail, "codex=2/2 (ambiguous IDs excluded=1)") ||
		!strings.Contains(got.Detail, "codex=3/4 (75.0%), cursor=0/2 (0.0%), gemini=n/a") ||
		strings.Contains(got.Detail, "private") || strings.Contains(got.Detail, "mem_") {
		t.Fatalf("unexpected adoption details: %+v", got)
	}
}
