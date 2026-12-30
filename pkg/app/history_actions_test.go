package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestHistoryActionsSourceAndAuthorization(t *testing.T) {
	svc, base := openTest(t)
	ctx := t.Context()
	root := filepath.Join(base, ".codex")
	path := filepath.Join(root, "sessions", "chat.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("USERPROFILE", base)
	t.Setenv("HOME", base)
	t.Setenv("CODEX_HOME", "")
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"codex": root}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	const id = "01000000-0000-7000-8000-000000000001"
	m := store.NativeMessage{Host: "codex", Root: root, Session: id, UID: "a", TS: 123, Role: "user", CWD: base, Body: "question", Status: "history"}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	f := store.NativeFile{Key: "f", Stamp: historysource.FileStamp(info) + "|extra", RelativePath: filepath.Join("sessions", "chat.jsonl")}
	if _, _, err := svc.st.CommitNative(ctx, f, []store.NativeMessage{m}); err != nil {
		t.Fatal(err)
	}
	p, err := svc.History(ctx, HistoryFilter{Host: "codex"})
	if err != nil || len(p.Threads) != 1 {
		t.Fatal(err, p)
	}
	thread := p.Threads[0]
	thread.Source = "Desktop; bad"
	a, err := svc.HistoryActions(ctx, thread)
	if err != nil || a.ResumeCommand != "codex resume "+id || a.ResumeLink != "codex://threads/"+id || a.SourcePath != path || a.ModifiedAt <= 123 || a.RetentionWarning != "" {
		t.Fatal(a, err)
	}
	if err := os.WriteFile(path, []byte("replaced with unrelated session"), 0600); err != nil {
		t.Fatal(err)
	}
	a, err = svc.HistoryActions(ctx, thread)
	if err != nil || a.ResumeCommand != "" || a.ResumeLink != "" || !strings.Contains(a.SourceStatus, "变化") {
		t.Fatal(a, err)
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	a, err = svc.HistoryActions(ctx, thread)
	if err != nil || a.SourcePath != "" || a.ResumeCommand != "" || a.ResumeLink != "" || a.SourceStatus == "" {
		t.Fatal(a, err)
	}
	cfg.Collector.Roots["codex"] = filepath.Join(base, "different")
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	if a, err = svc.HistoryActions(ctx, thread); !errors.Is(err, ErrHistoryUnavailable) || a != (HistoryActions{}) {
		t.Fatal(a, err)
	}
}

func TestHistoryActionsMatchTheOriginalAccount(t *testing.T) {
	svc, base := openTest(t)
	ctx := t.Context()
	main, alt := filepath.Join(base, "main"), filepath.Join(base, "second")
	for _, root := range []string{main, alt} {
		if err := clients.Write(root, "claude", base, "question", "answer", time.Now().Unix()-100); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.SetConfigs([][2]string{{"collector.root.claude", main}, {"collector.extra_roots.claude", ExtraRootsValue([]string{alt})}}); err != nil {
		t.Fatal(err)
	}
	if report, err := svc.RefreshSources(ctx, "claude", nil); err != nil || report.Sources != 2 || report.Added != 4 {
		t.Fatal(report, err)
	}
	p, err := svc.History(ctx, HistoryFilter{Host: "claude"})
	if err != nil || len(p.Threads) != 2 {
		t.Fatal(p, err)
	}
	var selected HistoryThread
	for _, thread := range p.Threads {
		root := main
		if thread.Host == SourceGrantID("claude", alt) {
			root = alt
			selected = thread
		}
		a, err := svc.HistoryActions(ctx, thread)
		if err != nil || !strings.HasPrefix(a.SourcePath, root+string(os.PathSeparator)) || a.ResumeCommand != "claude --resume "+thread.Session || a.RetentionWarning != "" {
			t.Fatal(a, err)
		}
	}
	if selected.Host == "" {
		t.Fatal("missing extra account")
	}
	if _, err := svc.SetConfig("collector.extra_roots.claude", ""); err != nil {
		t.Fatal(err)
	}
	if a, err := svc.HistoryActions(ctx, selected); !errors.Is(err, ErrHistoryUnavailable) || a != (HistoryActions{}) {
		t.Fatal(a, err)
	}
}
