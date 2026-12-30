package store

import (
	"errors"
	"testing"
)

func TestAlmaPrimaryOwnsClaimAndWorkspace(t *testing.T) {
	root := t.TempDir()
	st := openNativeTestStore(t, root)
	ctx := t.Context()
	roots := map[string]string{"alma": root}
	native := NativeFile{Key: "db", RelativePath: "chat_threads.db", AlmaRoot: root, AlmaSessions: []string{"s"}, Stamp: "complete"}
	export := NativeFile{Key: "file", RelativePath: "thread.json", Stamp: "complete"}
	commit := func(f *NativeFile, batch ...NativeMessage) int {
		t.Helper()
		f.SnapshotUIDs = []string{}
		for _, m := range batch {
			f.SnapshotUIDs = append(f.SnapshotUIDs, m.UID)
		}
		n, _, err := st.CommitNative(ctx, *f, batch)
		if err != nil {
			t.Fatal(err)
		}
		f.Revision++
		return n
	}
	check := func(id, status, cwd, body string) {
		t.Helper()
		var gotStatus, gotCWD, gotBody string
		if err := st.db.QueryRow("SELECT status,cwd,body FROM native_messages WHERE uid=?", id).Scan(&gotStatus, &gotCWD, &gotBody); err != nil || gotStatus != status || gotCWD != cwd || gotBody != body {
			t.Fatalf("%s got %q %q %q %v", id, gotStatus, gotCWD, gotBody, err)
		}
	}
	msg := NativeMessage{UID: "q", MessageID: "q", Root: root, Host: "alma", Session: "s", Role: "user", Status: "unassigned", Body: "a long obsolete copy", TS: 10}
	stale := msg
	stale.UID = "stale"
	stale.MessageID = "stale"
	commit(&export, msg, stale)
	q := msg
	q.Body, q.Status, q.CWD = "native", "pending", "first"
	a := q
	a.UID, a.MessageID, a.Role = "a", "a", "assistant"
	commit(&native, q, a)
	check("q", "pending", "first", "native")
	check("stale", "withdrawn", "", "a long obsolete copy")
	old, err := st.NativeBatch(roots, 10, 0)
	if err != nil || len(old) != 2 {
		t.Fatalf("ready %+v %v", old, err)
	}
	q.CWD, a.CWD = "second", "second"
	commit(&native, q, a)
	if err := st.StageNativeJobs(nil, old); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("accepted stale project %v", err)
	}
	ready, err := st.NativeBatch(roots, 10, 0)
	if err != nil || len(ready) != 2 {
		t.Fatalf("ready %+v %v", ready, err)
	}
	ready[1].Status = "filtered"
	if err := st.StageNativeJobs(nil, ready); err != nil {
		t.Fatal(err)
	}
	q.CWD, a.CWD = "", ""
	q.Status, a.Status = "unassigned", "unassigned"
	commit(&native, q, a)
	check("q", "queued", "", "native")
	check("a", "filtered", "", "native")
	q.CWD, a.CWD = "third", "third"
	q.Status, a.Status = "pending", "pending"
	commit(&native, q, a)
	check("q", "queued", "third", "native")
	check("a", "filtered", "third", "native")
	// Simulate an already parsed export racing with the native DB commit.
	unseen := msg
	unseen.UID, unseen.MessageID = "inactive", "inactive"
	if n := commit(&export, msg, stale, unseen); n != 0 {
		t.Fatalf("inactive export added %d", n)
	}
	check("q", "queued", "third", "native")
	commit(&native)
	check("q", "queued", "", "native")
	commit(&export, msg, stale, unseen)
	p, err := st.History(ctx, roots, HistoryFilter{})
	if err != nil || p.Total != 0 {
		t.Fatalf("resurrected %+v %v", p, err)
	}
	commit(&native, q, a)
	if n, err := st.NativePendingFor(roots); err != nil || n != 0 {
		t.Fatalf("claimed twice %d %v", n, err)
	}
}
