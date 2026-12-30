//go:build windows || linux || darwin

package native_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanEqualStatRewrite(t *testing.T) {
	for _, mode := range []string{"sweep", "notification", "truncate", "partial"} {
		t.Run(mode, func(t *testing.T) {
			f := newScanFixture(t)
			padding := fmt.Sprintf("{\"type\":\"other\",\"data\":%q}\n", strings.Repeat("x", 5300))
			first := f.head("stable") + padding + turn("u", "user", "before", f.ts) + padding
			next := strings.Replace(first, "before", "after!", 1)
			if mode == "partial" {
				first += "{"
				next += "\n"
			}
			writeScanFile(t, f.path, first)
			at := time.Now().Add(-time.Hour).Truncate(time.Second)
			touch := func() {
				if err := os.Chtimes(f.path, at, at); err != nil {
					t.Fatal(err)
				}
			}
			touch()
			f.scan(t)
			before := f.check(t, "before")
			time.Sleep(5 * time.Millisecond)
			if mode == "truncate" {
				next = next[:len(next)-len(padding)] + turn("a", "assistant", "tail", f.ts+1)
			}
			writeScanFile(t, f.path, next)
			touch()
			var paths []string
			if mode == "notification" {
				paths = []string{f.path}
			}
			got := f.scan(t, paths...)
			want := []string{"after!"}
			if mode == "truncate" {
				want = append(want, "tail")
			}
			after := f.check(t, want...)
			if before[0].ID != after[0].ID || got.Added != len(want)-1 {
				t.Fatalf("replaced identity: %+v", got)
			}
			if p := f.scan(t); p.Changed != 0 || p.Added != 0 {
				t.Fatal("unnecessary replay", p)
			}
		})
	}
}

func TestScanWALRewriteSameStat(t *testing.T) {
	f := newScanFixture(t)
	f.cfg.Collector.Roots = map[string]string{"opencode": f.root}
	f.save(t)
	path := filepath.Join(f.root, "opencode-next.db")
	db := historyFixtureDB(t, path)
	db.SetMaxOpenConns(1)
	historyFixtureExec(t, db, `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
 CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT);
 CREATE TABLE session_message(id TEXT PRIMARY KEY,session_id TEXT,seq INTEGER,type TEXT,data TEXT,time_created INTEGER);`)
	historyFixtureExec(t, db, `INSERT INTO session VALUES ('s',?)`, f.cwd)
	historyFixtureExec(t, db, `INSERT INTO session_message VALUES ('q','s',1,'user','{"text":"before"}',?)`, f.ts)
	historyFixtureExec(t, db, `PRAGMA wal_checkpoint(RESTART)`)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	touch := func() int64 {
		// Touch only the WAL. The main database must not signal the edit.
		if err := os.Chtimes(path+"-wal", at, at); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	main, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	size := touch()
	if p := f.scan(t); p.Added != 1 {
		t.Fatal(p)
	}
	time.Sleep(5 * time.Millisecond)
	historyFixtureExec(t, db, `UPDATE session_message SET data='{"text":"after!"}'`)
	if got := touch(); got != size {
		t.Fatalf("fixture grew wal %d -> %d", size, got)
	}
	if current, err := os.Stat(path); err != nil || current.Size() != main.Size() || !current.ModTime().Equal(main.ModTime()) {
		t.Fatal("expected unchanged main database", err)
	}
	if p := f.scan(t); p.Added != 0 || p.Changed != 1 {
		t.Fatal("missed WAL rewrite", p)
	}
	after, err := f.st.NativeBatch(f.cfg.Collector.Roots, 10, 0)
	if err != nil || len(after) != 1 || after[0].Body != "after!" {
		t.Fatal(err, after)
	}
	if p := f.scan(t); p.Added != 0 || p.Changed != 0 {
		t.Fatal("replayed WAL", p)
	}
}

// A pre-clock deployment has only size:mtime. Its first compatible pass
// must not replay dormant logs. An event in a different log may interleave
// with an unreported edit before the next sweep.
func TestScanLegacyClockAndAppendedTail(t *testing.T) {
	f := newScanFixture(t)
	stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
	original := f.head("before") + turn("u", "user", "before", f.ts)
	rewrite := func(text string) {
		t.Helper()
		writeScanFile(t, f.path, text)
		if err := os.Chtimes(f.path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	rewrite(original)
	f.scan(t)
	local := historyFixtureDB(t, filepath.Join(f.home, "native.db"))
	historyFixtureExec(t, local, `UPDATE native_files SET stamp=substr(stamp,1,instr(stamp,'|ct=')-1) WHERE instr(stamp,'|ct=')>0`)
	if p := f.scan(t); p.Changed != 0 || p.Skipped != 1 || p.Added != 0 {
		t.Fatal("legacy replay", p)
	}
	time.Sleep(5 * time.Millisecond)
	edited := strings.Replace(original, `"content":"before"`, `"content":"edited"`, 1)
	rewrite(edited)
	other := filepath.Join(filepath.Dir(f.path), "rollout-other.jsonl")
	writeScanFile(t, other, f.head("other"))
	f.scan(t, other)
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	f.st = f.open(t)
	if p := f.scan(t); p.Changed != 1 || p.Added != 0 {
		t.Fatal("missed migrated edit", p)
	}
	f.check(t, "edited")
	tail := turn("a", "assistant", "tail", f.ts+1)
	rewrite(edited + tail[:len(tail)-1])
	f.scan(t)
	f.check(t, "edited")
	rewrite(edited + tail)
	if p := f.scan(t, f.path, f.path); p.Added != 1 {
		t.Fatal("missed completed tail", p)
	}
	f.check(t, "edited", "tail")
	if p := f.scan(t); p.Added != 0 || p.Changed != 0 {
		t.Fatal("completed tail replayed", p)
	}
}

func TestScanSameStatSessionTitle(t *testing.T) {
	f := newScanFixture(t)
	writeScanFile(t, f.path, f.head("one")+turn("u", "user", "question", f.ts))
	index := filepath.Join(f.root, "session_index.jsonl")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	for i, title := range []string{"One", "Two", "New"} {
		writeScanFile(t, index, fmt.Sprintf("{\"id\":\"one\",\"thread_name\":%q}\n", title))
		if err := os.Chtimes(index, at, at); err != nil {
			t.Fatal(err)
		}
		var paths []string
		if i == 1 {
			paths = []string{index}
		}
		if got := f.scan(t, paths...); i > 0 && (got.Changed != 0 || got.Added != 0) {
			t.Fatal("metadata triggered replay", got)
		}
		if got := historyFixtureThread(t, f, "one"); got.Title != title {
			t.Fatalf("title: got %q want %q", got.Title, title)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
