package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func kiroCommit(t *testing.T, st *Store, root, path, stamp string, rows ...NativeMessage) {
	t.Helper()
	f, err := st.NativeProgress(t.Context(), root+"|"+path)
	if err != nil {
		t.Fatal(err)
	}
	f.RelativePath, f.Stamp, f.KiroRoot, f.KiroSession = path, stamp, root, "session_1"
	if strings.HasSuffix(path, "messages.jsonl") {
		f.SnapshotUIDs = make([]string, 0, len(rows))
		for _, m := range rows {
			f.SnapshotUIDs = append(f.SnapshotUIDs, m.UID)
		}
	}
	if _, _, err := st.CommitNative(t.Context(), f, rows); err != nil {
		t.Fatal(err)
	}
}

func kiroTestTurn(root, id, body string) NativeMessage {
	return NativeMessage{Host: "kiro", Root: root, Session: "session_1", UID: root + "|" + id, MessageID: id, Role: "user", Body: body, TS: 100, CWD: "/work", Status: "pending"}
}

func kiroCheck(t *testing.T, st *Store, root string, want ...string) []NativeMessage {
	t.Helper()
	grants := map[string]string{"kiro": root}
	batch, err := st.NativeBatch(grants, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range batch {
		got = append(got, m.Body)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pending: %q want %q", got, want)
	}
	if count, err := st.NativePendingFor(grants); err != nil || count != int64(len(want)) {
		t.Fatalf("pending count %d %v", count, err)
	}
	if preview, err := st.ListNativePendingFor(grants, 50); err != nil || len(preview) != len(want) {
		t.Fatalf("preview %+v %v", preview, err)
	}
	return batch
}

func TestNativeKiroTransitionAtomicity(t *testing.T) {
	st := openNativeTestStore(t, t.TempDir())
	const root = "one"
	const old = `sessions\cli\session_1.jsonl`
	const current = `sessions\workspace\session_1\messages.jsonl`
	legacy := kiroTestTurn(root, "old", "legacy turn")
	modern := kiroTestTurn(root, "new", "migrated turn")
	kiroCommit(t, st, root, old, "v2", legacy)
	kiroCommit(t, st, "two", old, "v2", kiroTestTurn("two", "old", "other grant"))
	kiroCommit(t, st, root, current, "empty")
	stale := kiroCheck(t, st, root, "legacy turn")
	kiroCommit(t, st, root, current, "partial", modern)
	kiroCheck(t, st, root, "legacy turn")
	kiroCommit(t, st, root, current, "complete", modern)
	kiroCheck(t, st, root, "migrated turn")
	if err := st.StageNativeJobs(nil, stale); !errors.Is(err, ErrNativeConflict) {
		t.Fatalf("stale claim: %v", err)
	}
	kiroCheck(t, st, "two", "other grant")
	kiroCommit(t, st, root, old, "rewrite", legacy)
	kiroCheck(t, st, root, "migrated turn")
	kiroCommit(t, st, root, current, "cleared")
	kiroCheck(t, st, root, "legacy turn")
	var status string
	if err := st.db.QueryRow("SELECT status FROM native_messages WHERE uid=?", legacy.UID).Scan(&status); err != nil || status != "pending" {
		t.Fatalf("legacy status %q %v", status, err)
	}
}

func TestNativeKiroClaimedMirrors(t *testing.T) {
	for _, status := range []string{"queued", "filtered"} {
		for _, first := range []string{"v2", "v3"} {
			t.Run(status+"/"+first, func(t *testing.T) {
				st := openNativeTestStore(t, t.TempDir())
				const root = "one"
				const old = "session_1.jsonl"
				const current = "ws/session_1/messages.jsonl"
				rows := func(generation string) []NativeMessage {
					return []NativeMessage{kiroTestTurn(root, generation+"-1", "yes"), kiroTestTurn(root, generation+"-2", "yes")}
				}
				v2, v3 := rows("v2"), rows("v3")
				if first == "v2" {
					kiroCommit(t, st, root, old, "v2", v2...)
				} else {
					kiroCommit(t, st, root, current, "v3", v3...)
				}
				batch := kiroCheck(t, st, root, "yes", "yes")
				batch[0].Status = status
				if err := st.StageNativeJobs(nil, batch[:1]); err != nil {
					t.Fatal(err)
				}
				if first == "v2" {
					kiroCommit(t, st, root, current, "v3", v3...)
				} else {
					kiroCommit(t, st, root, old, "v2", v2...)
					kiroCommit(t, st, root, current, "cleared")
				}
				remaining := kiroCheck(t, st, root, "yes")
				if remaining[0].ID == batch[1].ID {
					t.Fatal("retained obsolete origin")
				}
				if err := st.StageNativeJobs(nil, remaining); err != nil {
					t.Fatal(err)
				}
				kiroCheck(t, st, root)
				if first == "v2" {
					kiroCommit(t, st, root, current, "cleared")
				} else {
					kiroCommit(t, st, root, current, "restored", v3...)
				}
				kiroCheck(t, st, root)
			})
		}
	}
}
