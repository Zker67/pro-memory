package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestNativeUpgradePreservesLegacyWALAndProfiles(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home #测试")
	path := config.StateDBPath(home)
	st, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if cut, err := st.GetWatermark("native_cutover"); err != nil || cut != "" {
		t.Fatalf("fresh store cutover=%q, err=%v", cut, err)
	}
	for _, src := range []string{GlobalProfilePath(home), ProjectNotesPath(home, "project"), config.CredentialsPath(home)} {
		if err := os.MkdirAll(filepath.Dir(src), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`PRAGMA wal_autocheckpoint=0;
		PRAGMA user_version=8;
		INSERT INTO sync_jobs(source,messages,retry_at) VALUES('wake','pending',-1);
		INSERT INTO capture_queue(host,text,created_at) VALUES('claude','queued',1)`); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("expected WAL, err=%v", err)
	}
	hook, err := OpenForHook(home, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.SetWatermark("recall", "ok"); err != nil {
		t.Fatal(err)
	}
	hook.Close()
	if _, err := os.Stat(filepath.Join(home, "backups")); !os.IsNotExist(err) {
		t.Fatalf("hook generated a backup: %v", err)
	}
	start := time.Now().Unix()
	current, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if err := current.BackupBeforeNative(); err != nil {
		t.Fatal(err)
	}
	var cut int64
	if err := current.db.QueryRow("SELECT cursor FROM watermarks WHERE source='native_cutover'").Scan(&cut); err != nil || cut < start {
		t.Fatalf("missing cutover %d, err=%v", cut, err)
	}
	backups, err := filepath.Glob(filepath.Join(home, "backups", "before-native-v9-*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups=%v err=%v", backups, err)
	}
	backup := backups[0]
	for _, dst := range []string{GlobalProfilePath(backup), ProjectNotesPath(backup, "project")} {
		if data, err := os.ReadFile(dst); err != nil || string(data) != "example" {
			t.Fatalf("missing profile %s: %v", dst, err)
		}
	}
	if _, err := os.Stat(config.CredentialsPath(backup)); !os.IsNotExist(err) {
		t.Fatalf("credentials copied: %v", err)
	}
	snapshot, err := sql.Open("sqlite", config.StateDBPath(backup))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	for query, want := range map[string]string{
		"PRAGMA user_version":                                           "8",
		"SELECT messages FROM sync_jobs WHERE retry_at=-1":              "pending",
		"SELECT text FROM capture_queue WHERE processed=0":              "queued",
		"SELECT cursor FROM watermarks WHERE source='recall'":           "ok",
		"SELECT count(*) FROM watermarks WHERE source='native_cutover'": "0",
		"PRAGMA integrity_check":                                        "ok",
	} {
		var value string
		if err := snapshot.QueryRow(query).Scan(&value); err != nil || value != want {
			t.Fatalf("backup %q got %q: %v", query, value, err)
		}
	}
}

func TestNativeBackupFailureBlocksUpgrade(t *testing.T) {
	home := t.TempDir()
	path := config.StateDBPath(home)
	st, err := Open(home, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.db.Exec("PRAGMA user_version=8"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(GlobalProfilePath(home), 0700); err != nil {
		t.Fatal(err)
	}
	if upgraded, err := Open(home, path); err == nil {
		upgraded.Close()
		t.Fatal("upgraded without backing up invalid profile")
	}
	var version int
	if err := st.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 8 {
		t.Fatalf("version %d, err=%v", version, err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "backups"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial backup survived: %v %v", entries, err)
	}
}
