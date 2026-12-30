package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

func refreshTest(t *testing.T) (*Service, string) {
	t.Helper()
	svc, base := openTest(t)
	for _, host := range []string{"codex", "claude"} {
		if err := clients.Write(filepath.Join(base, host), host, base, "question "+host, "reply", time.Now().Unix()-120); err != nil {
			t.Fatal(err)
		}
	}
	_, err := svc.SetConfigs([][2]string{
		{"collector.root.codex", filepath.Join(base, "codex")},
		{"collector.root.claude", filepath.Join(base, "claude")},
		{"collector.history", "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, base
}

func TestRefreshSourcesScopeProgressAndErrors(t *testing.T) {
	svc, base := refreshTest(t)
	ctx := t.Context()
	before := svc.Fingerprint()
	result, err := svc.RefreshSources(ctx, "codex", func(p SourceProgress) {
		if p.Host != "codex" || p.Total != 1 || p.Index != 1 {
			t.Fatalf("unexpected progress %+v", p)
		}
		if svc.Fingerprint() == before {
			t.Fatal("scan start invisible to desktop")
		}
		ss, err := svc.SyncStatus()
		if err != nil {
			t.Fatal(err)
		}
		var active []string
		for _, src := range ss.Sources {
			if src.State == "scanning" {
				active = append(active, src.Host)
			}
		}
		if !slices.Equal(active, []string{"codex"}) {
			t.Fatalf("active %v", active)
		}
		if err := svc.RescanSource(ctx, "codex"); !errors.Is(err, ErrScanBusy) {
			t.Fatalf("duplicate scan: %v", err)
		}
	})
	if err != nil || result.Sources != 1 || result.Added != 2 || len(result.Failed) != 0 {
		t.Fatalf("one source %+v %v", result, err)
	}
	if p, err := svc.History(ctx, HistoryFilter{}); err != nil || p.Total != 1 || p.Threads[0].Host != "codex" {
		t.Fatal("read unrelated source")
	}
	if _, err := svc.SetConfig("collector.root.gemini", filepath.Join(base, "missing")); err != nil {
		t.Fatal(err)
	}
	var progress []SourceProgress
	result, err = svc.RefreshSources(ctx, "", func(p SourceProgress) { progress = append(progress, p) })
	if !slices.Equal(progress, []SourceProgress{{"codex", 1, 3}, {"claude", 2, 3}, {"gemini", 3, 3}}) {
		t.Fatal(progress)
	}
	if err != nil || result.Sources != 3 || result.Added != 2 || !slices.Equal(result.Failed, []string{"gemini"}) {
		t.Fatalf("all sources %+v %v", result, err)
	}
	if again, err := svc.RefreshSources(ctx, "", nil); err != nil || again.Added != 0 {
		t.Fatalf("repeat %+v %v", again, err)
	}
	if ss, err := svc.SyncStatus(); err != nil || ss.PendingCaptures != 0 || ss.PendingJobs != 0 {
		t.Fatal("history refresh triggered extraction", err)
	}
}

func TestRefreshSourcesCancelledOrRevoked(t *testing.T) {
	svc, _ := refreshTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result, err := svc.RefreshSources(ctx, "", func(p SourceProgress) {
		if p.Index == 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || result.Added != 2 {
		t.Fatalf("cancel %+v %v", result, err)
	}
	result, err = svc.RefreshSources(t.Context(), "claude", func(p SourceProgress) {
		if _, err := svc.SetConfig("collector.root.claude", ""); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, errScanGrant) || result.Sources != 0 {
		t.Fatalf("revocation %+v %v", result, err)
	}
	if n, err := svc.History(t.Context(), HistoryFilter{}); err != nil || n.Total != 1 || n.Threads[0].Host != "codex" {
		t.Fatal("lost committed data")
	}
	if err := svc.RescanSource(t.Context(), ""); err == nil {
		t.Fatal("empty grant must not scan all from settings")
	}
}

func TestWatchBatchAfterManualRefresh(t *testing.T) {
	svc, base := refreshTest(t)
	path := filepath.Join(base, "codex", "sessions", "sample-codex.jsonl")
	cfg := svc.Config()
	type observed struct {
		added int
		err   error
	}
	finished := make(chan observed, 1)
	refresh, err := svc.RefreshSources(t.Context(), "", func(p SourceProgress) {
		if p.Host != "claude" {
			return
		}
		// A late update to a directory the manual scan has already passed.
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString(`{"type":"event_msg","timestamp":"2024-09-20T12:15:14Z","payload":{"type":"user_message","message":"late question"}}` + "\n")
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		go func() {
			r, err := svc.scanWatchBatch(t.Context(), svc.st, cfg, []string{path})
			finished <- observed{r.Added, err}
		}()
	})
	if err != nil || refresh.Added != 4 {
		t.Fatalf("manual %+v %v", refresh, err)
	}
	select {
	case result := <-finished:
		if result.err != nil || result.added != 1 {
			t.Fatalf("watch %+v", result)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("blocked watch batch")
	}
	if again, err := svc.scanWatchBatch(t.Context(), svc.st, cfg, nil); err != nil || again.Added != 0 {
		t.Fatalf("repeated %+v %v", again, err)
	}
}

func TestInitialWatchProgressAndLateRevocation(t *testing.T) {
	svc, _ := refreshTest(t)
	ctx := t.Context()
	dbPath := config.StateDBPath(svc.Home())
	reader, err := store.Open(svc.Home(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	// Hold a write reservation on the isolated database. The first scan
	// must be observable before its first checkpoint has been committed.
	lock, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	lock.SetMaxOpenConns(1)
	if _, err = lock.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	locked := true
	done := make(chan struct{})
	var scanErr error
	cfg := svc.Config()
	go func() {
		defer close(done)
		_, scanErr = svc.scanWatchBatch(ctx, reader, cfg, nil)
	}()
	defer func() {
		if locked {
			_, _ = lock.Exec("ROLLBACK")
		}
		<-done
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, err := svc.SyncStatus()
		if err != nil {
			t.Fatal(err)
		}
		active := 0
		for _, src := range status.Sources {
			if src.State == "scanning" {
				active++
			}
		}
		if active == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("initial watch not visible")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := lock.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	locked = false
	<-done
	if scanErr != nil {
		t.Fatal(scanErr)
	}
	s, err := svc.SyncStatus()
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range s.Sources {
		if (src.Host == "codex" || src.Host == "claude") && src.State != "ok" {
			t.Fatalf("watch completion %+v", src)
		}
	}
	result, err := svc.RefreshSources(ctx, "", func(p SourceProgress) {
		if p.Index == 2 {
			if _, err := svc.SetConfig("collector.root.codex", ""); err != nil {
				t.Fatal(err)
			}
		}
	})
	if !errors.Is(err, errScanGrant) || result.Sources != 0 {
		t.Fatalf("revoked counts leaked %+v %v", result, err)
	}
}
