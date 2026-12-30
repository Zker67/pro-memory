package collector_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestNativeBatchHonorsGraceAndCurrentGrants(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.Collector.Mode = "native"
	cfg.Collector.Roots = map[string]string{"codex": filepath.Join(home, "sessions #1"), "claude": filepath.Join(home, "sessions #2")}
	cfg.Hosts.Disabled = []string{"claude"}
	now := time.Now()
	turn := func(uid, host, session string, age time.Duration) store.NativeMessage {
		return store.NativeMessage{UID: uid, Host: host, Session: session, Root: cfg.Collector.Roots[host], CWD: home, TS: now.Add(-age).Unix(), Role: "user", Body: "Keep deployment notes for every release", Status: "pending"}
	}
	mature := turn("first", "codex", "same", 5*time.Minute)
	fresh := turn("second", "codex", "same", 10*time.Second)
	child := turn("third", "codex", "child", 5*time.Minute)
	child.Subagent, child.Status = true, "history"
	ancient := turn("fourth", "codex", "ancient", 60*24*time.Hour)
	ancient.Status = "history"
	disabled := turn("fifth", "claude", "same", 5*time.Minute)
	removed := turn("sixth", "codex", "same", 5*time.Minute)
	removed.Root = filepath.Join(home, "previous")
	records := []store.NativeMessage{mature, fresh, child, ancient, disabled, removed}
	for _, key := range []string{"first-log", "rotated-log"} {
		if _, _, err := st.CommitNative(t.Context(), store.NativeFile{Key: key}, records); err != nil {
			t.Fatal(err)
		}
	}
	granted := cfg.Collector.ActiveRoots()
	both, err := st.NativeBatch(granted, 20, 120)
	if err != nil || len(both) != 2 || !slices.ContainsFunc(both, func(m store.NativeMessage) bool { return m.Host == "claude" && m.Root == disabled.Root }) {
		t.Fatalf("disabled hook suppressed selected history: %+v %v", both, err)
	}
	delete(cfg.Collector.Roots, "claude")
	active := cfg.Collector.ActiveRoots()
	due, err := st.NativeBatch(active, 20, 120)
	if err != nil || len(due) != 1 || due[0].TS != mature.TS || due[0].Root != mature.Root {
		t.Fatalf("mature messages: %+v %v", due, err)
	}
	all, err := st.NativeBatch(active, 20, 0)
	if err != nil || len(all) != 2 || all[1].TS != fresh.TS {
		t.Fatalf("zero grace messages: %+v %v", all, err)
	}
	sessions, err := st.NativeSessions(t.Context(), now.Add(-7*24*time.Hour), granted)
	if err != nil || !slices.Equal(sessions["codex"], []string{"same"}) || !slices.Equal(sessions["claude"], []string{"same"}) {
		t.Fatalf("recent primary sessions: %+v %v", sessions, err)
	}
	sessions, err = st.NativeSessions(t.Context(), now.Add(-7*24*time.Hour), active)
	if err != nil || len(sessions) != 1 || !slices.Equal(sessions["codex"], []string{"same"}) {
		t.Fatalf("active grant sessions: %+v %v", sessions, err)
	}
}
