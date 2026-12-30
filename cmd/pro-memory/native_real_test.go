package main

import (
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

// Collect a bounded sample of inactive transcripts. Only metadata is examined
// during selection. Never follow a linked directory or use a database source.
func replaySample(root string) []string {
	type entry struct {
		path string
		mod  time.Time
	}
	var files []entry
	cutoff := time.Now().Add(-time.Hour)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if strings.EqualFold(d.Name(), "subagents") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err == nil && info.Mode().IsRegular() && info.Size() >= 64<<10 && info.Size() <= 512<<10 && info.ModTime().Before(cutoff) {
			files = append(files, entry{path, info.ModTime()})
		}
		return nil
	})
	sort.SliceStable(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	var paths []string
	for _, f := range files[:min(4, len(files))] {
		paths = append(paths, f.path)
	}
	return paths
}

func replayDB(t *testing.T, home string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", config.StateDBPath(home))
	if err != nil {
		t.Fatal("temporary database unavailable")
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Replace every source-derived field in the isolated database before enabling
// even a loopback mock. One synthetic project per client and one synthetic
// session per row make every pending row independently countable.
func replaySynthetic(t *testing.T, db *sql.DB, cfg *config.Config) map[string]int {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal("sanitization transaction unavailable")
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM native_origins; DELETE FROM native_files"); err != nil {
		t.Fatal("could not clear source metadata")
	}
	want := map[string]int{}
	for host := range cfg.Collector.Roots {
		root, cwd := t.TempDir(), testutil.TempProject(t)
		cfg.Collector.Roots[host] = root
		_, err := tx.Exec(`UPDATE native_messages SET uid='sample-'||id, root=?, cwd=?, session='session-'||id,
			ts=?, revised_at=0, body='Synthetic replay marker '||id||' end.', files='[]', subagent=0,
			message_id='message-'||id, parent='', branch='', owner='' WHERE host=?`, root, cwd, time.Now().Unix()-1, host)
		if err != nil {
			t.Fatal("synthetic replacement failed")
		}
		var invalid int
		err = tx.QueryRow(`SELECT count(*) FROM native_messages WHERE host=? AND
			(root<>? OR cwd<>? OR session<>'session-'||id OR body<>'Synthetic replay marker '||id||' end.' OR
			files<>'[]' OR parent<>'' OR branch<>'' OR owner<>'' OR role NOT IN ('user','assistant'))`, host, root, cwd).Scan(&invalid)
		if err != nil || invalid != 0 {
			t.Fatal("synthetic replacement validation failed")
		}
	}
	var jobs int
	if err := tx.QueryRow("SELECT count(*) FROM sync_jobs").Scan(&jobs); err != nil || jobs != 0 {
		t.Fatal("unexpected pre-existing jobs")
	}
	rows, err := tx.Query("SELECT id FROM native_messages WHERE status='pending'")
	if err != nil {
		t.Fatal("synthetic queue unavailable")
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal("synthetic identity unavailable")
		}
		want[fmt.Sprintf("Synthetic replay marker %d end.", id)] = 0
	}
	if rows.Err() != nil || rows.Close() != nil || tx.Commit() != nil {
		t.Fatal("synthetic replacement incomplete")
	}
	return want
}

// TestNativeRealReplay runs only by explicit local opt-in. Never print source
// paths, errors, identifiers, prompts, or request/response bodies.
func TestNativeRealReplay(t *testing.T) {
	if os.Getenv("PRO_MEMORY_REAL_REPLAY") != "1" {
		t.Skip("opt-in local transcript replay")
	}
	profile, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(profile) {
		t.Fatal("profile unavailable")
	}
	home := t.TempDir()
	cfg := config.Default()
	cfg.LLM.Provider = "none"
	cfg.LLM.APIKeyEnv = ""
	cfg.Recall.Mode = "local"
	cfg.Recall.APIKeyEnv = ""
	cfg.Injection.Enabled = false
	cfg.Sync.AutoTrigger = false
	cfg.Sync.RouteFromHub = false
	cfg.Sync.CooldownSeconds = 0
	cfg.Sync.MinNewMessages = 1
	cfg.Collector.History = true
	cfg.Collector.MaxMessageAgeDays = 0
	cfg.Collector.FinalAssistantOnly = false
	var paths []string
	selected := map[string]int{}
	for _, host := range []string{"codex", "claude", "factory"} {
		folder := "sessions"
		if host == "claude" {
			folder = "projects"
		}
		root := filepath.Join(profile, "."+host, folder)
		if real, err := filepath.EvalSymlinks(root); err != nil || !strings.EqualFold(real, root) {
			continue
		}
		sample := replaySample(root)
		if len(sample) < 2 {
			continue
		}
		cfg.Collector.Roots[host] = root
		selected[host] = len(sample)
		paths = append(paths, sample...)
	}
	if len(selected) < 2 || len(paths) == 0 {
		t.Fatal("insufficient local transcript sources")
	}
	if config.Save(home, cfg) != nil {
		t.Fatal("temporary scan configuration failed")
	}
	cfg, err = config.Load(home)
	if err != nil {
		t.Fatal("temporary scan configuration unavailable")
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal("temporary store unavailable")
	}
	defer func() { _ = st.Close() }()
	var total int
	for pass := 0; pass < 3; pass++ {
		if pass == 2 {
			if st.Close() != nil {
				t.Fatal("store close failed")
			}
			st, err = store.Open(home, config.StateDBPath(home))
			if err != nil {
				t.Fatal("store restart failed")
			}
		}
		report, err := native.Scan(t.Context(), st, cfg, paths)
		t.Logf("pass=%d files=%d added=%d skipped=%d errors=%d", pass+1, report.Files, report.Added, report.Skipped, report.Errors)
		if err != nil || report.Errors != 0 || report.Files != len(paths) {
			t.Fatal("bounded native scan failed")
		}
		if pass == 0 {
			total = report.Added
		} else if report.Added != 0 {
			t.Fatal("rescan duplicated messages")
		}
	}
	db := replayDB(t, home)
	clients, accepted, stored, projects := 0, 0, 0, 0
	future := time.Now().Unix() + 300
	for host, n := range selected {
		var count, pending, sessions, missing, scratch, nonLocal, timeExcluded, children, forks int
		// The scanner only leaves empty, non-local or ephemeral CWDs unassigned.
		// Classify with path syntax alone. Never inspect these projects.
		paths, err := db.Query("SELECT cwd,count(*) FROM native_messages WHERE host=? AND status='unassigned' GROUP BY cwd", host)
		if err != nil {
			t.Fatal("unassigned counts unavailable")
		}
		for paths.Next() {
			var cwd string
			var n int
			if paths.Scan(&cwd, &n) != nil {
				t.Fatal("unassigned count error")
			}
			switch {
			case cwd == "":
				missing += n
			case !filepath.IsAbs(cwd) || strings.HasPrefix(filepath.ToSlash(cwd), "//"):
				nonLocal += n
			default:
				scratch += n
			}
		}
		if paths.Err() != nil || paths.Close() != nil {
			t.Fatal("unassigned counts incomplete")
		}
		err = db.QueryRow(`SELECT count(*),count(*) FILTER(WHERE status='pending'),
			count(DISTINCT session) FILTER(WHERE status='pending'),
			count(*) FILTER(WHERE status='history' AND (ts<=0 OR ts>?)),
			count(*) FILTER(WHERE status='history' AND ts>0 AND ts<=? AND subagent=1),
			count(*) FILTER(WHERE status='history' AND ts>0 AND ts<=? AND subagent=0 AND owner<>'' AND owner<>session)
			FROM native_messages WHERE host=?`, future, future, future, host).
			Scan(&count, &pending, &sessions, &timeExcluded, &children, &forks)
		if err != nil || count != pending+missing+scratch+nonLocal+timeExcluded+children+forks {
			t.Fatal("unclassified scan result")
		}
		t.Logf("host=%s files=%d stored=%d eligible=%d sessions=%d no_cwd=%d ephemeral_project=%d relative_or_network_cwd=%d invalid_time=%d subagent=%d shared_prefix=%d",
			host, n, count, pending, sessions, missing, scratch, nonLocal, timeExcluded, children, forks)
		if sessions >= 2 {
			clients++
		}
		if pending > 0 {
			projects++
		}
		accepted += pending
		stored += count
	}
	if clients < 2 || stored != total {
		t.Fatal("insufficient attributed sessions or scan mismatch")
	}
	want := replaySynthetic(t, db, &cfg)
	if len(want) != accepted {
		t.Fatal("synthetic queue mismatch")
	}
	var mu sync.Mutex
	requests := 0
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error("local mock read failure")
		}
		mu.Lock()
		defer mu.Unlock()
		requests++
		body := string(raw)
		for marker := range want {
			want[marker] += strings.Count(body, marker)
		}
		respondOK(w)
	}))
	defer mock.Close()
	cfg.LLM.Provider = "openai"
	cfg.LLM.Model = "synthetic"
	cfg.LLM.BaseURL = mock.URL
	cfg.LLM.APIKeyEnv = "PRO_MEMORY_REPLAY_TEST_KEY"
	t.Setenv(cfg.LLM.APIKeyEnv, "synthetic")
	if config.Save(home, cfg) != nil {
		t.Fatal("temporary mock configuration failed")
	}
	cfg, err = config.Load(home)
	if err != nil || cfg.LLM.BaseURL != mock.URL {
		t.Fatal("loopback isolation failed")
	}
	in := syncInputs{st: st, cfg: cfg, limit: accepted}
	batch, err := in.next(1, false)
	if err != nil || len(batch.jobs) != projects || batch.captures != accepted {
		t.Fatal("staging mismatch")
	}
	if st.Close() != nil || db.Close() != nil {
		t.Fatal("staged restart failed")
	}
	for pass := 1; pass <= 2; pass++ {
		if err := cmdSync(home, cfg, []string{"--no-scan", "--idle-grace=0", "--background", "--limit", strconv.Itoa(accepted)}); err != nil {
			t.Fatal("mock sync failed")
		}
		mu.Lock()
		completed := requests
		mu.Unlock()
		if completed != projects {
			t.Fatalf("mock pass=%d expected=%d requests=%d", pass, projects, completed)
		}
	}
	db = replayDB(t, home)
	var queued, unfinished int
	if err := db.QueryRow("SELECT count(*),(SELECT count(*) FROM sync_jobs) FROM native_messages WHERE status='queued'").Scan(&queued, &unfinished); err != nil || queued != accepted || unfinished != 0 {
		t.Fatal("post-sync ownership mismatch")
	}
	mu.Lock()
	defer mu.Unlock()
	missing, duplicates := 0, 0
	for _, count := range want {
		if count == 0 {
			missing++
		}
		if count > 1 {
			duplicates += count - 1
		}
	}
	t.Logf("staged=%d completed=%d synthetic_messages=%d missing=%d duplicate_submissions=%d unfinished=%d", projects, requests, queued, missing, duplicates, unfinished)
	if requests != projects || missing != 0 || duplicates != 0 {
		t.Fatal("synthetic replay mismatch")
	}
}
