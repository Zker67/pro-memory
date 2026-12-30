package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

func TestNativeWatchLifecycle(t *testing.T) {
	svc, root := openTest(t)
	source := filepath.Join(root, ".codex")
	dir := filepath.Join(source, "sessions", time.Now().Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const session = "01923456-1234-7123-8123-123456789abc"
	path := filepath.Join(dir, "rollout-"+time.Now().Format("2006-01-02T15-04-05")+"-"+session+".jsonl")
	project := filepath.ToSlash(filepath.Join(root, "project"))
	gitRepo(t, project)
	header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", session, project)
	if err := os.WriteFile(path, []byte(header), 0600); err != nil {
		t.Fatal(err)
	}
	appendMessage := func(n int) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = fmt.Fprintf(f, `{"type":"event_msg","timestamp":%q,"payload":{"type":"user_message","message":"Please preserve the native history fixture for project %d."}}`+"\n", time.Now().UTC().Format(time.RFC3339Nano), n)
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	pending := func() int64 {
		t.Helper()
		n, err := svc.st.NativePending()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	waitFor := func(want int64) {
		t.Helper()
		for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			if pending() == want {
				return
			}
		}
		t.Fatalf("pending = %d, want %d", pending(), want)
	}
	cfg := config.Default()
	cfg.Sync.AutoTrigger = false
	cfg.LLM.Provider = "none"
	cfg.Collector.History = true
	cfg.Collector.Roots["codex"] = source
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	appendMessage(1)
	stop := svc.StartNativeWatch()
	t.Cleanup(stop)
	waitFor(1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.watchNative(ctx); !errors.Is(err, syncer.ErrAlreadyRunning) {
		t.Fatalf("second watcher did not yield: %v", err)
	}
	appendMessage(2)
	waitFor(2)
	if status, err := svc.SyncStatus(); err != nil || status.PendingCaptures != 2 {
		t.Fatalf("workbench pending count = %d, err = %v", status.PendingCaptures, err)
	}
	if rows, err := svc.PendingCaptures(1); err != nil || len(rows) != 1 || rows[0].Host != "codex" || !strings.Contains(rows[0].Text, "project 2") {
		t.Fatalf("expected the newest Codex message, got %+v, err = %v", rows, err)
	}
	stop()
	appendMessage(3)
	stopAgain := svc.StartNativeWatch()
	t.Cleanup(stopAgain)
	waitFor(3)
	cfg.Service.Enabled = false
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	appendMessage(4)
	time.Sleep(1500 * time.Millisecond)
	stopAgain()
	if got := pending(); got != 3 {
		t.Fatalf("disabled service changed pending messages to %d", got)
	}
}

func TestNativeWatchClaimsOnlyAuthorizedWork(t *testing.T) {
	svc, root := openTest(t)
	cfg := config.Default()
	cfg.LLM.Provider = "ollama" // command is inspected only, never started
	cfg.Collector.Roots["claude"] = t.TempDir()
	cfg.Hosts.Disabled = []string{"codex"}
	_, _, err := svc.st.CommitNative(context.Background(), store.NativeFile{Key: "file"}, []store.NativeMessage{
		{UID: "message", Host: "codex", Root: root, Session: "test", Role: "user", Body: "hello", Status: "pending"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if svc.claimPending(svc.st, cfg) != nil {
		t.Fatal("unselected source triggered sync")
	}
	cfg.Collector.Roots["codex"] = root // Still allowed to collect with the Hook disabled.
	cfg.Sync.MinNewMessages = 2
	if svc.claimPending(svc.st, cfg) != nil {
		t.Fatal("below-threshold work triggered sync")
	}
	cfg.Sync.MinNewMessages = 1
	lock, err := syncer.AcquireLock(svc.Home())
	if err != nil {
		t.Fatal(err)
	}
	if svc.claimPending(svc.st, cfg) != nil {
		t.Fatal("existing worker was ignored")
	}
	lock.Release()
	cmd := svc.claimPending(svc.st, cfg)
	if cmd == nil || !slices.Equal(cmd.Args[1:], []string{"sync", "--background", "--wait-idle", "--no-scan"}) || !slices.Contains(cmd.Env, config.EnvHome+"="+svc.Home()) {
		t.Fatal("expected a background idle waiter for this home, without a second scan")
	}
	if svc.claimPending(svc.st, cfg) != nil {
		t.Fatal("duplicate worker claimed before the first could start")
	}
}
