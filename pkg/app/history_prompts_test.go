package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestPromptTranscriptScopeAndPaging(t *testing.T) {
	svc, root := openTest(t)
	ctx := t.Context()
	dir, project := filepath.Join(root, "source"), filepath.Join(root, "repo")
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"codex": dir}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	rows := []store.NativeMessage{
		{Role: "user", Body: "target inherited", Owner: "parent", Branch: "side"},
		{Role: "user", Body: "target first"},
		{Role: "assistant", Body: "target reply"},
		{Role: "user", Body: "target task", Subagent: true},
		{Role: "user", Body: "middle", Owner: "thread"},
		{Role: "user", Body: "target other project", CWD: root},
		{Role: "user", Body: "TARGET last", Branch: "side"},
		{Role: "assistant", Body: "assistant only", Session: "assistant"},
	}
	for i := range rows {
		m := &rows[i]
		if m.Session == "" {
			m.Session = "thread"
		}
		if m.CWD == "" {
			m.CWD = project
		}
		m.Host, m.Root, m.Status = "codex", dir, "history"
		m.UID, m.TS = fmt.Sprintf("m%d", i), 100+int64(i)
	}
	if _, _, err := svc.st.CommitNative(ctx, store.NativeFile{Key: "fixture", Stamp: "ok"}, rows); err != nil {
		t.Fatal(err)
	}
	page, err := svc.History(ctx, HistoryFilter{Project: project})
	if err != nil || len(page.Threads) != 2 {
		t.Fatalf("threads: %+v, %v", page, err)
	}
	threads := make(map[string]HistoryThread)
	for _, thread := range page.Threads {
		threads[thread.Session] = thread
	}
	thread := threads["thread"]
	full, err := svc.Transcript(ctx, thread, "", 0, 0, 16)
	if err != nil || len(full.Messages) != 6 || full.Messages[0].Owner != "parent" || full.Messages[0].Branch != "side" || !full.Messages[3].Subagent {
		t.Fatalf("full context lost ancestry: %+v, %v", full, err)
	}
	first, err := svc.PromptTranscript(ctx, thread, "target", 0, 0, 2)
	if err != nil || first.Total != 3 || first.Hits != 2 || first.HitIndex != 1 || len(first.Messages) != 2 ||
		first.Messages[0].Body != "target first" || first.Messages[1].Body != "middle" || first.NextHit != full.Messages[5].ID {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	last, err := svc.PromptTranscript(ctx, thread, "target", first.NextHit, 0, 2)
	if err != nil || last.Offset != 2 || last.HitIndex != 2 || len(last.Messages) != 1 ||
		last.Messages[0].Body != "TARGET last" || last.PrevHit != first.Messages[0].ID || last.NextHit != 0 {
		t.Fatalf("last hit: %+v, %v", last, err)
	}
	if _, err := svc.PromptTranscript(ctx, thread, "target", full.Messages[2].ID, 0, 2); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("assistant anchor accepted: %v", err)
	}
	if empty, err := svc.PromptTranscript(ctx, threads["assistant"], "assistant", 0, 0, 2); err != nil || empty.Total != 0 || empty.Hits != 0 {
		t.Fatalf("assistant-only thread: %+v, %v", empty, err)
	}
	cfg.Hosts.Disabled = []string{"codex"}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	if prompts, err := svc.PromptTranscript(ctx, thread, "", 0, 0, 2); err != nil || prompts.Total != first.Total {
		t.Fatalf("disabled Hook blocked questions: %+v, %v", prompts, err)
	}
	delete(cfg.Collector.Roots, "codex")
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PromptTranscript(ctx, thread, "", 0, 0, 2); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("revoked grant accepted: %v", err)
	}
}
