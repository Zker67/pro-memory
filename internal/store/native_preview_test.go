package store

import (
	"path/filepath"
	"testing"
)

func TestNativePreviewUpgradeKeepsDispatchOwnership(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "state.db")
	st := openNativeTestStore(t, home)
	if _, err := st.db.Exec(`DROP TABLE native_origins;
  CREATE TABLE native_origins(file_key TEXT NOT NULL,uid TEXT NOT NULL,PRIMARY KEY(file_key,uid)) WITHOUT ROWID;
  ALTER TABLE native_messages DROP COLUMN body_source;
  PRAGMA user_version=9;
  INSERT INTO native_messages(uid,host,root,session,ts,status) VALUES('u','codex','test','s',1,'queued');
  INSERT INTO native_origins(file_key,uid) VALUES('f','u');
  INSERT INTO native_files(file_key,stamp,revision) VALUES('f','original',1);
  INSERT INTO watermarks(source,cursor,updated_at) VALUES('native_cutover','123',123);`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	hook, err := OpenForPrompt(home, path)
	if err != nil {
		t.Fatal(err)
	}
	var ver int
	if err := hook.db.QueryRow("PRAGMA user_version").Scan(&ver); err != nil || ver != 9 {
		t.Fatal("foreground attempted migration", err)
	}
	hook.Close()
	after := openNativeTestStore(t, home)
	if cut, err := after.GetWatermark("native_cutover"); err != nil || cut != "123" {
		t.Fatal("cutover changed", err)
	}
	f, err := after.NativeProgress(t.Context(), "f")
	if err != nil || f.Revision != 1 || f.Stamp != "original" {
		t.Fatal("checkpoint lost", err)
	}
	m := NativeMessage{UID: "u", Host: "codex", Root: "test", Session: "s", TS: 1, Status: "pending", Body: "fresh"}
	if n, _, err := after.CommitNative(t.Context(), f, []NativeMessage{m}); err != nil || n != 0 {
		t.Fatal("replayed owned turn", err)
	}
	var status string
	if err := after.db.QueryRow("SELECT status FROM native_messages WHERE uid='u'").Scan(&status); err != nil || status != "queued" {
		t.Fatal("job ownership lost", err)
	}
}

func TestScanRestoresConnectionDurability(t *testing.T) {
	st := openNativeTestStore(t, t.TempDir())
	if _, err := st.db.Exec("PRAGMA synchronous=FULL"); err != nil {
		t.Fatal(err)
	}
	finish, err := st.BeginNativeScan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	var level int
	if err := st.db.QueryRow("PRAGMA synchronous").Scan(&level); err != nil || level != 2 {
		t.Fatalf("durability after scan: %d (%v)", level, err)
	}
}
