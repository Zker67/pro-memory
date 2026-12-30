package store

import (
	"errors"
	"slices"
	"testing"
)

func droidTurn(session, owner, id string) NativeMessage {
	return NativeMessage{
		UID: session + "/" + id, Host: "factory", Root: "current", Session: session,
		Owner: owner, MessageID: id, Role: "user", CWD: "/work", TS: 12,
		Body: "the same question", Status: "pending",
	}
}

func writeDroid(t *testing.T, st *Store, file, stamp string, rows ...NativeMessage) int {
	t.Helper()
	f, err := st.NativeProgress(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	f.Stamp = stamp
	n, _, err := st.CommitNative(t.Context(), f, rows)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// The counter, preview and worker must agree before and after each claim.
func droidBatch(t *testing.T, st *Store, root string, sessions ...string) []NativeMessage {
	t.Helper()
	grants := map[string]string{}
	if root != "" {
		grants["factory"] = root
	}
	batch, err := st.NativeBatch(grants, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range batch {
		got = append(got, m.Session)
		if m.Root != root || m.Host != "factory" {
			t.Fatalf("unauthorized grant in batch: %+v", m)
		}
	}
	slices.Sort(got)
	slices.Sort(sessions)
	if !slices.Equal(got, sessions) {
		t.Fatalf("dispatchable sessions %v, want %v", got, sessions)
	}
	if n, err := st.NativePendingFor(grants); err != nil || n != int64(len(batch)) {
		t.Fatalf("pending %d, batch %d: %v", n, len(batch), err)
	}
	if preview, err := st.ListNativePendingFor(grants, 50); err != nil || len(preview) != len(batch) {
		t.Fatalf("preview %d, batch %d: %v", len(preview), len(batch), err)
	}
	if counts, err := st.SourceCounts(grants); err != nil || counts["factory"].Pending != int64(len(batch)) {
		t.Fatalf("source counts %v, batch %d: %v", counts, len(batch), err)
	}
	return batch
}

func TestNativeDroidForkArrivalOrder(t *testing.T) {
	for _, order := range []string{"original-first", "fork-first"} {
		t.Run(order, func(t *testing.T) {
			st := historyFixture(t)
			original := droidTurn("parent", "", "u")
			inherited := droidTurn("fork", "parent", "u")
			question := droidTurn("fork", "", "later")
			aside := droidTurn("btw", "parent", "u")
			if order == "original-first" {
				writeDroid(t, st, "parent", "done", original)
			}
			writeDroid(t, st, "fork", "done", inherited, question)
			writeDroid(t, st, "btw", "done", aside)
			if order == "fork-first" {
				stale := droidBatch(t, st, "current", "fork", "fork")
				writeDroid(t, st, "parent", "done", original)
				if err := st.StageNativeJobs(nil, stale); !errors.Is(err, ErrNativeConflict) {
					t.Fatalf("stale inherited claim: %v", err)
				}
			}
			batch := droidBatch(t, st, "current", "parent", "fork")
			if err := st.StageNativeJobs([]SyncJob{{Source: "native", Messages: []byte("one extraction")}}, batch); err != nil {
				t.Fatal(err)
			}
			if n := writeDroid(t, st, "fork", "rescanned", inherited, question); n != 0 {
				t.Fatalf("rescan inserted %d turns", n)
			}
			writeDroid(t, st, "parent", "rescanned", original)
			droidBatch(t, st, "current")
			if n, _, _, err := st.JobCounts(); n != 1 || err != nil {
				t.Fatalf("extraction jobs %d: %v", n, err)
			}
			// The same words, even in the same second, remain a new request.
			writeDroid(t, st, "btw", "appended", droidTurn("btw", "", "new"))
			droidBatch(t, st, "current", "btw")
		})
	}
}

func TestNativeDroidClaimBeforeCounterpart(t *testing.T) {
	parent, fork := droidTurn("parent", "", "u"), droidTurn("child", "parent", "u")
	for _, first := range []NativeMessage{parent, fork} {
		for _, status := range []string{"queued", "filtered"} {
			t.Run(first.Session+"-"+status, func(t *testing.T) {
				st := historyFixture(t)
				writeDroid(t, st, first.Session, "done", first)
				batch := droidBatch(t, st, "current", first.Session)
				batch[0].Status = status
				if err := st.StageNativeJobs(nil, batch); err != nil {
					t.Fatal(err)
				}
				writeDroid(t, st, "parent", "done", parent)
				writeDroid(t, st, "child", "done", fork)
				writeDroid(t, st, "sibling", "done", droidTurn("sibling", "parent", "u"))
				droidBatch(t, st, "current")
			})
		}
	}
}

func TestNativeDroidGrantAndTurnIdentity(t *testing.T) {
	st := historyFixture(t)
	old := droidTurn("parent", "", "u")
	old.Root, old.UID = "previous", "old/u"
	writeDroid(t, st, "old", "done", old)
	writeDroid(t, st, "fork", "done", droidTurn("fork", "parent", "u"))
	droidBatch(t, st, "")
	droidBatch(t, st, "unknown")
	if err := st.StageNativeJobs(nil, droidBatch(t, st, "previous", "parent")); err != nil {
		t.Fatal(err)
	}
	droidBatch(t, st, "current", "fork")
	writeDroid(t, st, "parent", "done", droidTurn("parent", "", "u"))
	edited := droidTurn("edited", "parent", "u")
	edited.Body = "different request"
	reply := droidTurn("reply", "parent", "u")
	reply.Role = "assistant"
	moved := droidTurn("moved", "parent", "u")
	moved.CWD = "/elsewhere"
	task := droidTurn("task", "parent", "u")
	task.Subagent = true
	writeDroid(t, st, "distinct", "done", edited, reply, moved, task,
		droidTurn("independent", "", "u"), droidTurn("different-id", "parent", "v"))
	droidBatch(t, st, "current", "parent", "edited", "reply", "moved", "task", "independent", "different-id")
}

func TestNativeDroidLateMarkerAndWithdrawnSource(t *testing.T) {
	st := historyFixture(t)
	parent, fork := droidTurn("parent", "", "u"), droidTurn("fork", "", "u")
	writeDroid(t, st, "parent", "done", parent)
	writeDroid(t, st, "fork", "done", fork)
	stale := droidBatch(t, st, "current", "parent", "fork")
	fork.Owner = "parent"
	if n := writeDroid(t, st, "fork", "completed-prefix", fork); n != 0 {
		t.Fatalf("late marker inserted %d turns", n)
	}
	if err := st.StageNativeJobs(nil, stale); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("stale draft accepted after reparenting: %v", err)
	}
	droidBatch(t, st, "current", "parent")
	// Simulate a complete, authoritative source retraction. Only the fork
	// remains visible and it must be eligible until one copy is claimed.
	f := NativeFile{Key: "parent", Revision: 1, Stamp: "withdrawn", SnapshotUIDs: []string{}}
	if _, _, err := st.CommitNative(t.Context(), f, nil); err != nil {
		t.Fatal(err)
	}
	droidBatch(t, st, "current", "fork")
	f.Revision++
	f.Stamp, f.SnapshotUIDs = "restored", []string{parent.UID}
	if _, _, err := st.CommitNative(t.Context(), f, []NativeMessage{parent}); err != nil {
		t.Fatal(err)
	}
	droidBatch(t, st, "current", "parent")
}

func TestNativeDroidIncompleteSourceDoesNotBlockCopy(t *testing.T) {
	for _, pending := range []NativeMessage{droidTurn("parent", "", "u"), droidTurn("sibling", "parent", "u")} {
		t.Run(pending.Session, func(t *testing.T) {
			st := historyFixture(t)
			writeDroid(t, st, pending.Session, "partial", pending)
			writeDroid(t, st, "fork", "done", droidTurn("fork", "parent", "u"))
			if err := st.StageNativeJobs(nil, droidBatch(t, st, "current", "fork")); err != nil {
				t.Fatal(err)
			}
			writeDroid(t, st, pending.Session, "done", pending)
			droidBatch(t, st, "current")
		})
	}
}

func TestNativeDroidNestedForkAlreadyClaimed(t *testing.T) {
	st := historyFixture(t)
	writeDroid(t, st, "nested", "done", droidTurn("nested", "fork", "u"))
	if err := st.StageNativeJobs(nil, droidBatch(t, st, "current", "nested")); err != nil {
		t.Fatal(err)
	}
	writeDroid(t, st, "fork", "done", droidTurn("fork", "parent", "u"))
	writeDroid(t, st, "parent", "done", droidTurn("parent", "", "u"))
	droidBatch(t, st, "current")
}

func TestNativeDroidBrokenLinksPreserveUniqueMessages(t *testing.T) {
	st := historyFixture(t)
	// Matching endpoints alone cannot bridge a different intermediate turn.
	writeDroid(t, st, "parent", "done", droidTurn("parent", "", "u"))
	if err := st.StageNativeJobs(nil, droidBatch(t, st, "current", "parent")); err != nil {
		t.Fatal(err)
	}
	edited := droidTurn("fork", "parent", "u")
	edited.Body = "different at the intermediate fork"
	writeDroid(t, st, "fork", "done", edited)
	writeDroid(t, st, "nested", "done", droidTurn("nested", "fork", "u"))
	// A cyclic link terminates, and an unidentifiable legacy turn cannot
	// shadow another turn on the strength of the text alone.
	writeDroid(t, st, "cycle", "done", droidTurn("a", "b", "v"), droidTurn("b", "a", "v"))
	writeDroid(t, st, "legacy", "done", droidTurn("source", "", ""), droidTurn("copy", "source", ""))
	droidBatch(t, st, "current", "fork", "nested", "a", "source", "copy")
}

func TestNativeDroidWorkerUpgradeInvalidatesDraft(t *testing.T) {
	st := historyFixture(t)
	worker := droidTurn("worker", "", "u")
	writeDroid(t, st, "worker", "v1", worker)
	draft := droidBatch(t, st, "current", "worker")
	worker.Owner, worker.Parent, worker.Subagent, worker.Status = "caller", "task-id", true, "history"
	writeDroid(t, st, "worker", "v2", worker)
	if err := st.StageNativeJobs(nil, draft); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("old task draft can still be staged: %v", err)
	}
	droidBatch(t, st, "current")
}
