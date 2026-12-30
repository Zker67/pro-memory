package app

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistoryRefreshCoalescesAndStops(t *testing.T) {
	var q historyRefresh
	t.Cleanup(func() { q.stop(true) })
	var calls atomic.Int32
	started := make(chan int32, 4)
	release := make(chan struct{})
	refresh := func(ctx context.Context) error {
		started <- calls.Add(1)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	wait := func(want int32) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("refresh %d, want %d", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("refresh did not start")
		}
	}
	q.request(refresh)
	wait(1)
	for range 100 {
		q.request(refresh)
	}
	release <- struct{}{}
	wait(2)
	// A change of grants cancels the active pass and discards pending work.
	q.request(refresh)
	q.stop(false)
	if got := calls.Load(); got != 2 {
		t.Fatalf("old generation ran %d passes", got)
	}
	q.request(refresh)
	wait(3)
	q.stop(true)
	q.request(refresh)
	q.stop(true)
	if got := calls.Load(); got != 3 {
		t.Fatalf("refresh after service close, got %d passes", got)
	}
}

func TestHistoryRefreshAfterManualAndWatchScans(t *testing.T) {
	svc, _ := refreshTest(t)
	if _, err := svc.SetConfig("sync.auto_trigger", "false"); err != nil {
		t.Fatal(err)
	}
	// Do not create an empty database from the test before the real worker.
	path := filepath.Join(svc.Home(), "history-search-v1.db")
	waitFor := func(want int) {
		t.Helper()
		var got int
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				continue
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			err = db.QueryRow("SELECT count(*) FROM turns WHERE EXISTS (SELECT 1 FROM manifest WHERE singleton=1)").Scan(&got)
			db.Close()
			if err == nil && got == want {
				return
			}
		}
		t.Fatalf("indexed %d turns, want %d", got, want)
	}
	if _, err := svc.RefreshSources(t.Context(), "codex", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(2)
	stop := svc.StartNativeWatch()
	t.Cleanup(stop)
	waitFor(4)
	stop()
	if status, err := svc.SyncStatus(); err != nil || status.PendingCaptures != 0 || status.PendingJobs != 0 {
		t.Fatalf("indexing changed extraction work: %+v %v", status, err)
	}
}
