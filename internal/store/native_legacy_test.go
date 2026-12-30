package store

import (
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
)

func TestLegacyLinksReconsiderLateAccountsAndProjects(t *testing.T) {
	st := openNativeTestStore(t, t.TempDir())
	a := filepath.Join(t.TempDir(), "project")
	event := QueuedEvent{Host: "claude", SessionID: "reused", Text: "shared text", CreatedAt: 100, ProjectRoot: a, ProjectKey: project.FromRoot(a).Key}
	if err := st.EnqueueCapture(event); err != nil {
		t.Fatal(err)
	}
	add := func(uid, host, dir string) {
		t.Helper()
		m := NativeMessage{UID: uid, Host: host, Root: host, Session: event.SessionID, Role: "user", Body: event.Text,
			CWD: dir, TS: 102, Status: "history"}
		if _, _, err := st.CommitNative(t.Context(), NativeFile{Key: uid, Stamp: "done"}, []NativeMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string, pending int64) {
		t.Helper()
		for range 2 {
			if err := st.LinkLegacy(t.Context()); err != nil {
				t.Fatal(err)
			}
			var uid string
			if err := st.db.QueryRow("SELECT coalesce(group_concat(uid),'') FROM native_legacy").Scan(&uid); err != nil || uid != want {
				t.Fatalf("legacy links %q, want %q: %v", uid, want, err)
			}
			if n, err := st.PendingCaptureCount(); err != nil || n != pending {
				t.Fatalf("legacy ownership changed: %d %v", n, err)
			}
			var nonHistory int
			if err := st.db.QueryRow("SELECT count(*) FROM native_messages WHERE status!='history'").Scan(&nonHistory); err != nil || nonHistory != 0 {
				t.Fatalf("history requeued: %d %v", nonHistory, err)
			}
		}
	}
	add("b", "claude", a+"-other")
	check("", 1)
	child := project.FromRoot(filepath.Join(a, "nested"))
	if err := st.UpsertProject(child); err != nil {
		t.Fatal(err)
	}
	add("nested", "claude", filepath.Join(child.Root, "src"))
	check("", 1)
	// Simulate a stale link left behind by an older build.
	if _, err := st.db.Exec("INSERT INTO native_legacy SELECT id,'b' FROM capture_queue"); err != nil {
		t.Fatal(err)
	}
	add("a", "claude", filepath.Join(a, "subdir"))
	check("a", 1)
	if err := st.EnqueueCapture(event); err != nil {
		t.Fatal(err)
	}
	check("", 2) // Never choose one of two equal Hook events arbitrarily.
	if _, err := st.db.Exec("UPDATE capture_queue SET processed=1 WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	check("a", 1)
	add("late", config.SourceGrantID("claude", "extra"), a)
	check("", 1)
}
