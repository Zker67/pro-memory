package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestHistoryLiveAuthorization(t *testing.T) {
	svc, root := openTest(t)
	ctx := t.Context()
	oldRoot, newRoot := filepath.Join(root, "source1"), filepath.Join(root, "source2")
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"codex": oldRoot}
	save := func() {
		t.Helper()
		// Simulate changes made by another process, bypassing the GUI cache.
		if err := config.Save(svc.Home(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	save()
	for _, dir := range []string{oldRoot, newRoot} {
		uid := filepath.Base(dir)
		_, _, err := svc.st.CommitNative(ctx, store.NativeFile{Key: uid, Stamp: "ok"}, []store.NativeMessage{
			{UID: uid, Host: "codex", Root: dir, Session: "same", CWD: dir, Role: "user", Body: uid, TS: 100, Status: "history"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	list := func() HistoryPage {
		t.Helper()
		p, err := svc.History(ctx, HistoryFilter{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := list()
	if p.Total != 1 || len(p.Threads) != 1 || p.Threads[0].Title != "source1" {
		t.Fatalf("authorized root: %+v", p)
	}
	selected := p.Threads[0]
	if page, err := svc.Transcript(ctx, selected, "", 0, 0, 20); err != nil || len(page.Messages) != 1 || page.Messages[0].Body != "source1" {
		t.Fatalf("authorized context: %+v %v", page, err)
	}
	hidden := func() {
		t.Helper()
		if p := list(); p.Total != 0 || len(p.Projects) != 0 || len(p.Threads) != 0 {
			t.Fatalf("unauthorized metadata: %+v", p)
		}
		if tr, err := svc.Transcript(ctx, selected, "", 0, 0, 20); !errors.Is(err, ErrHistoryUnavailable) || tr.Total != 0 {
			t.Fatalf("unauthorized detail: %+v %v", tr, err)
		}
	}
	cfg.Hosts.Disabled = []string{"codex"}
	save()
	if p := list(); p.Total != 1 || len(p.Threads) != 1 || p.Threads[0].Title != "source1" {
		t.Fatalf("disabled Hook hid history: %+v", p)
	}
	if tr, err := svc.Transcript(ctx, selected, "", 0, 0, 20); err != nil || tr.Total != 1 {
		t.Fatalf("disabled Hook blocked transcript: %+v %v", tr, err)
	}
	cfg.Hosts.Disabled = nil
	cfg.Collector.Mode = "off"
	save()
	hidden()
	cfg.Collector.Mode = "native"
	cfg.Service.Enabled = false
	save()
	hidden()
	cfg.Service.Enabled = true
	delete(cfg.Collector.Roots, "codex")
	save()
	hidden()
	cfg.Collector.Roots["codex"] = newRoot
	save()
	if p := list(); p.Total != 1 || p.Threads[0].Title != "source2" {
		t.Fatalf("changed directory: %+v", p)
	}
	if tr, err := svc.Transcript(ctx, selected, "", 0, 0, 20); !errors.Is(err, ErrHistoryUnavailable) || tr.Total != 0 {
		t.Fatalf("stale selection: %+v %v", tr, err)
	}

	got, err := readHistory(ctx, svc, func(st *store.Store, roots map[string]string) (HistoryPage, error) {
		p, err := st.History(ctx, roots, HistoryFilter{})
		delete(cfg.Collector.Roots, "codex")
		save()
		return p, err
	})
	if !errors.Is(err, ErrHistoryUnavailable) || got.Total != 0 || len(got.Projects) != 0 {
		t.Fatalf("scope changed during query: %+v %v", got, err)
	}
	if err := os.WriteFile(config.ConfigPath(svc.Home()), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.History(ctx, HistoryFilter{}); err == nil || got.Total != 0 {
		t.Fatalf("unreadable config: %+v %v", got, err)
	}
}
