package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeHandoffRollbackAndConflicts(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	file := NativeFile{Key: "f", Offset: 600, Stamp: "complete"}
	roots := map[string]string{"codex": home}
	ts := time.Now().Unix() - 300
	input := []NativeMessage{
		{UID: "one", Session: "one", Host: "codex", Root: home, Role: "user", Body: "Keep this token=temporary-test-value", TS: ts, Status: "pending"},
		{UID: "two", Session: "one", Host: "codex", Root: home, Role: "assistant", Body: "Understood.", TS: ts, Status: "pending"},
	}
	exec := func(q string) {
		t.Helper()
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER fail_origin BEFORE INSERT ON native_origins BEGIN SELECT RAISE(ABORT,'test'); END`)
	if _, _, err := st.CommitNative(ctx, file, input); err == nil {
		t.Fatal("incomplete origin mapping advanced progress")
	}
	f, err := st.NativeProgress(ctx, file.Key)
	if err != nil || f.Offset != 0 || f.Revision != 0 {
		t.Fatalf("progress advanced on rollback: %+v %v", f, err)
	}
	if n, err := st.NativePending(); err != nil || n != 0 {
		t.Fatalf("uncommitted rows: %d %v", n, err)
	}
	exec("DROP TRIGGER fail_origin")
	if n, activity, err := st.CommitNative(ctx, file, input); err != nil || n != 2 || activity != ts {
		t.Fatalf("first pass: %d %d %v", n, activity, err)
	}
	if _, _, err := st.CommitNative(ctx, file, input); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("concurrent checkpoint won: %v", err)
	}
	batch, err := st.NativeBatch(roots, 10, 0)
	if err != nil || len(batch) != 2 || batch[0].Body != "Keep this token=[REDACTED]" {
		t.Fatalf("redaction or ordering failed: %+v %v", batch, err)
	}
	jobs := []SyncJob{{Source: "native", Messages: []byte("payload")}}
	exec(`CREATE TRIGGER fail_jobs BEFORE INSERT ON sync_jobs BEGIN SELECT RAISE(ABORT,'test'); END`)
	if err := st.StageNativeJobs(jobs, batch); err == nil {
		t.Fatal("expected failed job creation")
	}
	if n, err := st.NativePending(); err != nil || n != 2 {
		t.Fatalf("lost input after job failure: %d %v", n, err)
	}
	exec("DROP TRIGGER fail_jobs")
	if err := st.StageNativeJobs(jobs, batch); err != nil {
		t.Fatal(err)
	}
	if err := st.StageNativeJobs(jobs, batch); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("stale job reclaimed input: %v", err)
	}
	if got, err := st.DueSyncJobs("auto", time.Now().Unix(), 10); err != nil || len(got) != 1 {
		t.Fatalf("jobs: %v %v", got, err)
	}
}

func TestNativeStreamStabilityAndNoReplay(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	roots := map[string]string{"codex": home}
	file := NativeFile{Key: "f"}
	r := NativeMessage{UID: "u", Session: "s", Host: "codex", Root: home, Role: "assistant", TS: time.Now().Unix() - 600, Body: "first", Status: "pending"}
	for i, body := range []string{"first", "first revision", "first revision completed"} {
		file.Revision = int64(i)
		r.Body = body
		n, _, err := st.CommitNative(ctx, file, []NativeMessage{r})
		if err != nil || i > 0 && n != 0 {
			t.Fatalf("revision %d: %d added %v", i, n, err)
		}
	}
	if batch, err := st.NativeBatch(roots, 1, 30); err != nil || len(batch) != 0 {
		t.Fatalf("unstable stream dispatched: %+v %v", batch, err)
	}
	batch, err := st.NativeBatch(roots, 1, 0)
	if err != nil || len(batch) != 1 || batch[0].Body != r.Body {
		t.Fatalf("latest stream: %+v %v", batch, err)
	}
	if err := st.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("job")}}, batch); err != nil {
		t.Fatal(err)
	}
	file.Revision++
	r.Body += " (last edit)"
	if _, _, err := st.CommitNative(ctx, file, []NativeMessage{r}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.NativePending(); err != nil || n != 0 {
		t.Fatalf("requeued staged record: %d %v", n, err)
	}
}
