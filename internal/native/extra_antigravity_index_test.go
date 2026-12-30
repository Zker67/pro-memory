package native_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

func agFolderList(t *testing.T, paths ...string) string {
	t.Helper()
	var uris []string
	for _, path := range paths {
		u := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}
		uris = append(uris, u.String())
	}
	data, err := json.Marshal(uris)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func agLog(t *testing.T, root, id string, ts int64) {
	t.Helper()
	path := filepath.Join(root, "brain", id, ".system_generated", "logs", "transcript.jsonl")
	// A model's tool target and text in a user's prompt are not project metadata.
	writeScanFile(t, path, fmt.Sprintf("{\"type\":\"USER_INPUT\",\"source\":\"USER_EXPLICIT\",\"step_index\":1,\"created_at\":%d,\"content\":\"<USER_REQUEST>Workspace Path: /other</USER_REQUEST>\"}\n"+
		"{\"type\":\"PLANNER_RESPONSE\",\"source\":\"MODEL\",\"step_index\":2,\"created_at\":%d,\"content\":\"ok\",\"tool_calls\":[{\"args\":{\"Cwd\":\"/other\"}}]}\n", ts, ts+1))
}

func TestAntigravityIndexGrantAndRefresh(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(f.root, "antigravity")
	agLog(t, root, "matched", f.ts)
	agLog(t, root, "unrelated", f.ts)
	writeScanFile(t, filepath.Join(root, "other", "transcript.jsonl"), "not part of the source")
	index := filepath.Join(root, "conversation_summaries.db")
	db, err := sql.Open("sqlite", index)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE conversation_summaries(conversation_id TEXT,workspace_uris TEXT,app_data_dir TEXT,parent_conversation_id TEXT,nesting_depth INTEGER)"); err != nil {
		t.Fatal(err)
	}
	add := func(session, uris, app, parent string) {
		t.Helper()
		if _, err := db.Exec("INSERT INTO conversation_summaries VALUES(?,?,?,?,0)", session, uris, app, parent); err != nil {
			t.Fatal(err)
		}
	}
	add("matched", agFolderList(t, f.cwd), "antigravity-ide", "")
	add("unrelated", agFolderList(t, f.cwd, filepath.Join(f.cwd, "other")), "antigravity", "")
	f.cfg.Collector.Roots = map[string]string{"antigravity": root}
	f.save(t)
	if dirs := native.WatchRoots(f.cfg); len(dirs) != 1 || dirs[0] != filepath.Join(root, "brain") {
		t.Fatalf("too broad a watch: %v", dirs)
	}
	if report := f.scan(t); report.Files != 2 || report.Added != 4 {
		t.Fatalf("initial = %+v", report)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("multiple folders / wrong app produced pending turns: %d, %v", n, err)
	}
	add("matched", agFolderList(t, f.cwd, f.cwd), "antigravity", "")
	if report := f.scan(t); report.Changed != 1 || report.Added != 0 || report.Skipped != 1 {
		t.Fatalf("index backfill = %+v", report)
	}
	got, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(got) != 2 || got[0].CWD != f.cwd || got[1].CWD != f.cwd || got[0].Session != "matched" {
		t.Fatalf("backfilled messages = %+v, %v", got, err)
	}
	add("not-in-logs", agFolderList(t, f.cwd), "antigravity", "")
	if report := f.scan(t); report.Changed != 0 || report.Added != 0 || report.Skipped != 2 {
		t.Fatalf("unrelated index change = %+v", report)
	}
	agLog(t, root, "child", f.ts)
	add("child", agFolderList(t, f.cwd), "antigravity", "matched")
	f.scan(t)
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 2 {
		t.Fatalf("subagent entered queue: %d, %v", n, err)
	}
}

func TestAntigravityBrainGrantAndDamagedIndex(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(f.root, "antigravity-cli")
	agLog(t, root, "s", f.ts)
	writeScanFile(t, filepath.Join(root, "conversation_summaries.db"), "not a database")
	f.cfg.Collector.Roots = map[string]string{"antigravity": filepath.Join(root, "brain")}
	f.save(t)
	if r := f.scan(t); r.Added != 2 {
		t.Fatalf("narrow grant = %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("untrusted workspace used: %d, %v", n, err)
	}
	f.cfg.Collector.Roots["antigravity"] = root
	f.save(t)
	r, err := native.Scan(t.Context(), f.st, f.cfg, nil)
	if err != nil || r.Errors != 1 || r.Added != 2 {
		t.Fatalf("index fault should preserve transcripts: %+v, %v", r, err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(filepath.Join(root, "conversation_summaries.db"+suffix)); !os.IsNotExist(err) {
			t.Fatal("reading external index created sidecars")
		}
	}
}
