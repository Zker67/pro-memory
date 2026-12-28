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

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/store"
)

func coverageFixture(t *testing.T) (string, *store.Store, collector.WakeAdapter, *sql.DB) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	wake := collector.WakeAdapter{DBPath: filepath.Join(home, "wake.db")}
	db, err := sql.Open("sqlite", wake.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.Exec(`CREATE TABLE sessions(agent_id TEXT,native_id TEXT,updated_at INTEGER,project_path TEXT,spawned INTEGER);
		CREATE TABLE messages(id INTEGER PRIMARY KEY);`); err != nil {
		t.Fatal(err)
	}
	return home, st, wake, db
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
		{"different native ID", 10, 0, time.Hour, true, "ok", "captures=1"},
		{"old capture does not suppress warning", 3, 0, 8 * 24 * time.Hour, true, "warn", "codex=0/3"},
		{"small sample", 2, 0, 0, true, "ok", "small sample"},
		{"no active sessions", 0, 0, 0, true, "ok", "skipped"},
		{"uninstalled host", 10, 0, 0, false, "ok", "skipped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, st, wake, db := coverageFixture(t)
			now := time.Now()
			for i := 0; i < tc.total; i++ {
				id := fmt.Sprintf("private-id-%d", i)
				if _, err := db.Exec("INSERT INTO sessions VALUES ('codex',?,?,?,0)", id, now.UnixMilli(), home); err != nil {
					t.Fatal(err)
				}
				if i < tc.matched {
					if _, err := st.CheckAndMarkPrompt(id, "hash"); err != nil {
						t.Fatal(err)
					}
				}
			}
			for i := 0; i < 5; i++ {
				if _, err := db.Exec(`INSERT INTO sessions VALUES
					('grok-bot','external-'||?,?,'',0),('codex','child-'||?,?,'',1),('cursor','uninstalled-'||?,?,'',0)`,
					i, now.Unix(), i, now.Unix(), i, now.Unix()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.captureAge > 0 {
				if err := st.EnqueueCapture(store.QueuedEvent{Host: "codex", SessionID: "another-id", Text: "private text", CreatedAt: now.Add(-tc.captureAge).Unix()}); err != nil {
					t.Fatal(err)
				}
			}
			hosts := []hook.HostStatus{{Host: "codex", Installed: tc.installed}, {Host: "cursor"}, {Host: "grok-bot", Installed: true}}
			got := buildHostCoverageCheck(wake, st, hosts)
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
	home, st, wake, db := coverageFixture(t)
	now := time.Now().Unix()
	if _, err := db.Exec(`INSERT INTO sessions VALUES
		('claude-code','a',?,'',0),('codex','b',?,'',0),('codex','c',?,'',0),('codex','d',?,'',0)`, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CheckAndMarkPrompt("a", "hash"); err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueCapture(store.QueuedEvent{Host: "claude", Text: "private text"}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Collector.WakeDBPath = wake.DBPath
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
	var top map[string]json.RawMessage
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &top); err != nil || len(top) != 3 || top["home_dir"] == nil || top["checks"] == nil || top["hooks"] == nil || strings.Contains(string(data), "private text") {
		t.Fatalf("unexpected report: %s", data)
	}
	for _, name := range []string{"config", "sqlite_store", "memory_hygiene", "collector_wake", "sync_pipeline", "llm_consolidator", "recall_engine", "host_coverage"} {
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

func TestCoverageSkipsBusyMissingAndIncompatibleDatabases(t *testing.T) {
	home, st, wake, db := coverageFixture(t)
	hosts := []hook.HostStatus{{Host: "codex", Installed: true}}
	cfg := config.Default()
	cfg.Collector.WakeDBPath = wake.DBPath
	checkSkip := func() {
		t.Helper()
		rep := RunWithHooks(home, cfg, hosts)
		last := rep.Checks[len(rep.Checks)-1]
		if last.Name != "host_coverage" || last.Status != "ok" || !strings.Contains(last.Detail, "skipped") {
			t.Fatalf("expected graceful skip: %+v", rep)
		}
	}
	cfg.Collector.WakeDBPath = filepath.Join(home, "missing.db")
	checkSkip()
	if _, err := os.Stat(cfg.Collector.WakeDBPath); !os.IsNotExist(err) {
		t.Fatal("diagnostics created Wake DB")
	}
	cfg.Collector.WakeDBPath = wake.DBPath
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	locked := buildHostCoverageCheck(wake, st, hosts)
	if locked.Status != "ok" || !strings.Contains(locked.Detail, "unavailable") || time.Since(started) > 200*time.Millisecond {
		t.Fatalf("locked Wake: %+v in %s", locked, time.Since(started))
	}
	checkSkip()
	if _, err := db.Exec("ROLLBACK; DROP TABLE sessions"); err != nil {
		t.Fatal(err)
	}
	checkSkip()
	emptyHome := filepath.Join(home, "empty")
	_ = RunWithHooks(emptyHome, cfg, hosts)
	if _, err := os.Stat(emptyHome); !os.IsNotExist(err) {
		t.Fatal("doctor created an uninitialized home")
	}
}

func TestHostAdoptionUsesActiveSessionLedgers(t *testing.T) {
	home, st, wake, db := coverageFixture(t)
	now := time.Now().Unix()
	hosts := []hook.HostStatus{{Host: "codex", Installed: true}, {Host: "cursor", Installed: true}, {Host: "gemini", Installed: true}}
	if _, err := db.Exec(`INSERT INTO sessions VALUES
		('codex','private-a',?1,'',0),('codex','private-b',?1,'',0),('codex','private-a',?1,'',0),
		('cursor','private-c',?1,'',0),('gemini','pending',?1,'',0),
		('codex','shared',?1,'',0),('claude-code','shared',?1,'',0),
		('codex','child',?1,'',1),('codex','expired',?2,'',0)`, now, now-8*86400); err != nil {
		t.Fatal(err)
	}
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
	got := buildHostCoverageCheck(wake, ro, hosts)
	if got.Status != "ok" || !strings.Contains(got.Detail, "codex=3/4 (75.0%), cursor=0/2 (0.0%), gemini=n/a") ||
		strings.Contains(got.Detail, "private") || strings.Contains(got.Detail, "mem_") {
		t.Fatalf("unexpected adoption details: %+v", got)
	}
}
