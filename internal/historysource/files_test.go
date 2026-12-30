package historysource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHistorySourceRejectsEscapesAndLinks(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "chat.jsonl"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := openHistoryRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, rel := range []string{"", ".", "../chat.jsonl", filepath.Join(home, "chat.jsonl"), "chat\n.jsonl", filepath.Join(".pro-memory", "state.db")} {
		if _, e := sourceStat(root, rel); e == nil {
			t.Fatal("unexpected source", rel)
		}
	}
	if err := os.Symlink(filepath.Join(home, "chat.jsonl"), filepath.Join(home, "mirror")); err == nil {
		if _, e := sourceStat(root, "mirror"); e == nil {
			t.Fatal("followed symlink")
		}
	}
}

func TestResumeDatabaseTracksWAL(t *testing.T) {
	root := t.TempDir()
	const name = "threads.db"
	if err := os.WriteFile(filepath.Join(root, name), []byte("db"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	db, err := sourceStat(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	if liveHistoryStamp(dir, name, db) != FileStamp(db) {
		t.Fatal("missing WAL")
	}
	if err := os.WriteFile(filepath.Join(root, name+"-wal"), []byte("update"), 0600); err != nil {
		t.Fatal(err)
	}
	wal, err := sourceStat(dir, name+"-wal")
	if err != nil {
		t.Fatal(err)
	}
	if liveHistoryStamp(dir, name, db) != FileStamp(db)+":"+FileStamp(wal) {
		t.Fatal("ignored WAL")
	}
}
