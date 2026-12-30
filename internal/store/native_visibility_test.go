package store

import (
	"path/filepath"
	"testing"
)

func TestSnapshotVisibilityIndependentFromDispatch(t *testing.T) {
	home := t.TempDir()
	st := openNativeTestStore(t, home)
	ctx := t.Context()
	roots := map[string]string{"hermes": home}
	var msgs []NativeMessage
	var ids []string
	for _, state := range []string{"history", "queued", "filtered", "pending", "unassigned"} {
		msgs = append(msgs, NativeMessage{Host: "hermes", Root: home, UID: state, Session: "s", Body: state, Status: state, Role: "user", TS: 100})
		ids = append(ids, state)
	}
	f := NativeFile{Key: "snapshot", Stamp: "seen", SnapshotUIDs: ids}
	commit := func(batch []NativeMessage) {
		t.Helper()
		if _, _, err := st.CommitNative(ctx, f, batch); err != nil {
			t.Fatal(err)
		}
		f.Revision++
	}
	visible := func(want int) {
		t.Helper()
		page, err := st.History(ctx, roots, HistoryFilter{})
		if err != nil || want == 0 && page.Total != 0 || want != 0 && (page.Total != 1 || page.Threads[0].Count != want) {
			t.Fatalf("want %d visible, got %+v %v", want, page, err)
		}
	}
	commit(msgs)
	visible(5)
	f.SnapshotUIDs = []string{}
	commit(nil)
	visible(0)
	if gone, err := st.NativeRetracted([]int64{2}); err != nil || !gone {
		t.Fatal("hidden job still visible", err)
	}
	f.SnapshotUIDs = ids
	for i := range msgs {
		msgs[i].Status = "pending"
		msgs[i].CWD = home
	}
	commit(msgs)
	visible(5)
	if n, err := st.NativePendingFor(roots); err != nil || n != 2 {
		t.Fatalf("restore reopened ownership: %d, %v", n, err)
	}
	if gone, err := st.NativeRetracted([]int64{2}); err != nil || gone {
		t.Fatal("still hidden", err)
	}
}

func TestV10VisibilityUpgradeAndPromptIsolation(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	st := openNativeTestStore(t, home)
	if _, err := st.db.Exec("DROP INDEX native_origin_hidden; ALTER TABLE native_origins DROP COLUMN hidden; PRAGMA user_version=10;"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	prompt, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := prompt.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 10 {
		t.Fatal("hook ran migration", err)
	}
	prompt.Close()
	after := openNativeTestStore(t, home)
	if err := after.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != currentSchemaVersion {
		t.Fatal("migration missing", err)
	}
	if _, err := after.NativeRetracted([]int64{1}); err != nil {
		t.Fatal(err)
	}
}
