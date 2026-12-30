package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestNativeKiloMigration(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	roots := map[string]string{"kilocode": "legacy", "kilo": "modern"}
	const session = "ses_migrated_a9993e364706816aba3e257178"
	add := func(host, uid, body string, stamp int64) {
		t.Helper()
		row := NativeMessage{UID: uid, Session: session, Host: host, Root: roots[host], Role: "user", Body: body, TS: stamp, Status: "pending"}
		if _, _, err := st.CommitNative(t.Context(), NativeFile{Key: uid, Stamp: "complete"}, []NativeMessage{row}); err != nil {
			t.Fatal(err)
		}
	}
	add("kilocode", "a", "repeated", 10)
	early, err := st.NativeBatch(roots, 20, 0)
	if err != nil || len(early) != 1 {
		t.Fatal("no legacy batch", err)
	}
	add("kilo", "b", "repeated", 10)

	add("kilocode", "c", "repeated", 10)
	add("kilocode", "d", "repeated", 11)
	add("kilocode", "e", "another", 10)
	add("kilo", "f", "another", 10)
	for _, scope := range []map[string]string{{"kilocode": "legacy"}, {"kilocode": "legacy", "kilo": "different"}} {
		if n, err := st.NativePendingFor(scope); n != 4 || err != nil {
			t.Fatalf("unauthorized counterpart hid turns %d %v", n, err)
		}
	}
	if n, err := st.NativePendingFor(roots); n != 4 || err != nil {
		t.Fatalf("scoped count %d %v", n, err)
	}
	if list, err := st.ListNativePendingFor(roots, 20); len(list) != 4 || err != nil {
		t.Fatalf("list %d %v", len(list), err)
	}
	if counts, err := st.SourceCounts(roots); err != nil || counts["kilo"].Pending != 2 || counts["kilocode"].Pending != 2 {
		t.Fatalf("counters %+v %v", counts, err)
	}
	batch, err := st.NativeBatch(roots, 20, 0)
	if len(batch) != 4 || err != nil {
		t.Fatal("batch", len(batch), err)
	}
	if err := st.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("one batch")}}, batch); err != nil {
		t.Fatal(err)
	}
	if n, err := st.NativePendingFor(map[string]string{"kilocode": "legacy"}); err != nil || n != 0 {
		t.Fatalf("legacy replayed after revocation %d %v", n, err)
	}
	if err := st.StageNativeJobs(nil, early); !errors.Is(err, ErrNativeConflict) {
		t.Fatal("replayed late legacy claim", err)
	}
	add("kilo", "g", "repeated", 10)
	if n, err := st.NativePendingFor(map[string]string{"kilo": "modern"}); n != 0 || err != nil {
		t.Fatalf("late duplicate after original revoked %d %v", n, err)
	}
	if n, err := st.NativePendingFor(roots); n != 0 || err != nil {
		t.Fatalf("late counterpart replayed %d %v", n, err)
	}
	// A fresh turn in an already migrated session must still be captured.
	add("kilo", "h", "repeated", 12)
	if n, err := st.NativePendingFor(roots); n != 1 || err != nil {
		t.Fatalf("new turn suppressed %d %v", n, err)
	}
}
func TestNativeKiloSimultaneousClaims(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	first, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	type claim struct {
		st    *Store
		batch []NativeMessage
	}
	var attempts []claim
	// Simulate a configuration change during two independent reads. Both
	// workers can see their own copy, but only one may create the job.
	for host, st := range map[string]*Store{"kilocode": first, "kilo": second} {
		row := NativeMessage{UID: host, Session: "ses_migrated_a9993e364706816aba3e257178", Host: host, Root: host, Role: "user", Body: "same instruction", TS: 10, Status: "pending"}
		if _, _, err := st.CommitNative(t.Context(), NativeFile{Key: host, Stamp: "complete"}, []NativeMessage{row}); err != nil {
			t.Fatal(err)
		}
		batch, err := st.NativeBatch(map[string]string{host: host}, 10, 0)
		if err != nil || len(batch) != 1 {
			t.Fatalf("missing initial read %d %v", len(batch), err)
		}
		attempts = append(attempts, claim{st, batch})
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, a := range attempts {
		go func() {
			<-start
			done <- a.st.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("one")}}, a.batch)
		}()
	}
	close(start)
	accepted, conflicts := 0, 0
	for range 2 {
		err := <-done
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrNativeConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if accepted != 1 || conflicts != 1 {
		t.Fatalf("accepted=%d conflicts=%d", accepted, conflicts)
	}
	n, _, _, err := first.JobCounts()
	if err != nil || n != 1 {
		t.Fatalf("jobs=%d err=%v", n, err)
	}
}
