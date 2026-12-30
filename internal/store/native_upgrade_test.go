package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConcurrentNativeClockFreezesOnce(t *testing.T) {
	home := t.TempDir()
	a, b := openNativeTestStore(t, home), openNativeTestStore(t, home)
	start := make(chan struct{})
	results := make(chan int64, 2)
	for i, st := range []*Store{a, b} {
		go func() {
			<-start
			got, err := st.FreezeNativeClock(t.Context(), "same", int64(i+1))
			if err != nil {
				t.Error(err)
			}
			results <- got
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != second || (first != 1 && first != 2) {
		t.Fatalf("divergent grant boundaries: %d and %d", first, second)
	}
	if later, err := b.FreezeNativeClock(t.Context(), "same", 3); err != nil || later != first {
		t.Fatalf("grant clock changed: %d %v", later, err)
	}
	if other, err := b.FreezeNativeClock(t.Context(), "other", 4); err != nil || other != 4 {
		t.Fatalf("unrelated grant inherited cutoff: %d %v", other, err)
	}
}

func TestConcurrentNativeUpgrade(t *testing.T) {
	for _, version := range []int{8, 9, 10, 11} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "state.db")
			st := openNativeTestStore(t, home)
			exec := func(script string) {
				t.Helper()
				if _, err := st.db.Exec(script); err != nil {
					t.Fatal(err)
				}
			}
			exec(`DROP TABLE history_metadata;
				INSERT INTO facts(id,scope,content,created_at,updated_at) VALUES('fact','global','kept',1,1);
				INSERT INTO watermarks(source,cursor,updated_at) VALUES('wake','456',1);
				INSERT INTO capture_queue(host,text,processed,created_at) VALUES('codex','pending',0,1),('codex','owned',1,2);
				INSERT INTO sync_jobs(source,messages,retry_at) VALUES('wake','paused',-1),('auto','retry',123),('hook','uncertain',-2);`)
			if version == 8 {
				exec("DROP TABLE native_legacy; DROP TABLE native_origins; DROP TABLE native_messages; DROP TABLE native_files; DROP TABLE history_flags")
			} else {
				exec(`INSERT INTO native_messages(uid,host,session,ts,status,body_source) VALUES('u','codex','s',1,'queued','f');
					INSERT INTO native_origins(file_key,message_row) SELECT 'f',id FROM native_messages;
					INSERT INTO watermarks(source,cursor,updated_at) VALUES('native_cutover','123',123);`)
				switch version {
				case 9:
					exec(`DROP TABLE native_origins;
						CREATE TABLE native_origins(file_key TEXT NOT NULL,uid TEXT NOT NULL,PRIMARY KEY(file_key,uid)) WITHOUT ROWID;
						INSERT INTO native_origins(file_key,uid) VALUES('f','u');
						ALTER TABLE native_messages DROP COLUMN body_source`)
				case 10:
					exec("DROP INDEX native_origin_hidden; ALTER TABLE native_origins DROP COLUMN hidden")
				}
			}
			exec(fmt.Sprintf("PRAGMA user_version=%d", version))
			// Leave WAL readers free to see the old schema while migrations
			// queue at the writer. All four must tolerate the winning opener.
			exec("BEGIN IMMEDIATE")
			const readers = 4
			results := make(chan error, readers)
			for range readers {
				go func() {
					opened, err := Open(home, path)
					if err == nil {
						err = opened.Close()
					}
					results <- err
				}()
			}
			if version == 9 {
				// Rebuilding a large preview origin table can exceed the
				// normal store contention budget.
				time.Sleep(450 * time.Millisecond)
			} else {
				time.Sleep(40 * time.Millisecond)
			}
			exec("ROLLBACK")
			for range readers {
				if err := <-results; err != nil {
					t.Error(err)
				}
			}
			cut, err := st.GetWatermark("native_cutover")
			if err != nil || cut == "" || (version > 8 && cut != "123") {
				t.Fatalf("wrong cutover %q: %v", cut, err)
			}
			check := openNativeTestStore(t, home)
			for query, want := range map[string]string{
				"PRAGMA user_version":                                           fmt.Sprint(currentSchemaVersion),
				"PRAGMA integrity_check":                                        "ok",
				"SELECT cursor FROM watermarks WHERE source='wake'":             "456",
				"SELECT cursor FROM watermarks WHERE source='native_cutover'":   cut,
				"SELECT content FROM facts WHERE id='fact' AND status='active'": "kept",
				"SELECT text FROM capture_queue WHERE processed=1":              "owned",
				"SELECT text FROM capture_queue WHERE processed=0":              "pending",
				"SELECT messages FROM sync_jobs WHERE retry_at=-1":              "paused",
				"SELECT messages FROM sync_jobs WHERE retry_at=123":             "retry",
				"SELECT messages FROM sync_jobs WHERE retry_at=-2":              "uncertain",
				"SELECT count(*) FROM sync_jobs":                                "3",
			} {
				var got string
				if err := check.db.QueryRow(query).Scan(&got); err != nil || got != want {
					t.Errorf("%s = %q, want %q: %v", query, got, want, err)
				}
			}
			if version == 8 {
				backups, err := filepath.Glob(filepath.Join(home, "backups", "before-native-v9-*"))
				if err != nil || len(backups) != 1 {
					t.Fatalf("expected one legacy snapshot, got %d: %v", len(backups), err)
				}
			} else {
				if _, err := os.Stat(filepath.Join(home, "native-migration.lock")); !os.IsNotExist(err) {
					t.Fatal("preview upgrade touched the legacy migration lock", err)
				}
				var n int
				if err := check.db.QueryRow(`SELECT count(*) FROM native_messages m JOIN native_origins o ON m.id=o.message_row
					WHERE m.uid='u' AND m.status='queued' AND m.body_source='f' AND o.file_key='f' AND o.hidden=0`).Scan(&n); err != nil || n != 1 {
					t.Fatalf("native ownership lost: %d %v", n, err)
				}
			}
		})
	}
}
