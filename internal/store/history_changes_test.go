package store

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func historyClockForTest(t *testing.T, st *Store) (string, int64) {
	t.Helper()
	var generation string
	var rev int64
	if err := st.db.QueryRow("SELECT generation,rev FROM history_clock WHERE singleton=1").Scan(&generation, &rev); err != nil {
		t.Fatal(err)
	}
	return generation, rev
}

func TestHistoryTrackingInstallation(t *testing.T) {
	home := t.TempDir()
	st := openNativeTestStore(t, home)
	for _, open := range []func(string, string) (*Store, error){OpenForHook, OpenForPrompt} {
		hook, err := open(home, filepath.Join(home, "state.db"))
		if err != nil {
			t.Fatal(err)
		}
		hook.Close()
	}
	var n int
	if err := st.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name IN ('history_clock','history_changes')").Scan(&n); err != nil || n != 0 {
		t.Fatalf("ordinary open attempted installation: %d %v", n, err)
	}
	other := openNativeTestStore(t, home)
	if _, err := other.db.Exec("INSERT INTO native_messages(uid,host,session,ts) VALUES('a','codex','s',0)"); err != nil {
		t.Fatal(err)
	}
	if err := st.ensureHistoryTracking(t.Context()); err != nil {
		t.Fatal(err)
	}
	id, rev := historyClockForTest(t, st)
	if id == "" || rev != 0 {
		t.Fatal("tracking should start before the first full read")
	}
	version, err := st.DataVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.ensureHistoryTracking(t.Context()); err != nil {
		t.Fatal(err)
	}
	if current, err := st.DataVersion(); err != nil || current != version {
		t.Fatal("repeated installation wrote to the main database", err)
	}
	if id2, rev2 := historyClockForTest(t, other); id2 != id || rev2 != rev {
		t.Fatal("repeated installation invalidated an unchanged cache")
	}
	if err := st.db.QueryRow("PRAGMA user_version").Scan(&n); err != nil || n != currentSchemaVersion {
		t.Fatal("tracking changed schema version", n, err)
	}
	if _, err := other.db.Exec("DROP TRIGGER history_track_message_edit; UPDATE native_messages SET body='untracked'"); err != nil {
		t.Fatal(err)
	}
	if err := st.ensureHistoryTracking(t.Context()); err != nil {
		t.Fatal(err)
	}
	if repaired, _ := historyClockForTest(t, st); repaired == id {
		t.Fatal("reinstallation must invalidate potentially incomplete snapshots")
	}
	// An interrupted cache repair must not prevent the scanner from saving
	// messages. The next refresh sees a new generation and does a full read.
	if _, err := other.db.Exec("DELETE FROM history_clock; UPDATE native_messages SET body='still captured'"); err != nil {
		t.Fatal(err)
	}
	if err := st.ensureHistoryTracking(t.Context()); err != nil {
		t.Fatal(err)
	}
	if repaired, _ := historyClockForTest(t, st); repaired == "" || repaired == id {
		t.Fatal("missing clock was not recreated")
	}
}

func TestHistoryChangesAcrossWriters(t *testing.T) {
	home := t.TempDir()
	reader := openNativeTestStore(t, home)
	writer := openNativeTestStore(t, home)
	if err := reader.ensureHistoryTracking(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Each check reads a new snapshot. Only changed message IDs may enter
	// the next refresh, including old IDs after a deletion or reassignment.
	last := int64(0)
	check := func(want ...int64) {
		t.Helper()
		_, now := historyClockForTest(t, reader)
		if len(want) == 0 && now != last || len(want) > 0 && now <= last {
			t.Fatalf("clock %d -> %d for %v", last, now, want)
		}
		rows, err := reader.db.Query("SELECT mid FROM history_changes WHERE rev>? AND rev<=? ORDER BY mid", last, now)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []int64
		for rows.Next() {
			var mid int64
			if err := rows.Scan(&mid); err != nil {
				t.Fatal(err)
			}
			got = append(got, mid)
		}
		if err := rows.Err(); err != nil || !slices.Equal(got, want) {
			t.Fatalf("changed %v want %v, %v", got, want, err)
		}
		last = now
	}
	exec := func(stmt string, want ...int64) {
		t.Helper()
		if _, err := writer.db.Exec(stmt); err != nil {
			t.Fatal(stmt, err)
		}
		check(want...)
	}
	checkFile := func(key string) {
		t.Helper()
		_, now := historyClockForTest(t, reader)
		var changed int
		if err := reader.db.QueryRow("SELECT count(*) FROM history_changes WHERE rev>?", last).Scan(&changed); err != nil || changed != 0 {
			t.Fatal("file change rewrote message IDs", changed, err)
		}
		var file string
		if err := reader.db.QueryRow("SELECT file_key FROM history_file_changes WHERE rev>? AND rev<=?", last, now).Scan(&file); err != nil || file != key {
			t.Fatalf("changed file %q want %q: %v", file, key, err)
		}
		last = now
	}
	fileEdit := func(stmt, key string) {
		t.Helper()
		if _, err := writer.db.Exec(stmt); err != nil {
			t.Fatal(stmt, err)
		}
		checkFile(key)
	}
	a := NativeMessage{UID: "a", Host: "codex", Root: "r", Session: "s", Role: "user", Status: "pending", TS: 1, Body: "original"}
	b := a
	b.UID, b.Role, b.Status = "b", "assistant", "history"
	write := func(f NativeFile, batch ...NativeMessage) {
		t.Helper()
		if _, _, err := writer.CommitNative(t.Context(), f, batch); err != nil {
			t.Fatal(err)
		}
	}
	f := NativeFile{Key: "src", Stamp: "1"}
	write(f, a, b)
	check(1, 2)
	f.Revision, f.Stamp = 1, "2"
	write(f, a, b)
	check()
	a.Body, f.Revision = "short", 2
	write(f, a)
	check(1)
	// CommitNative uses INSERT OR IGNORE for origins. The second origin
	// must advance an existing change entry even when the body is unchanged.
	write(NativeFile{Key: "mirror", Stamp: "3"}, b)
	check(2)
	f.SnapshotUIDs, f.Revision = []string{"a"}, 3
	write(f)
	check(2)
	f.SnapshotUIDs, f.Revision = []string{"a", "b"}, 4
	write(f)
	check(2)
	batch, err := writer.NativeBatch(map[string]string{"codex": "r"}, 10, 0)
	if err != nil || len(batch) != 1 {
		t.Fatal("unexpected dispatch batch", len(batch), err)
	}
	if err = writer.StageNativeJobs(nil, batch); err != nil {
		t.Fatal(err)
	}
	check()
	exec("UPDATE native_messages SET status='filtered' WHERE id=1")
	exec("UPDATE native_messages SET revision=revision+1,files='[1]'")
	exec("UPDATE native_messages SET status='withdrawn' WHERE id=1", 1)
	exec("UPDATE native_messages SET status='unassigned' WHERE id=1", 1)
	exec("UPDATE native_messages SET status='history',cwd='/project' WHERE id=1", 1)
	exec("UPDATE native_messages SET ts=ts+1 WHERE id=1", 1)
	exec("UPDATE native_files SET relative_path='new.log',stamp='done',revision=revision+1")
	fileEdit(`UPDATE native_files SET relative_path='one\Archived_Sessions\a' WHERE file_key='src'`, "src")
	exec("UPDATE native_files SET relative_path='archived_sessions/b' WHERE file_key='src'")
	fileEdit("UPDATE native_files SET relative_path='active/b' WHERE file_key='src'", "src")
	fileEdit("UPDATE native_files SET stamp='partial' WHERE file_key='src'", "src")
	fileEdit("UPDATE native_files SET stamp='done' WHERE file_key='src'", "src")
	if err := writer.NativeFault(t.Context(), "mirror", true); err != nil {
		t.Fatal(err)
	}
	checkFile("mirror")
	fileEdit("DELETE FROM native_files WHERE file_key='mirror'", "mirror")
	fileEdit("INSERT INTO native_files(file_key) VALUES('mirror')", "mirror")
	exec("UPDATE native_origins SET message_row=1 WHERE file_key='mirror'", 1, 2)
	exec("DELETE FROM native_origins WHERE file_key='mirror'", 1)
	exec("BEGIN; UPDATE native_messages SET body='canceled'; ROLLBACK")
	exec("DELETE FROM native_messages WHERE id=2", 2)
}

// Match the scanner's maximum batch. Compare CPU overhead in memory so disk
// contention and checkpoint timing don't mask the per-row trigger cost.
func BenchmarkHistoryTrackingCommitNative(b *testing.B) {
	for _, tracked := range []bool{false, true} {
		b.Run("tracking="+strconv.FormatBool(tracked), func(b *testing.B) {
			st, err := Open(b.TempDir(), ":memory:")
			if err != nil {
				b.Fatal(err)
			}
			defer st.Close()
			if tracked {
				if err := st.ensureHistoryTracking(b.Context()); err != nil {
					b.Fatal(err)
				}
			}
			f := NativeFile{Key: "source", Stamp: "done"}
			batch := make([]NativeMessage, 64)
			for i := range batch {
				batch[i] = NativeMessage{Host: "codex", Root: "r", Session: "s", Role: "user", Status: "pending", TS: 1, Body: "history"}
			}
			for b.Loop() {
				for i := range batch {
					batch[i].UID = strconv.FormatInt(f.Revision*64+int64(i), 10)
				}
				if _, _, err := st.CommitNative(b.Context(), f, batch); err != nil {
					b.Fatal(err)
				}
				f.Revision++
			}
		})
	}
}
