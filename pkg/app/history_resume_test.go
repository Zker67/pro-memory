package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestHistoryResumeRechecksOriginAndChoice(t *testing.T) {
	svc, home := openTest(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "CODEX_HOME": ""} {
		t.Setenv(k, v)
	}
	root := filepath.Join(home, ".codex")
	rel := filepath.Join("sessions", "thread.jsonl")
	file := filepath.Join(root, rel)
	project := filepath.Join(home, "project with spaces & $")
	for _, d := range []string{project, filepath.Dir(file)} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"codex": root}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const sid = "01000000-0000-7000-8000-000000000001"
	f := store.NativeFile{Key: "codex-test", RelativePath: rel, Stamp: historysource.FileStamp(info) + "|version"}
	m := store.NativeMessage{Host: "codex", Root: root, Session: sid, UID: "user", TS: 100, Role: "user", CWD: project, Body: "question", Status: "history"}
	if _, _, err := svc.st.CommitNative(ctx, f, []store.NativeMessage{m}); err != nil {
		t.Fatal(err)
	}
	page, err := svc.History(ctx, HistoryFilter{Host: "codex"})
	if err != nil || len(page.Threads) != 1 {
		t.Fatal(err)
	}
	thread := page.Threads[0]
	thread.Project = home // A display field must not be able to redirect a launch.
	thread.Source = "Codex Desktop"
	list := []resumeTarget{{id: "console", kind: "terminal"}, {id: "cursor", kind: "ide"}, {id: "codex", kind: "desktop"}}
	started := 0
	p := resumePlatform{func(string, HistoryActions) []resumeTarget { return list }, func(dst resumeTarget, a HistoryActions) error {
		if _, dir := historysource.CheckedOrigin(a); dir != project || a.ResumeCommand != "codex resume "+sid || a.ResumeLink != "codex://threads/"+sid || dst != list[started] {
			t.Fatal(dst, a)
		}
		started++
		return nil
	}}
	menu, err := svc.resumeMenu(ctx, thread, p.targets)
	if err != nil || started != 0 || len(menu.Choices) != 3 || menu.Project != project || menu.Preferred("missing", "cursor") != 2 || menu.Preferred("cursor", "") != 1 {
		t.Fatal(menu, err)
	}
	for i, c := range menu.Choices {
		clip, err := svc.launchHistory(ctx, thread, c, p)
		if err != nil || (i == 1) != (clip == menu.Command) || i != 1 && clip != "" {
			t.Fatal(i, clip, err)
		}
	}
	if started != 3 {
		t.Fatal(started)
	}
	menu.Key = "codex/cli"
	if menu.Preferred("removed", "cursor") != 1 || menu.Preferred("", "") != 0 {
		t.Fatal(menu)
	}
	refuse := func(choice HistoryResumeChoice) {
		t.Helper()
		if _, err := svc.launchHistory(ctx, thread, choice, p); err == nil || started != 3 {
			t.Fatal("stale launch", err)
		}
	}
	choice := menu.Choices[0]
	fake := choice
	fake.ID = "unknown"
	refuse(fake)
	list[0].client = "different"
	refuse(choice)
	list[0].client = ""
	t.Setenv("CODEX_HOME", filepath.Join(home, "other"))
	other, err := svc.resumeMenu(ctx, thread, p.targets)
	if err != nil || len(other.Choices) != 0 || other.Command == "" || other.Notice == "" {
		t.Fatal(other, err)
	}
	refuse(choice)
	t.Setenv("CODEX_HOME", "")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.launchHistory(cancelled, thread, choice, p); err == nil || started != 3 {
		t.Fatal("cancelled launch")
	}
	probe := p.targets
	p.targets = func(host string, a HistoryActions) []resumeTarget {
		old := cfg.Collector.Roots["codex"]
		delete(cfg.Collector.Roots, "codex")
		if err := config.Save(svc.Home(), cfg); err != nil {
			t.Fatal(err)
		}
		cfg.Collector.Roots["codex"] = old
		return probe(host, a)
	}
	refuse(choice)
	p.targets = probe
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("a different session"), 0600); err != nil {
		t.Fatal(err)
	}
	refuse(choice)
	delete(cfg.Collector.Roots, "codex")
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.launchHistory(ctx, thread, choice, p); !errors.Is(err, ErrHistoryUnavailable) || started != 3 {
		t.Fatal("revoked", err)
	}
}

func TestHistoryResumeSidecarChange(t *testing.T) {
	svc, base := openTest(t)
	t.Setenv("HOME", base)
	t.Setenv("USERPROFILE", base)
	root := filepath.Join(base, ".kiro", "sessions")
	dir := filepath.Join(root, "workspace", "sess_active")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("session.json", fmt.Sprintf(`{"workspacePaths":[%q]}`, base))
	write("messages.jsonl", fmt.Sprintf(`{"id":"u","timestamp":%d,"payload":{"type":"user","content":"primary"}}
`, time.Now().Unix()-100))
	if _, err := svc.SetConfig("collector.root.kiro", root); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := svc.RescanSource(ctx, "kiro"); err != nil {
		t.Fatal(err)
	}
	page, err := svc.History(ctx, HistoryFilter{Host: "kiro"})
	if err != nil || len(page.Threads) != 1 {
		t.Fatal(page, err)
	}
	p := resumePlatform{
		targets: func(string, HistoryActions) []resumeTarget { return []resumeTarget{{id: "terminal", kind: "terminal"}} },
		start:   func(resumeTarget, HistoryActions) error { t.Fatal("stale sidecar launched"); return nil },
	}
	thread := page.Threads[0]
	menu, err := svc.resumeMenu(ctx, thread, p.targets)
	if err != nil || len(menu.Choices) != 1 {
		t.Fatal(menu, err)
	}
	write("session.json", fmt.Sprintf(`{"workspacePaths":[%q]}`, dir))
	if _, err := svc.launchHistory(ctx, thread, menu.Choices[0], p); err == nil {
		t.Error("old workspace was accepted")
	}
}

func TestHistoryResumeAlmaBackupIsManual(t *testing.T) {
	svc, home := openTest(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	root := SuggestedSourceRoots("alma")[0]
	rel := filepath.Join("exports", "backup.json")
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("backup"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetConfig("collector.root.alma", root); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	f := store.NativeFile{Key: "export", RelativePath: rel, Stamp: historysource.FileStamp(info)}
	m := store.NativeMessage{Host: "alma", Root: root, Session: "thread1", UID: "alma-user", TS: 123, Role: "user", Body: "content", Status: "history"}
	if _, _, err := svc.st.CommitNative(ctx, f, []store.NativeMessage{m}); err != nil {
		t.Fatal(err)
	}
	page, err := svc.History(ctx, HistoryFilter{Host: "alma"})
	if err != nil || len(page.Threads) != 1 {
		t.Fatal(page, err)
	}
	menu, err := svc.resumeMenu(ctx, page.Threads[0], func(string, HistoryActions) []resumeTarget { t.Fatal("backup discovered a desktop"); return nil })
	if err != nil || len(menu.Choices) != 0 || menu.Link == "" || menu.Notice == "" {
		t.Fatal(menu, err)
	}
}
