package store

import (
	"path/filepath"
	"testing"
)

func TestSyncJobMigrationAndAtomicHandoff(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	st, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnqueueCapture(QueuedEvent{Text: "original hook input"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("DROP TABLE sync_jobs; PRAGMA user_version=4"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	captures, err := st.PopPendingCaptures(5)
	if err != nil || len(captures) != 1 {
		t.Fatalf("migration: %v %v", captures, err)
	}
	ids := []int64{captures[0].ID}
	jobs := []SyncJob{{Source: "auto", Messages: []byte("mixed")}, {Source: "wake", Messages: []byte("wake")}}
	if _, err := st.db.Exec(`CREATE TRIGGER fail_ack BEFORE UPDATE ON capture_queue BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.StageSyncJobs(jobs, ids, 41); err == nil {
		t.Fatal("expected rollback")
	}
	if cursor, err := st.GetWatermark("wake"); err != nil || cursor != "" {
		t.Fatalf("cursor=%q err=%v", cursor, err)
	}
	if n, err := st.PendingCaptureCount(); err != nil || n != 1 {
		t.Fatalf("captures=%d err=%v", n, err)
	}
	if next, err := st.NextSyncJob("auto"); err != nil || next != -1 {
		t.Fatalf("next=%d err=%v", next, err)
	}
	if _, err := st.db.Exec("DROP TRIGGER fail_ack"); err != nil {
		t.Fatal(err)
	}
	if err := st.StageSyncJobs(jobs, ids, 41); err != nil {
		t.Fatal(err)
	}
	if cursor, err := st.GetWatermark("wake"); err != nil || cursor != "41" {
		t.Fatalf("cursor=%q err=%v", cursor, err)
	}
	for source, want := range map[string]int{"wake": 1, "hook": 0, "auto": 2} {
		due, err := st.DueSyncJobs(source, 0, 10)
		if err != nil || len(due) != want {
			t.Fatalf("%s jobs=%v err=%v", source, due, err)
		}
	}
}
