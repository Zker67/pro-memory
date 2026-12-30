package main

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestSyncRefreshesHistoryOnlyAfterScanning(t *testing.T) {
	var calls atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respondOK(w)
	})
	path := filepath.Join(home, "history-search-v1.db")
	for _, mode := range []string{"--dry-run", "--no-scan"} {
		if err := cmdSync(home, cfg, []string{mode}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s created a history index", mode)
		}
	}
	queueNativeMessage(t, home, cfg, "codex", "demo", "one", "user", "Remember this release process and verify the ordering of each task.")
	if err := cmdSync(home, cfg, []string{"--scan-only"}); err != nil {
		t.Fatal(err)
	}
	checkQueue(t, st, 1, 0, 0)
	if calls.Load() != 0 {
		t.Fatal("index maintenance invoked the model")
	}
	assertTurns := func(want int) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var got int
		if err = db.QueryRow("SELECT count(*) FROM turns WHERE EXISTS (SELECT 1 FROM manifest WHERE singleton=1)").Scan(&got); err != nil || got != want {
			t.Fatalf("indexed %d turns, want %d, error %v", got, want, err)
		}
	}
	assertTurns(1)
	queueNativeMessage(t, home, cfg, "codex", "demo", "one", "assistant", "I have recorded the release process and the verification order.")
	for range 2 {
		if err := cmdSync(home, cfg, nil); err != nil {
			t.Fatal(err)
		}
		assertTurns(2)
	}
	checkQueue(t, st, 0, 0, 0)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one consolidation, got %d", got)
	}
}

func TestSyncIndexFailureDoesNotAffectExtraction(t *testing.T) {
	var calls atomic.Int32
	home, cfg, st := syncFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respondOK(w)
	}, "demo")
	if err := os.Mkdir(filepath.Join(home, "history-search-v1.db"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--scan-only"}, nil, nil} {
		if err := cmdSync(home, cfg, args); err != nil {
			t.Fatal(err)
		}
	}
	checkQueue(t, st, 0, 0, 0)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one consolidation, got %d", got)
	}
}
