package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestHistoryToolsAuthorizedSnapshot(t *testing.T) {
	svc, base := openTest(t)
	root := filepath.Join(base, "sessions")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := svc.Config()
	cfg.Collector.Roots = map[string]string{"codex": root}
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	cwd, _ := json.Marshal(base)
	text := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"sample","cwd":%s}}
{"type":"event_msg","payload":{"type":"user_message","message":"visible question"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"x","name":"exec_command","arguments":"PRIVATE"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"x","output":"Exit code: 1\nOutput:\nPRIVATE"}}
`, cwd)
	path := filepath.Join(root, "sample.jsonl")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := svc.RescanSource(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	list := func() HistoryThread {
		page, err := svc.History(ctx, HistoryFilter{Project: base})
		if err != nil || len(page.Threads) != 1 {
			t.Fatal(page, err)
		}
		return page.Threads[0]
	}
	selected := list()
	got, err := svc.HistoryTools(ctx, selected)
	if err != nil || got.Calls != 1 || got.Partial || len(got.Groups) != 1 || got.Groups[0].Failed != 1 {
		t.Fatalf("summary %+v %v", got, err)
	}
	if page, err := svc.History(ctx, HistoryFilter{Query: "PRIVATE"}); err != nil || len(page.Threads) != 0 {
		t.Fatalf("tool data indexed %+v %v", page, err)
	}
	denied := func(thread HistoryThread) {
		t.Helper()
		if got, err := svc.HistoryTools(ctx, thread); !errors.Is(err, ErrHistoryUnavailable) || got.Calls != 0 {
			t.Fatalf("unsafe access %+v %v", got, err)
		}
	}
	altered := selected
	altered.Project = filepath.Join(base, "sibling")
	denied(altered)
	if err := os.WriteFile(path, []byte(text+"{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	denied(selected)
	if err := svc.RescanSource(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HistoryTools(ctx, list()); err != nil {
		t.Fatal(err)
	}
	delete(cfg.Collector.Roots, "codex")
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	denied(selected)
	cfg.Collector.Roots["codex"] = root
	if err := config.Save(svc.Home(), cfg); err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.st.CommitNative(ctx, store.NativeFile{Key: "sibling", Stamp: "ok"}, []store.NativeMessage{{
		UID: "sibling", Host: "codex", Root: root, Session: "sample", TS: 100, Role: "user", Body: "sibling question", CWD: altered.Project, Status: "history",
	}})
	if err != nil {
		t.Fatal(err)
	}
	denied(list())
}
