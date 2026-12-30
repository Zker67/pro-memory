package native_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/native"
)

func agCombined(t *testing.T) (*scanFixture, string) {
	t.Helper()
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), ".gemini")
	f.cfg.Collector.Roots = map[string]string{"antigravity": root}
	f.save(t)
	return f, root
}

func agWorkspaceDB(t *testing.T, root, app string) *sql.DB {
	t.Helper()
	dir := filepath.Join(root, app)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`PRAGMA journal_mode=WAL;
CREATE TABLE conversation_summaries (
conversation_id TEXT,workspace_uris TEXT,app_data_dir TEXT COLLATE NOCASE,
preview TEXT DEFAULT 'must not appear in history')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func agLink(t *testing.T, db *sql.DB, app, sid, cwd string) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO conversation_summaries(conversation_id,workspace_uris,app_data_dir) VALUES(?,?,?)", sid, agFolderList(t, cwd), app); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityCombinedScopedIndexes(t *testing.T) {
	f, root := agCombined(t)
	apps := []string{"antigravity", "antigravity-ide", "antigravity-cli"}
	watches := native.WatchRoots(f.cfg)
	if len(watches) != 3 {
		t.Fatalf("combined grant watches=%v", watches)
	}
	for _, dir := range watches {
		if filepath.Base(dir) != "brain" || filepath.Dir(filepath.Dir(dir)) != root {
			t.Fatalf("overbroad watch: %q", dir)
		}
	}
	desktop := agWorkspaceDB(t, root, apps[0])
	cli := agWorkspaceDB(t, root, apps[2])
	// Each instance uses the same id, event ordinal and timestamp. Only the
	// visible question and application-specific index entry distinguish them.
	for i, app := range apps {
		path := filepath.Join(root, app, "brain", "id", ".system_generated", "logs", "transcript.jsonl")
		writeScanFile(t, path, fmt.Sprintf(`{"type":"USER_INPUT","step_index":1,"created_at":%d,"content":%q}
`, f.ts, "question-"+app))
		db := cli
		if i == 0 {
			db = desktop
		}
		agLink(t, db, app, "id", filepath.Join(f.cwd, app))
	}
	agLink(t, desktop, apps[1], "id", filepath.Join(f.cwd, "not-the-ide"))
	agLink(t, cli, strings.ToUpper(apps[0]), "id", filepath.Join(f.cwd, "wrong-case"))
	agLink(t, cli, apps[2], "preview-without-transcript", f.cwd)
	writeScanFile(t, filepath.Join(root, "tmp", "brain", "id", ".system_generated", "logs", "transcript.jsonl"), "not a transcript")
	if r := f.scan(t); r.Files != 3 || r.Added != 3 {
		t.Fatalf("bad coverage or summary imported: %+v", r)
	}
	rows, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %d rows, err=%v", len(rows), err)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		app := strings.TrimPrefix(r.Body, "question-")
		if r.CWD != filepath.Join(f.cwd, app) || seen[r.Session] {
			t.Fatalf("application crossed project or session: %+v", r)
		}
		seen[r.Session] = true
	}
	if r := f.scan(t); r.Changed != 0 || r.Added != 0 {
		t.Fatalf("unchanged logs replayed: %+v", r)
	}
	// Two contradictory workspace bindings cannot both be correct.
	agLink(t, cli, apps[0], "id", filepath.Join(f.cwd, "other"))
	wal := filepath.Join(root, apps[2], "conversation_summaries.db-wal")
	if r := f.scan(t, wal); r.Changed != 1 || r.Added != 0 {
		t.Fatalf("affected session was not rechecked: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 2 {
		t.Fatalf("ambiguous assignment left in queue: %d, %v", n, err)
	}
}

func TestAntigravityCombinedMirrorAndLateIndex(t *testing.T) {
	f, root := agCombined(t)
	cli := agWorkspaceDB(t, root, "antigravity-cli")
	agLog(t, filepath.Join(root, "antigravity"), "mirror", f.ts)
	if r := f.scan(t); r.Added != 2 {
		t.Fatalf("missing first transcript: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("unexpected initial assignments: %d, %v", n, err)
	}
	agLink(t, cli, "antigravity", "mirror", f.cwd)
	if r := f.scan(t); r.Changed != 1 || r.Added != 0 {
		t.Fatalf("late index duplicated messages: %+v", r)
	}
	batch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(batch) != 2 {
		t.Fatalf("backfill: %d, %v", len(batch), err)
	}
	for i := range batch {
		batch[i].Status = "filtered"
	}
	if err := f.st.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"antigravity-ide", "antigravity-cli"} {
		agLog(t, filepath.Join(root, app), "mirror", f.ts)
		agLink(t, cli, app, "mirror", f.cwd)
	}
	if r := f.scan(t); r.Added != 0 || r.Files != 3 {
		t.Fatalf("mirrored turns imported twice: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("mirror caused replay: %d, %v", n, err)
	}
	path := filepath.Join(root, "antigravity", "brain", "mirror", ".system_generated", "logs", "transcript.jsonl")
	fp, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(fp, "{\"type\":\"USER_INPUT\",\"step_index\":3,\"created_at\":%d,\"content\":\"append\"}\n", f.ts+2); err != nil {
		t.Fatal(err)
	}
	if err := fp.Close(); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t, path); r.Added != 1 {
		t.Fatalf("new turn not processed: %+v", r)
	}
	newBatch, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(newBatch) != 1 || newBatch[0].Session != batch[0].Session || newBatch[0].Body != "append" {
		t.Fatalf("lost session identity on resume: %+v %v", newBatch, err)
	}
}

func TestAntigravityNarrowGrantCannotReachSharedIndex(t *testing.T) {
	f, root := agCombined(t)
	cli := agWorkspaceDB(t, root, "antigravity-cli")
	agLink(t, cli, "antigravity", "desktop", f.cwd)
	app := filepath.Join(root, "antigravity")
	agLog(t, app, "desktop", f.ts)
	f.cfg.Collector.Roots["antigravity"] = app
	f.save(t)
	if r := f.scan(t); r.Added != 2 {
		t.Fatalf("narrow coverage: %+v", r)
	}
	if n, err := f.st.NativePendingFor(f.cfg.Collector.Roots); err != nil || n != 0 {
		t.Fatalf("sibling DB used despite narrower grant: %d %v", n, err)
	}
	if r := f.scan(t, filepath.Join(root, "antigravity-cli", "conversation_summaries.db")); r.Files != 0 {
		t.Fatalf("sibling notification reached a narrow grant: %+v", r)
	}
}

func TestAntigravityCombinedRejectsUnscopedIndex(t *testing.T) {
	f, root := agCombined(t)
	cliDir := filepath.Join(root, "antigravity-cli")
	agLog(t, cliDir, "unscoped", f.ts)
	agLog(t, filepath.Join(root, "antigravity-ide"), "scoped", f.ts)
	cli, err := sql.Open("sqlite", filepath.Join(cliDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, err := cli.Exec("CREATE TABLE conversation_summaries(conversation_id TEXT, workspace_uris TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Exec("INSERT INTO conversation_summaries VALUES ('unscoped',?)", agFolderList(t, f.cwd)); err != nil {
		t.Fatal(err)
	}
	ide := agWorkspaceDB(t, root, "antigravity-ide")
	agLink(t, ide, "antigravity-ide", "scoped", f.cwd)
	r, err := native.Scan(t.Context(), f.st, f.cfg, nil)
	if err != nil || r.Errors != 1 || r.Added != 4 {
		t.Fatalf("legacy index should warn while preserving both transcripts: %+v %v", r, err)
	}
	rows, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(rows) != 2 || !strings.HasPrefix(rows[0].Session, "scoped#") || rows[1].Session != rows[0].Session {
		t.Fatalf("wrong sessions released: %+v %v", rows, err)
	}
}
