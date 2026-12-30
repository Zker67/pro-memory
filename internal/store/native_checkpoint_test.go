package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openNativeTestStore(t *testing.T, home string) *Store {
	t.Helper()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestNativePartialBlocksOtherConnectionUntilComplete(t *testing.T) {
	home := t.TempDir()
	reader := openNativeTestStore(t, home)
	writer := openNativeTestStore(t, home)
	ctx := t.Context()
	roots := map[string]string{"gemini": home}
	f := NativeFile{Key: "snapshot", Stamp: "1"}
	m := NativeMessage{UID: "one", Host: "gemini", Root: home, Session: "test", TS: time.Now().Unix() - 600, Role: "user", Body: "first", Status: "pending"}
	commit := func(rows ...NativeMessage) {
		t.Helper()
		if _, _, err := writer.CommitNative(ctx, f, rows); err != nil {
			t.Fatal(err)
		}
		f.Revision++
	}
	commit(m)
	draft, err := reader.NativeBatch(roots, 10, 0)
	if err != nil || len(draft) != 1 {
		t.Fatalf("initial batch %v: %v", draft, err)
	}
	f.Stamp = "partial"
	m.UID, m.Body = "two", "second"
	commit(m)
	for _, fault := range []bool{false, true} {
		if fault {
			if err := writer.NativeFault(ctx, f.Key, true); err != nil {
				t.Fatal(err)
			}
		}
		if batch, err := reader.NativeBatch(roots, 10, 0); err != nil || len(batch) != 0 {
			t.Fatalf("partial dispatched %v: %v", batch, err)
		}
		if n, err := reader.NativePendingFor(roots); err != nil || n != 0 {
			t.Fatalf("partial triggered dispatch %d: %v", n, err)
		}
		if err := reader.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("stale")}}, draft); !errors.Is(err, ErrNativeConflict) {
			t.Fatalf("stale job escaped checkpoint: %v", err)
		}
	}
	f.Stamp, f.SnapshotUIDs = "2", []string{"two"}
	commit()
	batch, err := reader.NativeBatch(roots, 10, 0)
	if err != nil || len(batch) != 1 || batch[0].Body != "second" {
		t.Fatalf("lost or stale turn after recovery %v: %v", batch, err)
	}
	if err := reader.StageNativeJobs(nil, draft); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("retracted draft staged: %v", err)
	}
	f.Stamp, f.SnapshotUIDs = "3", []string{}
	commit()
	if n, err := reader.NativePending(); err != nil || n != 0 {
		t.Fatalf("empty snapshot pending %d: %v", n, err)
	}
	if jobs, err := reader.DueSyncJobs("auto", time.Now().Unix(), 10); err != nil || len(jobs) > 0 {
		t.Fatalf("stale jobs %v: %v", jobs, err)
	}
}

func TestNativeLateWorkspaceAndShorterRevision(t *testing.T) {
	home := t.TempDir()
	st := openNativeTestStore(t, home)
	ctx := t.Context()
	roots := map[string]string{"gemini": home}
	f := NativeFile{Key: "main", Stamp: "complete", SnapshotUIDs: []string{"a", "b", "c"}}
	m := NativeMessage{UID: "a", Host: "gemini", Root: home, Session: "s", Role: "assistant", TS: time.Now().Unix() - 900, Body: "long draft", Status: "unassigned"}
	input := []NativeMessage{m, m, m}
	input[1].UID = "b"
	input[2].UID = "c"
	commit := func(want int) {
		t.Helper()
		n, _, err := st.CommitNative(ctx, f, input)
		if err != nil || n != want {
			t.Fatalf("added %d: %v", n, err)
		}
		f.Revision++
	}
	commit(3)
	for i := range input {
		input[i].CWD = home
		input[i].Status = "pending"
	}
	input[2].Status = "history"
	commit(0)
	batch, err := st.NativeBatch(roots, 10, 0)
	if err != nil || len(batch) != 2 || batch[0].CWD != home {
		t.Fatalf("late workspace %v: %v", batch, err)
	}
	input[0].Body = "final"
	commit(0)
	if err := st.StageNativeJobs(nil, batch); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("short edit failed to invalidate draft %v", err)
	}
	batch, err = st.NativeBatch(roots, 10, 0)
	if err != nil || len(batch) != 2 || batch[0].Body != "final" {
		t.Fatalf("short edit %v: %v", batch, err)
	}
	if _, err := st.db.Exec("UPDATE native_messages SET revised_at=1"); err != nil {
		t.Fatal(err)
	}
	commit(0)
	repeated, err := st.NativeBatch(roots, 10, 30)
	if err != nil || len(repeated) != 2 || repeated[0].Revision != batch[0].Revision {
		t.Fatalf("unchanged scan delayed dispatch %v: %v", repeated, err)
	}
	batch[1].Status = "filtered"
	if err := st.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("one")}}, batch); err != nil {
		t.Fatal(err)
	}
	f.SnapshotUIDs = []string{}
	if _, _, err := st.CommitNative(ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	f.Revision++
	f.SnapshotUIDs = []string{"a", "b", "c"}
	for i := range input {
		input[i].Body = "x"
		input[i].Status = "pending"
	}
	commit(0)
	if n, err := st.NativePending(); err != nil || n != 0 {
		t.Fatalf("replayed %d staged, filtered or historical turns: %v", n, err)
	}
}

func TestNativeShorterMirrorDoesNotRewriteOrRetractPrimary(t *testing.T) {
	home := t.TempDir()
	st := openNativeTestStore(t, home)
	ctx := t.Context()
	roots := map[string]string{"gemini": home}
	m := NativeMessage{UID: "both", Host: "gemini", Root: home, Session: "s", Role: "assistant", TS: time.Now().Unix() - 500, Body: "retained answer", Status: "pending"}
	for _, key := range []string{"primary", "mirror"} {
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: key, Stamp: "done", SnapshotUIDs: []string{m.UID}}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
		m.Body = "short"
	}
	if _, _, err := st.CommitNative(ctx, NativeFile{Key: "mirror", Stamp: "updated", Revision: 1, SnapshotUIDs: []string{}}, nil); err != nil {
		t.Fatal(err)
	}
	batch, err := st.NativeBatch(roots, 10, 0)
	if err != nil || len(batch) != 1 || batch[0].Body != "retained answer" {
		t.Fatalf("mirror changed primary %v: %v", batch, err)
	}
}
