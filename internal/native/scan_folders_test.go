package native_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestFolderRulesFollowTurnsAcrossSweepAndNotification(t *testing.T) {
	f := newScanFixture(t)
	old := f.cfg.Clone()
	f.cfg.FolderRules = []config.FolderRule{
		{Path: f.cwd, Mode: "history", Recursive: true},
		{Path: filepath.Join(f.cwd, "private"), Mode: "off", Recursive: true},
		{Path: filepath.Join(f.cwd, "normal"), Mode: "normal", Recursive: true},
	}
	f.save(t)
	if native.Granted(f.home, old, "codex", f.root) {
		t.Fatal("stale scan retained permission after a folder rule change")
	}
	move := func(dir string) string {
		return fmt.Sprintf("{\"type\":\"turn_context\",\"payload\":{\"cwd\":%q}}\n", filepath.Join(f.cwd, dir, "code"))
	}
	log := f.head("mixed") + move("game") + turn("a", "user", "historical question", f.ts) +
		move("private") + turn("b", "user", "blocked question", f.ts+1)
	writeScanFile(t, f.path, log)
	if r := f.scan(t); r.Added != 1 {
		t.Fatalf("unexpected initial scan: %+v", r)
	}
	f.check(t)
	log += turn("c", "assistant", "blocked answer", f.ts+2) +
		move("normal") + turn("d", "user", "allowed question", f.ts+3)
	writeScanFile(t, f.path, log)
	if r := f.scan(t, f.path); r.Added != 1 {
		t.Fatalf("unexpected watcher result: %+v", r)
	}
	f.check(t, "allowed question")
	for term, want := range map[string]int{"historical": 1, "blocked": 0, "allowed": 1} {
		page, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Query: term})
		if err != nil || page.Total != want {
			t.Fatalf("%s: got %d, want %d, err %v", term, page.Total, want, err)
		}
	}
	if r := f.scan(t); r.Added != 0 || r.Skipped != 1 {
		t.Fatalf("folder filters invalidated the checkpoint: %+v", r)
	}
}

func TestFolderOffPreventsIndexOnlyRenameAndNewMessages(t *testing.T) {
	f := newScanFixture(t)
	index := filepath.Join(f.root, "session_index.jsonl")
	log := f.head("old") + turn("u", "user", "existing", f.ts)
	writeScanFile(t, f.path, log)
	writeScanFile(t, index, "{\"id\":\"old\",\"thread_name\":\"Original\"}\n")
	f.scan(t)
	f.cfg.FolderRules = []config.FolderRule{{Path: f.cwd, Mode: "off", Recursive: true}}
	f.save(t)
	writeScanFile(t, index, "{\"id\":\"old\",\"thread_name\":\"Private title\"}\n")
	f.scan(t, index)
	if row := historyFixtureThread(t, f, "old"); row.Title != "Original" {
		t.Fatalf("changed excluded title: %q", row.Title)
	}
	writeScanFile(t, f.path, log+turn("a", "assistant", "private answer", f.ts+1))
	writeScanFile(t, filepath.Join(filepath.Dir(f.path), "other.jsonl"), f.head("new")+turn("v", "user", "private question", f.ts+2))
	if r, err := native.ScanSource(t.Context(), f.st, f.cfg, "codex"); err != nil || r.Added != 0 || r.Errors != 0 {
		t.Fatalf("source scan: %+v, %v", r, err)
	}
	db := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	var messages, titles int
	if err := db.QueryRow("SELECT count(*),(SELECT count(*) FROM history_metadata) FROM native_messages").Scan(&messages, &titles); err != nil || messages != 1 || titles != 1 {
		t.Fatalf("stored messages=%d titles=%d err=%v", messages, titles, err)
	}
}

func TestFolderOffDoesNotWithdrawExistingSnapshotTurns(t *testing.T) {
	f := newScanFixture(t)
	root := filepath.Join(filepath.Dir(f.root), "alma")
	if err := clients.Write(root, "alma", f.cwd, "original question", "answer", f.ts); err != nil {
		t.Fatal(err)
	}
	f.cfg.Collector.Roots = map[string]string{"alma": root}
	f.save(t)
	if r := f.scan(t); r.Added != 2 {
		t.Fatalf("initial scan %+v", r)
	}
	f.cfg.FolderRules = []config.FolderRule{{Path: f.cwd, Mode: "off", Recursive: true}}
	f.save(t)
	dbPath := filepath.Join(root, "chat_threads.db")
	db := historyFixtureDB(t, dbPath)
	historyFixtureExec(t, db, "UPDATE chat_threads SET title='New private title'")
	if r := f.scan(t, dbPath); r.Added != 0 {
		t.Fatalf("new turns %+v", r)
	}
	page, err := f.st.History(t.Context(), f.cfg.Collector.Roots, store.HistoryFilter{Query: "original question"})
	if err != nil || page.Total != 1 || page.Threads[0].Title == "New private title" {
		t.Fatalf("existing snapshot changed: %+v, %v", page, err)
	}
}
