package historysource_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestToolsSourceSupport(t *testing.T) {
	for _, source := range config.Sources() {
		want := source.ID != "trae_cn" && source.ID != "copilot"
		for _, id := range []string{source.ID, source.ID + "@secondary"} {
			if historysource.ToolsSupported(id) != want {
				t.Errorf("unexpected tool availability for %s", id)
			}
		}
	}
	if historysource.ToolsSupported("unknown") {
		t.Fatal("unexpected tool support for unknown client")
	}
}

func TestToolsReadOnlyAccountScope(t *testing.T) {
	base := t.TempDir()
	ctx := t.Context()
	db := filepath.Join(base, "state.db")
	writer, err := store.Open(base, db)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	roots := map[string]string{"codex": filepath.Join(base, "primary"), "codex@secondary": filepath.Join(base, "secondary")}
	project := filepath.Join(base, "project")
	for host, root := range roots {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		name := "Read"
		if host != "codex" {
			name = "Bash"
		}
		path := filepath.Join(root, "same.jsonl")
		data := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"same","cwd":%q}}
{"type":"response_item","payload":{"type":"function_call","name":%q,"call_id":"x","arguments":"PRIVATE"}}
`, project, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = writer.CommitNative(ctx, store.NativeFile{Key: host, RelativePath: "same.jsonl", Stamp: historysource.FileStamp(info)}, []store.NativeMessage{{
			Host: host, Root: root, Session: "same", UID: host, CWD: project, TS: 100, Role: "user", Status: "history", Body: "question",
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	reader, err := store.OpenReadOnly(base, db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	page, err := reader.History(ctx, roots, store.HistoryFilter{Project: project})
	if err != nil || len(page.Threads) != 2 {
		t.Fatalf("isolation fixture %+v %v", page, err)
	}
	for _, thread := range page.Threads {
		summary, err := historysource.Tools(ctx, reader, roots, thread)
		expected := "读取文件"
		if thread.Host != "codex" {
			expected = "执行命令"
		}
		if err != nil || summary.Partial || summary.Calls != 1 || len(summary.Groups) != 1 || summary.Groups[0].Label != expected {
			t.Fatalf("%s %+v %v", thread.Host, summary, err)
		}
		raw, _ := json.Marshal(summary)
		if strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "same") {
			t.Fatal("unexpected transcript details")
		}
	}
	selected := page.Threads[0]
	deny := func(allowed map[string]string, tgt store.HistoryThread) {
		t.Helper()
		got, err := historysource.Tools(ctx, reader, allowed, tgt)
		if !errors.Is(err, store.ErrHistoryUnavailable) || got.Calls != 0 {
			t.Fatalf("unsafe result %+v %v", got, err)
		}
	}
	deny(nil, selected)
	altered := selected
	altered.Project = store.HistoryUnassigned
	deny(roots, altered)
	altered = selected
	altered.Host = page.Threads[1].Host
	deny(roots, altered)
	deny(roots, store.HistoryThread{Host: selected.Host, Session: selected.Session, Project: project})
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := historysource.Tools(canceled, reader, roots, selected); !errors.Is(err, context.Canceled) || got.Calls != 0 {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(filepath.Join(roots[selected.Host], "same.jsonl"), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	deny(roots, selected)
}
