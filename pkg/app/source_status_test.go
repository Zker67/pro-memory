package app

import (
	"encoding/json"
	"github.com/Zker67/pro-memory/internal/store"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScopedStatusRescanAndRevoke(t *testing.T) {
	svc, base := openTest(t)
	root := filepath.Join(base, "projects")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "chat.jsonl")
	body := "Independently verified question"
	cwd := filepath.Join(base, "repo")
	gitRepo(t, cwd)
	row, err := json.Marshal(map[string]any{"sessionId": "s", "type": "user", "uuid": "one", "timestamp": time.Now().UTC().Format(time.RFC3339Nano), "cwd": cwd, "message": map[string]any{"role": "user", "content": body}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(row, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	set := func(value string) {
		t.Helper()
		if _, err := svc.SetConfigs([][2]string{{"collector.root.claude", value}, {"collector.history", "true"}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(state string, n int64) {
		t.Helper()
		status, err := svc.SyncStatus()
		if err != nil || status.PendingCaptures != n {
			t.Fatalf("count = %d, err=%v", status.PendingCaptures, err)
		}
		rows, err := svc.PendingCaptures(100)
		if err != nil || int64(len(rows)) != n {
			t.Fatalf("list = %d, err=%v", len(rows), err)
		}
		for _, st := range status.Sources {
			if st.Host != "claude" {
				continue
			}
			if st.State != state || st.Pending != n || state == "ok" && (st.AddedAt == 0 || st.CheckedAt < st.AddedAt || st.Files != 1) {
				t.Fatalf("invalid state %+v", st)
			}
			return
		}
		t.Fatal("no source entry")
	}
	if _, err := svc.SetHostDisabled("claude", true); err != nil {
		t.Fatal(err)
	}
	check("unauthorized", 0)
	set(root)
	check("waiting", 0)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.RescanSource(t.Context(), "claude"); err != nil {
		t.Fatal(err)
	}
	check("empty", 0)
	if err := os.WriteFile(path, append(row, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := svc.RescanSource(t.Context(), "claude"); err != nil {
			t.Fatal(err)
		}
		check("ok", 1)
	}
	raw, _ := json.Marshal([]map[string]any{{"source": "native", "agent_id": "claude", "origin_root": root, "text": body, "cursor_id": 15, "project": map[string]string{"name": "private", "key": "private"}}})
	if err := svc.st.StageSyncJobs([]store.SyncJob{{Source: "native", Messages: raw}}, nil, 0); err != nil {
		t.Fatal(err)
	}
	if jobs, err := svc.SyncJobs(20); err != nil || len(jobs) != 1 || jobs[0].Preview != body {
		t.Fatal("authorized preview unavailable")
	}
	if _, err := svc.SetConfig("collector.extract.claude", "false"); err != nil {
		t.Fatal(err)
	}
	check("ok", 0)
	if page, err := svc.History(t.Context(), HistoryFilter{Host: "claude"}); err != nil || page.Total != 1 {
		t.Fatal("disabling extraction hid readable history", err)
	}
	if jobs, err := svc.SyncJobs(20); err != nil || len(jobs) != 1 || !jobs[0].Hidden || jobs[0].Preview == body {
		t.Fatal("inactive extraction leaked into the pending queue")
	}
	set("")
	check("unauthorized", 0)
	if jobs, err := svc.SyncJobs(20); err != nil || len(jobs) != 1 || !jobs[0].Hidden || len(jobs[0].Projects) != 0 || jobs[0].CursorID != 0 || jobs[0].CursorProject != "" || jobs[0].Preview == body {
		t.Fatal("revoked preview must stay hidden")
	}
	if err := svc.RescanSource(t.Context(), "claude"); err == nil {
		t.Fatal("rescan after revocation")
	}
	if n, err := svc.st.NativePending(); err != nil || n != 1 {
		t.Fatal("revoking removed the durable pending event")
	}
	set(filepath.Join(base, "missing"))
	if err := svc.RescanSource(t.Context(), "claude"); err == nil {
		t.Fatal("missing directory treated as success")
	}
	check("unavailable", 0)
}

func TestSourceCatalogDoesNotInstallHooks(t *testing.T) {
	svc, root := openTest(t)
	seen := map[string]bool{}
	var settings [][2]string
	for _, spec := range Sources() {
		if spec.Example == "" || spec.Name == "" || seen[spec.ID] {
			t.Fatal("invalid catalog", spec.ID)
		}
		seen[spec.ID] = true
		settings = append(settings, [2]string{"collector.root." + spec.ID, filepath.Join(root, spec.ID)})
	}
	cfg, err := svc.SetConfigs(settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Collector.ActiveRoots()) != len(seen) {
		t.Fatal("missing collector grants")
	}
	for _, h := range svc.HookStatus() {
		if !seen[h.Host] {
			t.Fatalf("hook %q missing from catalog", h.Host)
		}
	}
	if len(svc.HookStatus()) != 6 {
		t.Fatal("history-only source added to hook installers")
	}
}
