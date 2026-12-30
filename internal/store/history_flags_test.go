package store

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"testing"
)

func TestHistoryFlagsMetadataAndKeepSelection(t *testing.T) {
	ctx := t.Context()
	st := historyFixture(t)
	roots := map[string]string{"codex": "current", "claude": "other"}
	for _, m := range []NativeMessage{
		{UID: "1", Host: "codex", Root: "current", Session: "one", CWD: "/same", TS: 1, Role: "user", Body: "first question", Status: "pending"},
		{UID: "2", Host: "codex", Root: "current", Session: "one", CWD: "/same", TS: 2, Role: "assistant", Body: "MyProject and answer", Status: "history"},
		{UID: "3", Host: "codex", Root: "current", Session: "one", CWD: "/another", TS: 3, Role: "user", Body: "context switch", Status: "history"},
		{UID: "4", Host: "claude", Root: "other", Session: "one", CWD: "/same", TS: 4, Role: "user", Body: "shared session ID", Status: "history"},
		{UID: "5", Host: "codex", Root: "current", Session: "two", CWD: "/last", TS: 5, Role: "user", Body: "latest", Status: "history"},
		{UID: "6", Host: "codex", Root: "old", Session: "one", CWD: "/secret", TS: 6, Role: "user", Body: "revoked", Status: "history"},
	} {
		if _, _, err := st.CommitNative(ctx, NativeFile{Key: m.UID, Stamp: "complete"}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`INSERT INTO history_metadata(host,root,session,title,model,git_branch,tokens,source)
 VALUES('codex','current','one','阶段 MyProject','model-A','dev',253,'index'),
 ('codex','old','one','unavailable title','hidden','private',654,'hidden');
 INSERT INTO history_flags(host,root,session,favorite,pinned) VALUES('codex','old','one',1,1)`); err != nil {
		t.Fatal(err)
	}
	load := func(f HistoryFilter) HistoryPage {
		t.Helper()
		p, err := st.History(ctx, roots, f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := load(HistoryFilter{Query: "unavailable"}); p.Total != 0 || p.FavoriteCount != 0 {
		t.Fatalf("revoked metadata %+v", p)
	}
	title := load(HistoryFilter{Query: "阶段"}).Threads[0]
	if title.Title != "阶段 MyProject" || title.Model != "model-A" || title.GitBranch != "dev" || title.Tokens != 253 || title.Source != "index" ||
		title.Hits != 0 || title.HitID != 0 || title.Snippet != "first question" || title.Favorite || title.Pinned {
		t.Fatalf("native title only: %+v", title)
	}
	mixed := load(HistoryFilter{Query: "myproject", Project: "/same"}).Threads[0]
	if mixed.Hits != 1 || mixed.HitID == 0 || mixed.Snippet != "MyProject and answer" || mixed.Count != 2 {
		t.Fatalf("matching title must not hide text hits: %+v", mixed)
	}
	if err := st.SetHistoryFlags(ctx, roots, title, true, false); err != nil {
		t.Fatal(err)
	}
	selected := load(HistoryFilter{Limit: 1, KeepHost: "codex", KeepSession: "one"})
	if selected.Offset != 2 || selected.Threads[0].Session != "one" || selected.Threads[0].Host != "codex" || !selected.Threads[0].Favorite || selected.Threads[0].Pinned {
		t.Fatalf("selection did not move to correct page: %+v", selected)
	}
	if page := load(HistoryFilter{Limit: 1, Offset: 1, KeepHost: "codex", KeepSession: "absent"}); page.Offset != 1 || page.Threads[0].Host != "claude" {
		t.Fatalf("absent selection lost offset: %+v", page)
	}
	filtered := load(HistoryFilter{Host: "codex", Project: "/same", Query: "阶段", Favorites: true})
	if filtered.Total != 1 || filtered.FavoriteCount != 1 ||
		!maps.Equal(filtered.HostCounts, map[string]int{"codex": 2, "claude": 1}) ||
		!maps.Equal(filtered.ProjectCounts, map[string]int{"/same": 1, "/another": 1, "/last": 1}) {
		t.Fatalf("filter counts must exclude hidden sessions and count each project once: %+v", filtered)
	}
	if err := st.SetHistoryFlags(ctx, roots, title, false, true); err != nil {
		t.Fatal(err)
	}
	p := load(HistoryFilter{})
	if p.Total != 3 || p.FavoriteCount != 0 || p.ProjectCounts["/same"] != 2 || p.Threads[0].Title != title.Title || !p.Threads[0].Pinned || p.Threads[0].Favorite {
		t.Fatalf("independent pin, star and counts: %+v", p)
	}
	if p := load(HistoryFilter{Favorites: true}); p.Total != 0 {
		t.Fatalf("pin is not a favorite: %+v", p)
	}
	if n, err := st.NativePending(); err != nil || n != 1 {
		t.Fatalf("pending changed: %d %v", n, err)
	}
	path := filepath.Join(st.HomeDir(), "state.db")
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnly(filepath.Dir(path), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	st = reader
	if p := load(HistoryFilter{}); !p.Threads[0].Pinned || p.Threads[0].Favorite {
		t.Fatal("flags did not persist")
	}
}

func TestHistoryIncompleteOriginsAndHiddenFlags(t *testing.T) {
	ctx := t.Context()
	st := historyFixture(t)
	roots := map[string]string{"codex": "root"}
	msg := NativeMessage{UID: "1", Host: "codex", Root: "root", Session: "one", Role: "user", Body: "body", TS: 1, Status: "history"}
	write := func(f NativeFile, batch ...NativeMessage) {
		t.Helper()
		if _, _, err := st.CommitNative(ctx, f, batch); err != nil {
			t.Fatal(err)
		}
	}
	state := func(incomplete bool) HistoryThread {
		t.Helper()
		p, err := st.History(ctx, roots, HistoryFilter{})
		if err != nil || p.Total != 1 || p.Threads[0].Incomplete != incomplete {
			t.Fatalf("incomplete=%v: %+v %v", incomplete, p, err)
		}
		return p.Threads[0]
	}
	write(NativeFile{Key: "a", Stamp: "partial"}, msg)
	thread := state(true)
	write(NativeFile{Key: "b", Stamp: "done"}, msg)
	state(false)
	if err := st.NativeFault(ctx, "b", true); err != nil {
		t.Fatal(err)
	}
	state(true)
	write(NativeFile{Key: "a", Revision: 1, Stamp: "done"}, msg)
	state(false)
	if err := st.SetHistoryFlags(ctx, roots, thread, true, false); err != nil {
		t.Fatal(err)
	}
	write(NativeFile{Key: "a", Revision: 2, Stamp: "done", SnapshotUIDs: []string{}})
	write(NativeFile{Key: "b", Revision: 1, Stamp: "done", SnapshotUIDs: []string{}})
	if err := st.SetHistoryFlags(ctx, roots, thread, true, true); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("updated hidden thread: %v", err)
	}
	p, err := st.History(ctx, roots, HistoryFilter{})
	if err != nil || p.Total != 0 || p.FavoriteCount != 0 || len(p.HostCounts) != 0 || len(p.ProjectCounts) != 0 {
		t.Fatalf("hidden counts: %+v %v", p, err)
	}
}

func TestHistoryMigrationsLeaveHooksReadCompatible(t *testing.T) {
	for _, version := range []int{8, 9, 10, 11} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			home := t.TempDir()
			st := openNativeTestStore(t, home)
			downgrade := `DROP TABLE history_flags; DROP TABLE history_metadata;`
			switch version {
			case 9:
				downgrade += `DROP TABLE native_origins; CREATE TABLE native_origins(file_key TEXT NOT NULL,uid TEXT NOT NULL,PRIMARY KEY(file_key,uid)) WITHOUT ROWID; ALTER TABLE native_messages DROP COLUMN body_source;`
			case 10:
				downgrade += `DROP INDEX native_origin_hidden; ALTER TABLE native_origins DROP COLUMN hidden;`
			}
			if _, err := st.db.Exec(downgrade + fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			for _, open := range []func(string, string) (*Store, error){OpenForHook, OpenForPrompt} {
				hook, err := open(home, filepath.Join(home, "state.db"))
				if err != nil {
					t.Fatal(err)
				}
				var v, n int
				if err = hook.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != version {
					t.Fatalf("hook migrated: %d %v", v, err)
				}
				if err = hook.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name IN ('history_flags','history_metadata')").Scan(&n); err != nil || n != 0 {
					t.Fatal("hook created history schema", err)
				}
				hook.Close()
			}
			after := openNativeTestStore(t, home)
			var v int
			if err := after.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != currentSchemaVersion {
				t.Fatal(v, err)
			}
			if _, err := after.History(t.Context(), map[string]string{"codex": "root"}, HistoryFilter{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
