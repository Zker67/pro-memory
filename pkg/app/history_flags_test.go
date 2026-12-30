package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestSetHistoryFlagsLiveAuthorization(t *testing.T) {
	svc, base := openTest(t)
	root := filepath.Join(base, "sessions")
	ctx := t.Context()
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"codex": root}
	save := func() {
		t.Helper()
		if err := config.Save(svc.Home(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if _, _, err := svc.st.CommitNative(ctx, store.NativeFile{Key: "file", Stamp: "ok"}, []store.NativeMessage{
		{UID: "a", Host: "codex", Session: "s", Root: root, Role: "user", Body: "question", Status: "history", TS: 1},
	}); err != nil {
		t.Fatal(err)
	}
	current := func() HistoryThread {
		t.Helper()
		p, err := svc.History(ctx, HistoryFilter{})
		if err != nil || len(p.Threads) != 1 {
			t.Fatalf("query: %+v %v", p, err)
		}
		return p.Threads[0]
	}
	selected := current()
	cfg.Hosts.Disabled = []string{"codex"}
	save()
	if err := svc.SetHistoryFlags(ctx, selected, true, true); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(){
		func() { cfg.Service.Enabled = false },
		func() { cfg.Service.Enabled = true; cfg.Collector.Mode = "off" },
		func() { cfg.Collector.Mode = "native"; cfg.Collector.Roots["codex"] = filepath.Join(base, "different") },
		func() { delete(cfg.Collector.Roots, "codex") },
	} {
		change()
		save()
		if err := svc.SetHistoryFlags(ctx, selected, false, false); !errors.Is(err, ErrHistoryUnavailable) {
			t.Fatal("accepted revoked selection", err)
		}
	}
	cfg.Collector.Roots["codex"] = root
	save()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := svc.SetHistoryFlags(cancelled, selected, false, false); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored", err)
	}
	if t1 := current(); !t1.Favorite || !t1.Pinned {
		t.Fatal("unauthorized edit changed flags")
	}
}
